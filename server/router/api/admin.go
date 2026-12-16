package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/novapixel1010/beaconcal/internal/secret"
	"github.com/novapixel1010/beaconcal/plugin/caldav"
	"github.com/novapixel1010/beaconcal/server/syncer"
	"github.com/novapixel1010/beaconcal/store"
)

// ---- CalDAV settings ----

func (s *Service) handleGetCalDAV(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.GetCalDAVConfig(r.Context())
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusOK, caldavConfigDTO{SyncIntervalSeconds: syncer.DefaultIntervalSeconds, LastSyncStatus: store.SyncStatusNever})
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toCalDAVConfig(cfg))
}

type putCalDAVRequest struct {
	ServerURL string `json:"server_url"`
	Username  string `json:"username"`
	// Password: omitted or empty keeps the stored password.
	Password            *string `json:"password"`
	ClearPassword       bool    `json:"clear_password"`
	SyncIntervalSeconds int     `json:"sync_interval_seconds"`
}

func (s *Service) handlePutCalDAV(w http.ResponseWriter, r *http.Request) {
	var req putCalDAVRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	u, err := caldav.ValidateServerURL(req.ServerURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if len(req.Username) > 256 || (req.Password != nil && len(*req.Password) > 1024) {
		writeError(w, http.StatusBadRequest, "invalid_argument", "username or password too long")
		return
	}
	if req.SyncIntervalSeconds == 0 {
		req.SyncIntervalSeconds = syncer.DefaultIntervalSeconds
	}
	if req.SyncIntervalSeconds < syncer.MinIntervalSeconds || req.SyncIntervalSeconds > syncer.MaxIntervalSeconds {
		writeError(w, http.StatusBadRequest, "invalid_argument", "sync_interval_seconds must be between 60 and 604800")
		return
	}
	upd := store.CalDAVConfigUpdate{ServerURL: u.String(), Username: req.Username, SyncIntervalSeconds: req.SyncIntervalSeconds}
	switch {
	case req.ClearPassword:
		empty := ""
		upd.EncryptedPassword = &empty
	case req.Password != nil && *req.Password != "":
		enc, err := s.Keyring.Encrypt(*req.Password)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		upd.EncryptedPassword = &enc
	}
	cfg, err := s.Store.SaveCalDAVConfig(r.Context(), upd)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toCalDAVConfig(cfg))
}

type testSyncResponse struct {
	Result *syncer.Result  `json:"result"`
	Config caldavConfigDTO `json:"config"`
	Cals   []adminCalendar `json:"calendars"`
}

func (s *Service) handleTestSync(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	res, err := s.Syncer.SyncNow(ctx)
	if errors.Is(err, syncer.ErrNotConfigured) {
		writeError(w, http.StatusBadRequest, "not_configured", "Save the CalDAV server settings before testing the connection.")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	cfg, err := s.Store.GetCalDAVConfig(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	cals, err := s.adminCalendars(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, testSyncResponse{Result: res, Config: toCalDAVConfig(cfg), Cals: cals})
}

// ---- Calendars ----

func (s *Service) adminCalendars(ctx context.Context) ([]adminCalendar, error) {
	cals, err := s.Store.ListCalendars(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]adminCalendar, len(cals))
	for i, c := range cals {
		out[i] = toAdminCalendar(c)
	}
	return out, nil
}

func (s *Service) handleAdminListCalendars(w http.ResponseWriter, r *http.Request) {
	cals, err := s.adminCalendars(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"calendars": cals})
}

type calendarPatch struct {
	ID                  int64 `json:"id"`
	IsVisibleOnFrontend *bool `json:"is_visible_on_frontend"`
	Enabled             *bool `json:"enabled"`
}

