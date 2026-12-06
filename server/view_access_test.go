package server

import (
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
)

func newClient() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

type viewStatus struct {
	PasswordRequired bool   `json:"password_required"`
	Authenticated    bool   `json:"authenticated"`
	Via              string `json:"via"`
}

func (e *env) viewStatus(c *http.Client) viewStatus {
	e.t.Helper()
	r := e.do(c, "GET", "/api/view-access/status", nil)
	expect(e.t, r, 200)
	var s viewStatus
	r.json(e.t, &s)
	return s
}

func (e *env) setViewAccess(body map[string]any, status int) resp {
	e.t.Helper()
	r := e.do(e.admin, "PUT", "/api/admin/view-access", body)
	expect(e.t, r, status)
	return r
}

func TestVisitorPasswordValidation(t *testing.T) {
	e := newEnv(t)
	e.login()

	r := e.do(e.admin, "GET", "/api/admin/view-access", nil)
	expect(t, r, 200)
	if !strings.Contains(string(r.body), `"enabled":false`) || !strings.Contains(string(r.body), `"password_set":false`) {
		t.Fatalf("default should be open: %s", r.body)
	}

	// Cannot enable without ever setting a password.
	r = e.setViewAccess(map[string]any{"enabled": true}, 400)
	if !strings.Contains(string(r.body), "8–12") {
		t.Errorf("message: %s", r.body)
	}

	for _, pw := range []string{"1234567", "1234567890123", "ñññññññ", "ñññññññññññññ"} { // 7, 13, 7, 13 chars
		r := e.setViewAccess(map[string]any{"enabled": true, "password": pw}, 400)
		if !strings.Contains(string(r.body), "Visitor password must be between 8 and 12 characters.") {
			t.Errorf("%q: %s", pw, r.body)
		}
	}
	for _, pw := range []string{"12345678", "123456789012", "ñññññññññññ♞"} { // 8, 12, 12 (multi-byte) chars
		r := e.setViewAccess(map[string]any{"enabled": true, "password": pw}, 200)
		if strings.Contains(string(r.body), pw) || strings.Contains(string(r.body), "$2") {
			t.Fatalf("response leaks password or hash: %s", r.body)
		}
	}
	r = e.do(e.admin, "GET", "/api/admin/view-access", nil)
	if !strings.Contains(string(r.body), `"password_set":true`) || !strings.Contains(string(r.body), `"password_length":12`) {
		t.Fatalf("status: %s", r.body)
	}
	// Removing the password requires protection to be off.
	e.setViewAccess(map[string]any{"enabled": true, "clear_password": true}, 400)
	e.setViewAccess(map[string]any{"enabled": false, "clear_password": true}, 200)
	e.setViewAccess(map[string]any{"enabled": true}, 400)

	// Admin endpoints stay admin-only.
	expect(t, e.do(nil, "GET", "/api/admin/view-access", nil), 401)
	expect(t, e.do(nil, "PUT", "/api/admin/view-access", map[string]any{"enabled": false}), 401)
}

