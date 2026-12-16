package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/novapixel1010/beaconcal/internal/secret"
	"github.com/novapixel1010/beaconcal/store"
)

const (
	defaultEventSpan  = 31 * 24 * time.Hour
	maxEventSpan      = 366 * 24 * time.Hour
	defaultEventLimit = 2000
	maxEventLimit     = 5000
)

// eventParams are the parsed query parameters of an events request.
type eventParams struct {
	start, end  time.Time
	limit       int
	calendarIDs []int64 // explicitly requested; nil means "all readable"
}

// parseTimeParam parses an RFC 3339 timestamp, or a YYYY-MM-DD date, which
// means midnight in the calendar time zone loc.
func parseTimeParam(v string, loc *time.Location) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.UTC(), nil
	}
	t, err := time.ParseInLocation(time.DateOnly, v, loc)
	return t.UTC(), err
}

func (s *Service) parseEventParams(w http.ResponseWriter, r *http.Request) (*eventParams, bool) {
	q := r.URL.Query()
	p := &eventParams{limit: defaultEventLimit}
	bad := func(msg string) (*eventParams, bool) {
		writeError(w, http.StatusBadRequest, "invalid_argument", msg)
		return nil, false
	}
	var err error
	loc := s.Syncer.Location(r.Context())
	if v := q.Get("start"); v != "" {
		if p.start, err = parseTimeParam(v, loc); err != nil {
			return bad("start must be an RFC 3339 timestamp or YYYY-MM-DD date")
		}
	} else {
		now := s.now().In(loc)
		p.start = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).UTC()
	}
	if v := q.Get("end"); v != "" {
		if p.end, err = parseTimeParam(v, loc); err != nil {
			return bad("end must be an RFC 3339 timestamp or YYYY-MM-DD date")
		}
	} else {
		p.end = p.start.Add(defaultEventSpan)
	}
	if !p.end.After(p.start) {
		return bad("end must be after start")
	}
	if p.end.Sub(p.start) > maxEventSpan {
		return bad("the requested range may span at most 366 days")
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxEventLimit {
			return bad("limit must be between 1 and 5000")
		}
		p.limit = n
	}
	for _, raw := range q["calendar_id"] {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			id, err := strconv.ParseInt(part, 10, 64)
			if err != nil || id <= 0 {
				return bad("calendar_id must be a positive integer")
			}
			p.calendarIDs = append(p.calendarIDs, id)
		}
	}
	return p, true
}

