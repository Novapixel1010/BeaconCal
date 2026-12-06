package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/novapixel1010/beaconcal/internal/secret"
	"github.com/novapixel1010/beaconcal/store"
)

// VisitorCookieName is the visitor session cookie for a password-protected calendar.
const VisitorCookieName = "beaconcal_visitor"

// Visitor password length bounds, in characters (Unicode code points).
const (
	visitorPasswordMin = 8
	visitorPasswordMax = 12
)

const visitorPasswordLengthMsg = "Visitor password must be between 8 and 12 characters."

// visitorLimiterUser is the limiter "username" for visitor unlock attempts,
// kept distinct from any admin username.
const visitorLimiterUser = "\x00visitor"

func validVisitorPassword(pw string) bool {
	n := utf8.RuneCountInString(pw)
	return utf8.ValidString(pw) && n >= visitorPasswordMin && n <= visitorPasswordMax
}

// viewAccessFor reports how the request may view the public calendar:
// "open" (no password required), "admin" (signed-in admin preview),
// "visitor" (valid visitor session) or "" (locked).
func (s *Service) viewAccessFor(r *http.Request, va *store.ViewAccess) (string, error) {
	if !va.Enabled {
		return "open", nil
	}
	if c, err := r.Cookie(VisitorCookieName); err == nil && s.Keyring.VerifyVisitorToken(c.Value, va.Version, s.now()) {
		return "visitor", nil
	}
	if _, err := s.adminSession(r); err == nil {
		return "admin", nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	return "", nil
}

// requireViewer gates the public calendar endpoints behind the visitor
// password when it is enabled. Admin sessions are always allowed.
func (s *Service) requireViewer(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		va, err := s.Store.GetViewAccess(r.Context())
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		via, err := s.viewAccessFor(r, va)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if via == "" {
			writeError(w, http.StatusUnauthorized, "visitor_password_required", "This calendar is password protected. Enter the visitor password to view it.")
			return
		}
		if via != "open" {
			w.Header().Set("Cache-Control", "private, no-store")
		}
		next(w, r)
	}
}

type viewAccessStatus struct {
	PasswordRequired bool `json:"password_required"`
	Authenticated    bool `json:"authenticated"`
	// Via is how access is granted: "open", "visitor", "admin", or "" when locked.
	Via string `json:"via"`
}

func (s *Service) handleViewAccessStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	va, err := s.Store.GetViewAccess(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	via, err := s.viewAccessFor(r, va)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, viewAccessStatus{PasswordRequired: va.Enabled, Authenticated: via != "", Via: via})
}

func (s *Service) setVisitorCookie(w http.ResponseWriter, r *http.Request, value string, expires time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: VisitorCookieName, Value: value, Path: "/api", Expires: expires, MaxAge: maxAge,
		HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteStrictMode,
	})
}

func (s *Service) handleViewAccessLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !sameOrigin(r) {
		writeError(w, http.StatusForbidden, "forbidden", "cross-origin request rejected")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	va, err := s.Store.GetViewAccess(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !va.Enabled {
		writeJSON(w, http.StatusOK, viewAccessStatus{PasswordRequired: false, Authenticated: true, Via: "open"})
		return
	}
	if req.Password == "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", "Enter the visitor password.")
		return
	}
	ip := clientIP(r)
	if wait := s.limiter.blocked(ip, visitorLimiterUser, s.now()); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too_many_attempts",
			"Too many incorrect attempts. Try again in "+wait.Round(time.Minute).String()+".")
		return
	}
	// Over-long input is rejected without hashing but still counts as a failure.
	if len(req.Password) > 4*visitorPasswordMax || !secret.CheckPassword(va.PasswordHash, req.Password) {
		s.limiter.fail(ip, visitorLimiterUser, s.now())
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "Incorrect visitor password.")
		return
	}
	s.limiter.reset(ip, visitorLimiterUser)
	expires := s.now().Add(s.Profile.SessionTTL).UTC().Truncate(time.Second)
	s.setVisitorCookie(w, r, s.Keyring.SignVisitorToken(va.Version, expires), expires, int(s.Profile.SessionTTL.Seconds()))
	writeJSON(w, http.StatusOK, viewAccessStatus{PasswordRequired: true, Authenticated: true, Via: "visitor"})
}

func (s *Service) handleViewAccessLogout(w http.ResponseWriter, r *http.Request) {
	s.setVisitorCookie(w, r, "", time.Time{}, -1)
	w.WriteHeader(http.StatusNoContent)
}

// ---- Admin settings ----

type adminViewAccess struct {
	Enabled        bool      `json:"enabled"`
	PasswordSet    bool      `json:"password_set"`
	PasswordLength int       `json:"password_length"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func toAdminViewAccess(v *store.ViewAccess) adminViewAccess {
	return adminViewAccess{Enabled: v.Enabled, PasswordSet: v.PasswordHash != "", PasswordLength: v.PasswordLength, UpdatedAt: v.UpdatedAt}
}

func (s *Service) handleGetViewAccess(w http.ResponseWriter, r *http.Request) {
	va, err := s.Store.GetViewAccess(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toAdminViewAccess(va))
}

type putViewAccessRequest struct {
	Enabled bool `json:"enabled"`
	// Password: omitted or empty keeps the current password.
	Password      string `json:"password"`
	ClearPassword bool   `json:"clear_password"`
}

func (s *Service) handlePutViewAccess(w http.ResponseWriter, r *http.Request) {
	var req putViewAccessRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	bad := func(msg string) { writeError(w, http.StatusBadRequest, "invalid_argument", msg) }
	if req.Password != "" && !validVisitorPassword(req.Password) {
		bad(visitorPasswordLengthMsg)
		return
	}
	if req.ClearPassword && (req.Enabled || req.Password != "") {
		bad("The visitor password can only be removed while protection is turned off.")
		return
	}
	current, err := s.Store.GetViewAccess(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if req.Enabled && req.Password == "" && current.PasswordHash == "" {
		bad("Set a visitor password (8–12 characters) to turn on protection.")
		return
	}
	upd := store.ViewAccessUpdate{Enabled: req.Enabled, ClearPassword: req.ClearPassword}
	if req.Password != "" {
		hash, err := secret.HashPassword(req.Password)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		upd.NewPasswordHash = &hash
		upd.NewPasswordLength = utf8.RuneCountInString(req.Password)
	}
	va, err := s.Store.SaveViewAccess(r.Context(), upd)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toAdminViewAccess(va))
}