// handleAdminPatchCalendars applies several calendar changes at once:
// {"calendars": [{"id": 1, "is_visible_on_frontend": true}, ...]}.
func (s *Service) handleAdminPatchCalendars(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Calendars []calendarPatch `json:"calendars"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Calendars) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_argument", "calendars must list at least one change")
		return
	}
	for _, p := range req.Calendars {
		if _, err := s.Store.GetCalendar(r.Context(), p.ID); errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "calendar "+strconv.FormatInt(p.ID, 10)+" not found")
			return
		}
	}
	for _, p := range req.Calendars {
		if !s.applyCalendarPatch(w, r, p) {
			return
		}
	}
	s.handleAdminListCalendars(w, r)
}

func (s *Service) handleAdminPatchCalendar(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var p calendarPatch
	if !decodeJSON(w, r, &p) {
		return
	}
	if p.ID != 0 && p.ID != id {
		writeError(w, http.StatusBadRequest, "invalid_argument", "id in body does not match URL")
		return
	}
	p.ID = id
	if !s.applyCalendarPatch(w, r, p) {
		return
	}
	c, err := s.Store.GetCalendar(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toAdminCalendar(c))
}

func (s *Service) applyCalendarPatch(w http.ResponseWriter, r *http.Request, p calendarPatch) bool {
	before, err := s.Store.GetCalendar(r.Context(), p.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "calendar not found")
		return false
	}
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if _, err := s.Store.UpdateCalendar(r.Context(), p.ID, store.CalendarPatch{IsVisibleOnFrontend: p.IsVisibleOnFrontend, Enabled: p.Enabled}); err != nil {
		s.internalError(w, r, err)
		return false
	}
	if p.Enabled != nil && *p.Enabled && !before.Enabled && s.Syncer != nil {
		s.Syncer.Trigger() // fetch fresh events for the re-enabled calendar
	}
	return true
}

// ---- API keys ----

func (s *Service) calendarMap(ctx context.Context) (map[int64]*store.Calendar, error) {
	cals, err := s.Store.ListCalendars(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[int64]*store.Calendar, len(cals))
	for _, c := range cals {
		m[c.ID] = c
	}
	return m, nil
}

func (s *Service) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := s.Store.ListAPIKeys(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	cals, err := s.calendarMap(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]apiKeyDTO, len(keys))
	for i, k := range keys {
		out[i] = toAPIKey(k, cals)
	}
	writeJSON(w, http.StatusOK, map[string]any{"api_keys": out})
}

func validateKeyName(name string) (string, string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "name is required"
	}
	if utf8.RuneCountInString(name) > 100 {
		return "", "name must be at most 100 characters"
	}
	return name, ""
}

func normalizeIDs(ids []int64) ([]int64, string) {
	if ids == nil {
		return []int64{}, ""
	}
	out := slices.Clone(ids)
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) > 0 && out[0] <= 0 {
		return nil, "calendar_ids must be positive integers"
	}
	return out, ""
}

type createAPIKeyRequest struct {
	Name        string  `json:"name"`
	CalendarIDs []int64 `json:"calendar_ids"`
	// AccessMode is "read" (default) or "write".
	AccessMode string `json:"access_mode"`
}

func validateAccessMode(m string) (string, string) {
	if m == "" {
		return store.AccessRead, ""
	}
	if !store.ValidAccessMode(m) {
		return "", `access_mode must be "read" or "write"`
	}
	return m, ""
}

type createAPIKeyResponse struct {
	APIKey apiKeyDTO `json:"api_key"`
	// Key is the plaintext secret. It is returned only once, in this response.
	Key string `json:"key"`
}

func (s *Service) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	var req createAPIKeyRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name, msg := validateKeyName(req.Name)
	if msg != "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", msg)
		return
	}
	ids, msg := normalizeIDs(req.CalendarIDs)
	if msg != "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", msg)
		return
	}
	mode, msg := validateAccessMode(req.AccessMode)
	if msg != "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", msg)
		return
	}
	key, prefix, err := secret.NewAPIKey()
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	k, err := s.Store.CreateAPIKey(r.Context(), name, prefix, s.Keyring.HashToken(key), mode, ids)
	if errors.Is(err, store.ErrUnknownCalendar) {
		writeError(w, http.StatusBadRequest, "invalid_argument", "calendar_ids contains an unknown calendar")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	cals, err := s.calendarMap(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, createAPIKeyResponse{APIKey: toAPIKey(k, cals), Key: key})
}

func (s *Service) writeAPIKey(w http.ResponseWriter, r *http.Request, k *store.APIKey) {
	cals, err := s.calendarMap(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toAPIKey(k, cals))
}

func (s *Service) handleGetAPIKey(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	k, err := s.Store.GetAPIKey(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "API key not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.writeAPIKey(w, r, k)
}

type patchAPIKeyRequest struct {
	Name        *string  `json:"name"`
	CalendarIDs *[]int64 `json:"calendar_ids"`
	AccessMode  *string  `json:"access_mode"`
}

func (s *Service) handlePatchAPIKey(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req patchAPIKeyRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	var patch store.APIKeyPatch
	if req.Name != nil {
		name, msg := validateKeyName(*req.Name)
		if msg != "" {
			writeError(w, http.StatusBadRequest, "invalid_argument", msg)
			return
		}
		patch.Name = &name
	}
	if req.CalendarIDs != nil {
		ids, msg := normalizeIDs(*req.CalendarIDs)
		if msg != "" {
			writeError(w, http.StatusBadRequest, "invalid_argument", msg)
			return
		}
		patch.CalendarIDs = &ids
	}
	if req.AccessMode != nil {
		if !store.ValidAccessMode(*req.AccessMode) {
			writeError(w, http.StatusBadRequest, "invalid_argument", `access_mode must be "read" or "write"`)
			return
		}
		patch.AccessMode = req.AccessMode
	}
	k, err := s.Store.UpdateAPIKey(r.Context(), id, patch)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "API key not found")
		return
	case errors.Is(err, store.ErrRevoked):
		writeError(w, http.StatusConflict, "revoked", "revoked API keys cannot be changed")
		return
	case errors.Is(err, store.ErrUnknownCalendar):
		writeError(w, http.StatusBadRequest, "invalid_argument", "calendar_ids contains an unknown calendar")
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	s.writeAPIKey(w, r, k)
}

func (s *Service) handleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	k, err := s.Store.RevokeAPIKey(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "API key not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.writeAPIKey(w, r, k)
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_argument", "invalid id")
		return 0, false
	}
	return id, true
}
