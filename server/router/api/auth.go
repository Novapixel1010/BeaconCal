package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/novapixel1010/beaconcal/internal/secret"
	"github.com/novapixel1010/beaconcal/store"
)

// SessionCookieName is the admin session cookie.
const SessionCookieName = "beaconcal_session"

type ctxKey int

const adminSessionKey ctxKey = iota

type sessionResponse struct {
	Authenticated bool      `json:"authenticated"`
	Username      string    `json:"username"`
	ExpiresAt     time.Time `json:"expires_at"`
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !sameOrigin(r) {
		writeError(w, http.StatusForbidden, "forbidden", "cross-origin request rejected")
		return
	}
	var req loginRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", "username and password are required")
		return
	}
	if len(req.Username) > 128 || len(req.Password) > 256 {
		writeError(w, http.StatusBadRequest, "invalid_argument", "username or password too long")
		return
	}
	ip := clientIP(r)
	if wait := s.limiter.blocked(ip, req.Username, s.now()); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too_many_attempts",
			"too many failed sign-in attempts; try again in "+wait.Round(time.Minute).String())
		return
	}

	user, err := s.Store.GetAdminUserByUsername(r.Context(), req.Username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, err)
		return
	}
	hash := ""
	if user != nil {
		hash = user.PasswordHash
	}
	// CheckPassword performs a bcrypt comparison even for unknown users.
	if !secret.CheckPassword(hash, req.Password) {
		s.limiter.fail(ip, req.Username, s.now())
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		return
	}
	s.limiter.reset(ip, req.Username)

	token, err := secret.NewSessionToken()
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	expires, err := s.Store.CreateAdminSession(r.Context(), user.ID, s.Keyring.HashToken(token), s.Profile.SessionTTL)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:  SessionCookieName,
		Value: token,
		// Scoped to /api (not /api/admin) so a signed-in admin can also
		// preview a visitor-protected calendar.
		Path:     "/api",
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, sessionResponse{Authenticated: true, Username: user.Username, ExpiresAt: expires})
}

func (s *Service) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		if err := s.Store.DeleteAdminSession(r.Context(), s.Keyring.HashToken(c.Value)); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	for _, path := range []string{"/api", "/api/admin"} { // also clear cookies from older versions
		http.SetCookie(w, &http.Cookie{Name: SessionCookieName, Value: "", Path: path, MaxAge: -1,
			HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteStrictMode})
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleSession(w http.ResponseWriter, r *http.Request) {
	sess := r.Context().Value(adminSessionKey).(*store.AdminSession)
	writeJSON(w, http.StatusOK, sessionResponse{Authenticated: true, Username: sess.AdminUser.Username, ExpiresAt: sess.ExpiresAt})
}

// requireAdmin rejects requests without a valid admin session with 401 and
// rejects cross-origin state-changing requests with 403.
func (s *Service) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, err := s.adminSession(r)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "admin sign-in required")
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			writeError(w, http.StatusForbidden, "forbidden", "cross-origin request rejected")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), adminSessionKey, sess)))
	})
}

// adminSession returns the request's valid admin session, or ErrNotFound.
func (s *Service) adminSession(r *http.Request) (*store.AdminSession, error) {
	c, err := r.Cookie(SessionCookieName)
	if err != nil || c.Value == "" || len(c.Value) > 256 {
		return nil, store.ErrNotFound
	}
	return s.Store.GetAdminSession(r.Context(), s.Keyring.HashToken(c.Value))
}

// sameOrigin is a CSRF defence in depth on top of SameSite=Strict cookies:
// when the browser sends an Origin header it must match the request host.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return r.Header.Get("Sec-Fetch-Site") != "cross-site"
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := r.Host
	if fwd := r.Header.Get("X-Forwarded-Host"); fwd != "" {
		host = strings.TrimSpace(strings.Split(fwd, ",")[0])
	}
	return strings.EqualFold(u.Host, host)
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// loginLimiter throttles password guessing: an (IP, username) pair is locked
// after maxUserFailures failures and an IP after maxIPFailures, each for
// lockout after the most recent failure within the window.
type loginLimiter struct {
	mu       sync.Mutex
	failures map[string][]time.Time
}

const (
	maxUserFailures = 5
	maxIPFailures   = 20
	failureWindow   = 15 * time.Minute
	lockout         = 15 * time.Minute
)

func newLoginLimiter() *loginLimiter { return &loginLimiter{failures: map[string][]time.Time{}} }

func limiterKeys(ip, user string) (pair, ipOnly string) {
	return "u:" + ip + "\x00" + strings.ToLower(user), "ip:" + ip
}

func (l *loginLimiter) recent(key string, now time.Time) []time.Time {
	var kept []time.Time
	for _, t := range l.failures[key] {
		if now.Sub(t) < failureWindow {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.failures, key)
	} else {
		l.failures[key] = kept
	}
	return kept
}

func (l *loginLimiter) blocked(ip, user string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	pair, ipKey := limiterKeys(ip, user)
	var wait time.Duration
	for key, limit := range map[string]int{pair: maxUserFailures, ipKey: maxIPFailures} {
		if f := l.recent(key, now); len(f) >= limit {
			if d := lockout - now.Sub(f[len(f)-1]); d > wait {
				wait = d
			}
		}
	}
	return wait
}

func (l *loginLimiter) fail(ip, user string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.failures) > 10000 { // bound memory under a distributed attack
		for k := range l.failures {
			l.recent(k, now)
		}
	}
	pair, ipKey := limiterKeys(ip, user)
	l.failures[pair] = append(l.recent(pair, now), now)
	l.failures[ipKey] = append(l.recent(ipKey, now), now)
}

func (l *loginLimiter) reset(ip, user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	pair, _ := limiterKeys(ip, user)
	delete(l.failures, pair)
}