func TestVisitorGate(t *testing.T) {
	e := newEnv(t)
	e.login()
	anon := newClient()
	visitor := newClient()

	// Open by default.
	if s := e.viewStatus(anon); s.PasswordRequired || !s.Authenticated || s.Via != "open" {
		t.Fatalf("default status = %+v", s)
	}
	expect(t, e.do(anon, "GET", "/api/calendars", nil), 200)

	e.setViewAccess(map[string]any{"enabled": true, "password": "chessclub1"}, 200)
	for _, p := range []string{"/api/calendars", "/api/events"} {
		r := e.do(anon, "GET", p, nil)
		expect(t, r, 401)
		if !strings.Contains(string(r.body), "visitor_password_required") {
			t.Errorf("%s: %s", p, r.body)
		}
	}
	if s := e.viewStatus(anon); !s.PasswordRequired || s.Authenticated {
		t.Fatalf("locked status = %+v", s)
	}
	expect(t, e.do(anon, "GET", "/api/healthz", nil), 200)

	// Wrong, empty and right passwords.
	r := e.do(visitor, "POST", "/api/view-access/login", map[string]string{"password": "chessclub2"})
	expect(t, r, 401)
	if !strings.Contains(string(r.body), "Incorrect visitor password.") {
		t.Errorf("wrong password: %s", r.body)
	}
	expect(t, e.do(visitor, "POST", "/api/view-access/login", map[string]string{"password": ""}), 400)
	expect(t, e.do(visitor, "POST", "/api/view-access/login", map[string]string{"password": "chessclub1"}), 200)
	expect(t, e.do(visitor, "GET", "/api/calendars", nil), 200)
	expect(t, e.do(visitor, "GET", "/api/events", nil), 200)
	if s := e.viewStatus(visitor); !s.Authenticated || s.Via != "visitor" {
		t.Fatalf("visitor status = %+v", s)
	}
	// A visitor session is not an admin session.
	expect(t, e.do(visitor, "GET", "/api/admin/session", nil), 401)
	expect(t, e.do(visitor, "GET", "/api/admin/view-access", nil), 401)
	// A forged cookie is rejected.
	expect(t, e.do(nil, "GET", "/api/calendars", nil, "Cookie", "beaconcal_visitor=v1.9999999999.forged"), 401)

	// Signed-in admins can preview without the visitor password.
	expect(t, e.do(e.admin, "GET", "/api/calendars", nil), 200)
	if s := e.viewStatus(e.admin); s.Via != "admin" {
		t.Fatalf("admin status = %+v", s)
	}

	// Changing the password invalidates existing visitor sessions.
	e.setViewAccess(map[string]any{"enabled": true, "password": "newpass123"}, 200)
	expect(t, e.do(visitor, "GET", "/api/calendars", nil), 401)
	expect(t, e.do(visitor, "POST", "/api/view-access/login", map[string]string{"password": "chessclub1"}), 401)
	expect(t, e.do(visitor, "POST", "/api/view-access/login", map[string]string{"password": "newpass123"}), 200)
	expect(t, e.do(visitor, "GET", "/api/calendars", nil), 200)

	// Saving without a password (e.g. unrelated edit) keeps sessions valid.
	e.setViewAccess(map[string]any{"enabled": true}, 200)
	expect(t, e.do(visitor, "GET", "/api/calendars", nil), 200)

	// Disabling opens the calendar; re-enabling with the same password does
	// not revive sessions issued before it was disabled.
	e.setViewAccess(map[string]any{"enabled": false}, 200)
	expect(t, e.do(anon, "GET", "/api/calendars", nil), 200)
	e.setViewAccess(map[string]any{"enabled": true}, 200)
	expect(t, e.do(visitor, "GET", "/api/calendars", nil), 401)
	expect(t, e.do(visitor, "POST", "/api/view-access/login", map[string]string{"password": "newpass123"}), 200)

	// Logout locks the calendar again for that visitor.
	expect(t, e.do(visitor, "POST", "/api/view-access/logout", nil), 204)
	expect(t, e.do(visitor, "GET", "/api/calendars", nil), 401)

	// Admin sign-out also ends the admin preview.
	expect(t, e.do(e.admin, "POST", "/api/admin/logout", nil), 204)
	expect(t, e.do(e.admin, "GET", "/api/calendars", nil), 401)
}

func TestVisitorGateDoesNotAffectAPIKeys(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.configure(davPass)
	e.sync()
	ids := e.calendarIDs()
	r := e.do(e.admin, "POST", "/api/admin/api-keys", map[string]any{"name": "k", "calendar_ids": []int64{ids["Private"]}})
	expect(t, r, 201)
	var created struct{ Key string }
	r.json(t, &created)
	e.setViewAccess(map[string]any{"enabled": true, "password": "familytime"}, 200)

	// API keys work without any visitor session...
	if n := calendarNames(t, e.do(nil, "GET", "/api/v1/calendars", nil, "Authorization", "Bearer "+created.Key)); len(n) != 1 || n[0] != "Private" {
		t.Fatalf("v1 calendars = %v", n)
	}
	// ...and a visitor session grants nothing on /api/v1.
	visitor := newClient()
	expect(t, e.do(visitor, "POST", "/api/view-access/login", map[string]string{"password": "familytime"}), 200)
	expect(t, e.do(visitor, "GET", "/api/v1/calendars", nil), 401)
	expect(t, e.do(visitor, "GET", "/api/v1/events", nil), 401)
	// The API key does not unlock the frontend endpoints.
	expect(t, e.do(nil, "GET", "/api/calendars", nil, "Authorization", "Bearer "+created.Key), 401)
}

func TestVisitorLoginThrottled(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.setViewAccess(map[string]any{"enabled": true, "password": "chessclub1"}, 200)
	for i := 0; i < 5; i++ {
		expect(t, e.do(nil, "POST", "/api/view-access/login", map[string]string{"password": "guess-" + string(rune('a'+i))}), 401)
	}
	r := e.do(nil, "POST", "/api/view-access/login", map[string]string{"password": "chessclub1"})
	expect(t, r, 429)
	// Admin sign-in is throttled separately.
	expect(t, e.do(newClient(), "POST", "/api/admin/login", map[string]string{"username": adminUser, "password": adminPass}), 200)
}