// selectCalendars intersects the explicitly requested calendar IDs with the
// readable set. ok is false if any requested ID is not readable.
func selectCalendars(readable []*store.Calendar, requested []int64) (ids []int64, ok bool) {
	allowed := make(map[int64]bool, len(readable))
	for _, c := range readable {
		allowed[c.ID] = true
		ids = append(ids, c.ID)
	}
	if requested == nil {
		return ids, true
	}
	ids = ids[:0]
	seen := map[int64]bool{}
	for _, id := range requested {
		if !allowed[id] {
			return nil, false
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, true
}

type eventsResponse struct {
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Timezone  string    `json:"timezone"` // the calendar time zone that start/end values are given in
	Events    []event   `json:"events"`
	Truncated bool      `json:"truncated"`
}

func (s *Service) writeEvents(w http.ResponseWriter, r *http.Request, ids []int64, p *eventParams) {
	evs, err := s.Store.ListEvents(r.Context(), store.EventQuery{CalendarIDs: ids, Start: p.start, End: p.end, Limit: p.limit + 1})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	truncated := len(evs) > p.limit
	if truncated {
		evs = evs[:p.limit]
	}
	loc := s.Syncer.Location(r.Context())
	writeJSON(w, http.StatusOK, eventsResponse{Start: p.start.In(loc), End: p.end.In(loc), Timezone: loc.String(), Events: toEvents(evs, loc), Truncated: truncated})
}

// ---- Public frontend API ----

func (s *Service) handlePublicCalendars(w http.ResponseWriter, r *http.Request) {
	cals, err := s.Store.ListFrontendCalendars(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"calendars": toPublicCalendars(cals), "timezone": s.Syncer.Location(r.Context()).String()})
}

func (s *Service) handlePublicEvents(w http.ResponseWriter, r *http.Request) {
	p, ok := s.parseEventParams(w, r)
	if !ok {
		return
	}
	cals, err := s.Store.ListFrontendCalendars(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	ids, ok := selectCalendars(cals, p.calendarIDs)
	if !ok {
		// Do not reveal whether a hidden calendar exists.
		writeError(w, http.StatusNotFound, "not_found", "calendar not found")
		return
	}
	s.writeEvents(w, r, ids, p)
}

// ---- External API (/api/v1) ----

const apiKeyCtx ctxKey = 100

// v1Allow returns the methods supported on path.
func v1Allow(path string) string {
	switch {
	case path == "/api/v1/events":
		return "GET, HEAD, POST, OPTIONS"
	case strings.HasPrefix(path, "/api/v1/events/") && !strings.Contains(path[len("/api/v1/events/"):], "/"):
		return "GET, HEAD, PUT, PATCH, DELETE, OPTIONS"
	default:
		return "GET, HEAD, OPTIONS"
	}
}

func (s *Service) v1Handler() http.Handler {
	routes := http.NewServeMux()
	routes.HandleFunc("GET /api/v1/calendars", s.handleV1Calendars)
	routes.HandleFunc("GET /api/v1/events", s.handleV1Events)
	routes.HandleFunc("GET /api/v1/events/{id}", s.handleV1GetEvent)
	routes.HandleFunc("POST /api/v1/events", s.handleV1CreateEvent)
	routes.HandleFunc("PUT /api/v1/events/{id}", s.handleV1UpdateEvent)
	routes.HandleFunc("PATCH /api/v1/events/{id}", s.handleV1UpdateEvent)
	routes.HandleFunc("DELETE /api/v1/events/{id}", s.handleV1DeleteEvent)
	routes.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "unknown API endpoint")
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Keys travel in headers, never cookies, so any origin may call the API.
		w.Header().Set("Access-Control-Allow-Origin", "*")
		allow := v1Allow(r.URL.Path)
		switch r.Method {
		case http.MethodGet, http.MethodHead:
		case http.MethodOptions:
			w.Header().Set("Access-Control-Allow-Methods", allow)
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, X-API-Key, Content-Type")
			w.Header().Set("Access-Control-Max-Age", "86400")
			w.Header().Set("Allow", allow)
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			if !slices.Contains(strings.Split(allow, ", "), r.Method) {
				w.Header().Set("Allow", allow)
				writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
					fmt.Sprintf("%s is not supported on this endpoint; allowed: %s", r.Method, allow))
				return
			}
		}
		key, err := s.authenticateAPIKey(r)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="beaconcal"`)
			writeError(w, http.StatusUnauthorized, "unauthenticated", err.Error())
			return
		}
		routes.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), apiKeyCtx, key)))
	})
}

var (
	errMissingKey = errors.New("missing API key: send `Authorization: Bearer <key>` or `X-API-Key: <key>`")
	errInvalidKey = errors.New("invalid or revoked API key")
)

func (s *Service) authenticateAPIKey(r *http.Request) (*store.APIKey, error) {
	raw := strings.TrimSpace(r.Header.Get("X-API-Key"))
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		scheme, token, found := strings.Cut(auth, " ")
		if !found || !strings.EqualFold(scheme, "Bearer") {
			return nil, errors.New("malformed Authorization header: expected `Bearer <key>`")
		}
		raw = strings.TrimSpace(token)
	}
	if raw == "" {
		return nil, errMissingKey
	}
	if !secret.LooksLikeAPIKey(raw) {
		return nil, errInvalidKey
	}
	key, err := s.Store.GetActiveAPIKeyByHash(r.Context(), s.Keyring.HashToken(raw))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.Log.Error("api key lookup failed", "error", err)
		}
		return nil, errInvalidKey
	}
	if err := s.Store.TouchAPIKey(r.Context(), key.ID); err != nil {
		s.Log.Warn("failed to record api key usage", "error", err)
	}
	return key, nil
}

func (s *Service) handleV1Calendars(w http.ResponseWriter, r *http.Request) {
	key := r.Context().Value(apiKeyCtx).(*store.APIKey)
	cals, err := s.Store.ListAPIKeyCalendars(r.Context(), key.ID, true)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"calendars": toPublicCalendars(cals), "timezone": s.Syncer.Location(r.Context()).String()})
}

func (s *Service) handleV1Events(w http.ResponseWriter, r *http.Request) {
	key := r.Context().Value(apiKeyCtx).(*store.APIKey)
	p, ok := s.parseEventParams(w, r)
	if !ok {
		return
	}
	cals, err := s.Store.ListAPIKeyCalendars(r.Context(), key.ID, true)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	ids, ok := selectCalendars(cals, p.calendarIDs)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "this API key is not allowed to read the requested calendar")
		return
	}
	s.writeEvents(w, r, ids, p)
}
