// Package api implements BeaconCal's HTTP JSON API: the admin API
// (/api/admin/*), the public frontend API (/api/calendars, /api/events) and
// the external API (/api/v1/*), read-only unless a key has write access.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/novapixel1010/beaconcal/internal/profile"
	"github.com/novapixel1010/beaconcal/internal/secret"
	"github.com/novapixel1010/beaconcal/server/syncer"
	"github.com/novapixel1010/beaconcal/store"
)

// Service holds the dependencies of the API handlers.
type Service struct {
	Store   *store.Store
	Keyring *secret.Keyring
	Profile *profile.Profile
	Syncer  *syncer.Syncer
	Log     *slog.Logger

	limiter *loginLimiter
	now     func() time.Time
}

// NewService creates the API service.
func NewService(st *store.Store, kr *secret.Keyring, prof *profile.Profile, sy *syncer.Syncer, log *slog.Logger) *Service {
	return &Service{Store: st, Keyring: kr, Profile: prof, Syncer: sy, Log: log, limiter: newLoginLimiter(), now: time.Now}
}

// Register mounts all API routes on mux.
func (s *Service) Register(mux *http.ServeMux) {
	// Admin API: everything except login requires an admin session, so that
	// any unauthenticated /api/admin/* request (even to an unknown path or
	// with an unsupported method) is answered with 401.
	admin := http.NewServeMux()
	admin.HandleFunc("POST /api/admin/logout", s.handleLogout)
	admin.HandleFunc("GET /api/admin/session", s.handleSession)
	admin.HandleFunc("GET /api/admin/caldav", s.handleGetCalDAV)
	admin.HandleFunc("PUT /api/admin/caldav", s.handlePutCalDAV)
	admin.HandleFunc("POST /api/admin/caldav/test-sync", s.handleTestSync)
	admin.HandleFunc("GET /api/admin/calendars", s.handleAdminListCalendars)
	admin.HandleFunc("PATCH /api/admin/calendars", s.handleAdminPatchCalendars)
	admin.HandleFunc("PATCH /api/admin/calendars/{id}", s.handleAdminPatchCalendar)
	admin.HandleFunc("GET /api/admin/api-keys", s.handleListAPIKeys)
	admin.HandleFunc("POST /api/admin/api-keys", s.handleCreateAPIKey)
	admin.HandleFunc("GET /api/admin/api-keys/{id}", s.handleGetAPIKey)
	admin.HandleFunc("PATCH /api/admin/api-keys/{id}", s.handlePatchAPIKey)
	admin.HandleFunc("DELETE /api/admin/api-keys/{id}", s.handleRevokeAPIKey)
	admin.HandleFunc("GET /api/admin/timezone", s.handleGetTimezone)
	admin.HandleFunc("PUT /api/admin/timezone", s.handlePutTimezone)
	admin.HandleFunc("GET /api/admin/view-access", s.handleGetViewAccess)
	admin.HandleFunc("PUT /api/admin/view-access", s.handlePutViewAccess)
	admin.HandleFunc("/api/admin/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "unknown admin endpoint")
	})
	mux.HandleFunc("POST /api/admin/login", s.handleLogin)
	mux.Handle("/api/admin/", noStore(s.requireAdmin(admin)))

	// Public frontend API: only enabled, frontend-visible calendars, behind
	// the optional visitor password. /api/v1 is not affected by it.
	mux.HandleFunc("GET /api/calendars", s.requireViewer(s.handlePublicCalendars))
	mux.HandleFunc("GET /api/events", s.requireViewer(s.handlePublicEvents))
	mux.HandleFunc("GET /api/view-access/status", s.handleViewAccessStatus)
	mux.HandleFunc("POST /api/view-access/login", s.handleViewAccessLogin)
	mux.HandleFunc("POST /api/view-access/logout", s.handleViewAccessLogout)
	mux.HandleFunc("GET /api/healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Store.Ping(r.Context()); err != nil {
			writeError(w, http.StatusServiceUnavailable, "unavailable", "database unavailable")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// External API (API keys; writes need a write key).
	mux.Handle("/api/v1/", noStore(s.v1Handler()))

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "unknown API endpoint")
	})
}

func noStore(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	var b errorBody
	b.Error.Code, b.Error.Message = code, msg
	writeJSON(w, status, b)
}

func (s *Service) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, "internal", "internal server error")
}

const maxBodyBytes = 64 << 10

// decodeJSON strictly decodes a JSON request body into v.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	ct := r.Header.Get("Content-Type")
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(ct)), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large", "request body too large")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid JSON body: "+err.Error())
		return false
	}
	if dec.Decode(&struct{}{}) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must contain a single JSON object")
		return false
	}
	return true
}
