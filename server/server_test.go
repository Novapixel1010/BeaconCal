package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/novapixel1010/beaconcal/internal/profile"
	"github.com/novapixel1010/beaconcal/plugin/caldav/caldavtest"
	"github.com/novapixel1010/beaconcal/store"
)

const (
	adminUser = "admin"
	adminPass = "correct-horse-battery"
	davUser   = "alice"
	davPass   = "dav-secret-password"
)

type env struct {
	t     *testing.T
	srv   *Server
	http  *httptest.Server
	dav   *caldavtest.Server
	admin *http.Client // has a cookie jar
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	prof := &profile.Profile{
		EncryptionKey:   bytes.Repeat([]byte{9}, 32),
		AdminUsername:   adminUser,
		AdminPassword:   adminPass,
		SessionTTL:      time.Hour,
		DefaultTimezone: time.UTC,
		SyncPastDays:    30,
		SyncFutureDays:  60,
		CalDAVTimeout:   5 * time.Second,
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := New(ctx, prof, st, log)
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv.Handler)
	t.Cleanup(hs.Close)

	dav := caldavtest.New(davUser, davPass)
	t.Cleanup(dav.Close)
	soon := time.Now().UTC().Add(48 * time.Hour).Format("20060102T150405Z")
	later := time.Now().UTC().Add(49 * time.Hour).Format("20060102T150405Z")
	for _, c := range []struct{ slug, name, color, title string }{
		{"work", "Work", "#FF0000FF", "Work meeting"},
		{"private", "Private", "#00FF00", "Secret thing"},
		{"family", "Family", "", "Dinner"},
	} {
		dav.AddCalendar(c.slug, c.name, c.color)
		dav.AddICS(c.slug, c.slug+"-1", "BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//t//EN\nBEGIN:VEVENT\nUID:"+c.slug+
			"-1\nDTSTAMP:20260101T000000Z\nDTSTART:"+soon+"\nDTEND:"+later+"\nSUMMARY:"+c.title+"\nEND:VEVENT\nEND:VCALENDAR\n")
	}

	jar, _ := cookiejar.New(nil)
	return &env{t: t, srv: srv, http: hs, dav: dav, admin: &http.Client{Jar: jar}}
}

type resp struct {
	status int
	header http.Header
	body   []byte
}

func (r resp) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("decode %s: %v", r.body, err)
	}
}

func (e *env) do(c *http.Client, method, path string, body any, headers ...string) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.http.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, res.Header, b}
}

func expect(t *testing.T, r resp, status int) {
	t.Helper()
	if r.status != status {
		t.Fatalf("status = %d, want %d; body: %s", r.status, status, r.body)
	}
}

func (e *env) login() {
	e.t.Helper()
	expect(e.t, e.do(e.admin, "POST", "/api/admin/login", map[string]string{"username": adminUser, "password": adminPass}), 200)
}

func (e *env) configure(password string) {
	e.t.Helper()
	expect(e.t, e.do(e.admin, "PUT", "/api/admin/caldav", map[string]any{
		"server_url": e.dav.URL + "/", "username": davUser, "password": password, "sync_interval_seconds": 600,
	}), 200)
}

type syncResp struct {
	Result struct {
		Status         string `json:"status"`
		Message        string `json:"message"`
		CalendarsFound int    `json:"calendars_found"`
		EventsSynced   int    `json:"events_synced"`
	} `json:"result"`
	Config struct {
		LastSyncStatus string `json:"last_sync_status"`
		LastSyncError  string `json:"last_sync_error"`
	} `json:"config"`
}

func (e *env) sync() syncResp {
	e.t.Helper()
	r := e.do(e.admin, "POST", "/api/admin/caldav/test-sync", nil)
	expect(e.t, r, 200)
	var s syncResp
	r.json(e.t, &s)
	return s
}

type adminCal struct {
	ID                  int64  `json:"id"`
	Name                string `json:"name"`
	Color               string `json:"color"`
	IsVisibleOnFrontend bool   `json:"is_visible_on_frontend"`
	Enabled             bool   `json:"enabled"`
	Status              string `json:"status"`
}

func (e *env) calendarIDs() map[string]int64 {
	e.t.Helper()
	r := e.do(e.admin, "GET", "/api/admin/calendars", nil)
	expect(e.t, r, 200)
	var body struct{ Calendars []adminCal }
	r.json(e.t, &body)
	out := map[string]int64{}
	for _, c := range body.Calendars {
		out[c.Name] = c.ID
	}
	return out
}

func calendarNames(t *testing.T, r resp) []string {
	t.Helper()
	var body struct {
		Calendars []struct{ Name string } `json:"calendars"`
	}
	r.json(t, &body)
	var names []string
	for _, c := range body.Calendars {
		names = append(names, c.Name)
	}
	slices.Sort(names)
	return names
}

func eventTitles(t *testing.T, r resp) []string {
	t.Helper()
	var body struct {
		Events []struct{ Title string } `json:"events"`
	}
	r.json(t, &body)
	var titles []string
	for _, e := range body.Events {
		titles = append(titles, e.Title)
	}
	slices.Sort(titles)
	return titles
}

func TestAdminAuthentication(t *testing.T) {
	e := newEnv(t)

	// Every admin endpoint, known or not, any method, is 401 without a session.
	for _, rq := range [][2]string{
		{"GET", "/api/admin/session"}, {"GET", "/api/admin/caldav"}, {"PUT", "/api/admin/caldav"},
		{"POST", "/api/admin/caldav/test-sync"}, {"GET", "/api/admin/calendars"}, {"PATCH", "/api/admin/calendars/1"},
		{"GET", "/api/admin/api-keys"}, {"POST", "/api/admin/api-keys"}, {"DELETE", "/api/admin/api-keys/1"},
		{"GET", "/api/admin/nope"}, {"DELETE", "/api/admin/caldav"},
	} {
		if r := e.do(nil, rq[0], rq[1], nil); r.status != 401 {
			t.Errorf("%s %s = %d, want 401", rq[0], rq[1], r.status)
		}
	}
	// A forged session cookie is rejected too.
	expect(t, e.do(nil, "GET", "/api/admin/session", nil, "Cookie", "beaconcal_session=forged"), 401)

	expect(t, e.do(e.admin, "POST", "/api/admin/login", map[string]string{"username": "", "password": "x"}), 400)
	expect(t, e.do(e.admin, "POST", "/api/admin/login", map[string]string{"username": adminUser, "password": ""}), 400)
	expect(t, e.do(e.admin, "POST", "/api/admin/login", map[string]string{"username": adminUser, "password": "wrong"}), 401)
	expect(t, e.do(e.admin, "POST", "/api/admin/login", map[string]string{"username": "ghost", "password": "wrong"}), 401)

	e.login()
	r := e.do(e.admin, "GET", "/api/admin/session", nil)
	expect(t, r, 200)
	var sess struct {
		Authenticated bool
		Username      string
	}
	r.json(t, &sess)
	if !sess.Authenticated || sess.Username != adminUser {
		t.Fatalf("session = %+v", sess)
	}
	// Cross-origin state changes are refused even with a valid session.
	expect(t, e.do(e.admin, "POST", "/api/admin/api-keys", map[string]any{"name": "x"}, "Origin", "https://evil.example"), 403)

	expect(t, e.do(e.admin, "POST", "/api/admin/logout", nil), 204)
	expect(t, e.do(e.admin, "GET", "/api/admin/session", nil), 401)
}

func TestLoginLockout(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 5; i++ {
		expect(t, e.do(nil, "POST", "/api/admin/login", map[string]string{"username": adminUser, "password": "bad"}), 401)
	}
	r := e.do(nil, "POST", "/api/admin/login", map[string]string{"username": adminUser, "password": adminPass})
	expect(t, r, 429)
	if r.header.Get("Retry-After") == "" {
		t.Error("missing Retry-After")
	}
}

func TestCalDAVConfigNeverReturnsSecrets(t *testing.T) {
	e := newEnv(t)
	e.login()
	r := e.do(e.admin, "GET", "/api/admin/caldav", nil)
	expect(t, r, 200)
	if !strings.Contains(string(r.body), `"configured":false`) {
		t.Errorf("expected unconfigured state: %s", r.body)
	}
	expect(t, e.do(e.admin, "PUT", "/api/admin/caldav", map[string]any{"server_url": "ftp://x"}), 400)
	expect(t, e.do(e.admin, "PUT", "/api/admin/caldav", map[string]any{"server_url": "https://u:p@x"}), 400)
	e.configure(davPass)

	cfg, err := e.srv.Store.GetCalDAVConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EncryptedPassword == "" || strings.Contains(cfg.EncryptedPassword, davPass) {
		t.Fatalf("password not encrypted at rest: %q", cfg.EncryptedPassword)
	}
	r = e.do(e.admin, "GET", "/api/admin/caldav", nil)
	if strings.Contains(string(r.body), davPass) || strings.Contains(string(r.body), cfg.EncryptedPassword) {
		t.Fatalf("response leaks password: %s", r.body)
	}
	if !strings.Contains(string(r.body), `"has_password":true`) {
		t.Errorf("expected has_password: %s", r.body)
	}

	// Saving without a password keeps the stored one.
	expect(t, e.do(e.admin, "PUT", "/api/admin/caldav", map[string]any{"server_url": e.dav.URL + "/", "username": davUser}), 200)
	if s := e.sync(); s.Result.Status != "ok" {
		t.Fatalf("sync after keeping password: %+v", s)
	}
}

func TestVisibilityAndAPIKeyScoping(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.configure(davPass)
	s := e.sync()
	if s.Result.Status != "ok" || s.Result.CalendarsFound != 3 || s.Result.EventsSynced != 3 {
		t.Fatalf("sync = %+v", s)
	}
	ids := e.calendarIDs()

	// New calendars are hidden from the frontend by default.
	r := e.do(nil, "GET", "/api/calendars", nil)
	expect(t, r, 200)
	if n := calendarNames(t, r); len(n) != 0 {
		t.Fatalf("frontend calendars before opt-in: %v", n)
	}
	r = e.do(e.admin, "PATCH", "/api/admin/calendars", map[string]any{"calendars": []map[string]any{
		{"id": ids["Work"], "is_visible_on_frontend": true},
		{"id": ids["Family"], "is_visible_on_frontend": true},
	}})
	expect(t, r, 200)
	expect(t, e.do(e.admin, "PATCH", "/api/admin/calendars/999", map[string]any{"enabled": false}), 404)

	if n := calendarNames(t, e.do(nil, "GET", "/api/calendars", nil)); !slices.Equal(n, []string{"Family", "Work"}) {
		t.Fatalf("frontend calendars = %v", n)
	}
	if ti := eventTitles(t, e.do(nil, "GET", "/api/events", nil)); !slices.Equal(ti, []string{"Dinner", "Work meeting"}) {
		t.Fatalf("frontend events = %v", ti)
	}
	// Hidden calendars cannot be requested from the public API.
	expect(t, e.do(nil, "GET", "/api/events?calendar_id="+itoa(ids["Private"]), nil), 404)
	expect(t, e.do(nil, "GET", "/api/events?start=nope", nil), 400)

	// Disabled calendars disappear from the frontend.
	expect(t, e.do(e.admin, "PATCH", "/api/admin/calendars/"+itoa(ids["Family"]), map[string]any{"enabled": false}), 200)
	if n := calendarNames(t, e.do(nil, "GET", "/api/calendars", nil)); !slices.Equal(n, []string{"Work"}) {
		t.Fatalf("frontend calendars after disable = %v", n)
	}

	// Create a key for the hidden "Private" calendar only.
	r = e.do(e.admin, "POST", "/api/admin/api-keys", map[string]any{"name": "Dashboard", "calendar_ids": []int64{ids["Private"]}})
	expect(t, r, 201)
	var created struct {
		Key    string
		APIKey struct {
			ID          int64
			KeyPrefix   string  `json:"key_prefix"`
			CalendarIDs []int64 `json:"calendar_ids"`
			AccessMode  string  `json:"access_mode"`
		} `json:"api_key"`
	}
	r.json(t, &created)
	key := created.Key
	if !strings.HasPrefix(key, "bcal_") || !strings.HasPrefix(key, created.APIKey.KeyPrefix) {
		t.Fatalf("created = %+v", created)
	}
	// The plaintext key is never returned again.
	r = e.do(e.admin, "GET", "/api/admin/api-keys", nil)
	if strings.Contains(string(r.body), key) {
		t.Fatal("key listing leaks the secret")
	}
	keyPath := "/api/admin/api-keys/" + itoa(created.APIKey.ID)
	r = e.do(e.admin, "GET", keyPath, nil)
	expect(t, r, 200)
	if n := calendarNames(t, r); !slices.Equal(n, []string{"Private"}) || strings.Contains(string(r.body), key) {
		t.Fatalf("inspect key: %s", r.body)
	}

	bearer := []string{"Authorization", "Bearer " + key}
	// Hidden-from-frontend calendar is readable via its API key.
	if n := calendarNames(t, e.do(nil, "GET", "/api/v1/calendars", nil, bearer...)); !slices.Equal(n, []string{"Private"}) {
		t.Fatalf("v1 calendars = %v", n)
	}
	if ti := eventTitles(t, e.do(nil, "GET", "/api/v1/events", nil, bearer...)); !slices.Equal(ti, []string{"Secret thing"}) {
		t.Fatalf("v1 events = %v", ti)
	}
	// X-API-Key header works too, and explicit allowed calendar_id filters.
	r = e.do(nil, "GET", "/api/v1/events?calendar_id="+itoa(ids["Private"]), nil, "X-API-Key", key)
	expect(t, r, 200)
	// Unauthorized calendar_id is an explicit 403, even if it is public.
	expect(t, e.do(nil, "GET", "/api/v1/events?calendar_id="+itoa(ids["Work"]), nil, bearer...), 403)
	expect(t, e.do(nil, "GET", "/api/v1/events?calendar_id="+itoa(ids["Private"])+","+itoa(ids["Work"]), nil, bearer...), 403)

	// Keys are read-only by default: event writes are refused with 403,
	// and writes to anything that is not an event are 405.
	if k := created.APIKey; k.AccessMode != "read" {
		t.Fatalf("default access_mode = %q, want read", k.AccessMode)
	}
	expect(t, e.do(nil, "POST", "/api/v1/events", map[string]any{"calendar_id": ids["Private"], "title": "x"}, bearer...), 403)
	for _, m := range []string{"PUT", "PATCH", "DELETE"} {
		expect(t, e.do(nil, m, "/api/v1/events/1", map[string]any{"title": "x"}, bearer...), 403)
	}
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		for _, p := range []string{"/api/v1/calendars", "/api/v1/anything", "/api/v1/events/1/x"} {
			r := e.do(nil, m, p, nil, bearer...)
			if r.status != 405 || r.header.Get("Allow") == "" {
				t.Errorf("%s %s = %d, want 405 with Allow", m, p, r.status)
			}
		}
	}
	for _, m := range []string{"PUT", "PATCH", "DELETE"} {
		expect(t, e.do(nil, m, "/api/v1/events", nil, bearer...), 405)
	}
	expect(t, e.do(nil, "POST", "/api/v1/events/1", nil, bearer...), 405)
	expect(t, e.do(nil, "GET", "/api/v1/calendars", nil), 401)
	expect(t, e.do(nil, "GET", "/api/v1/calendars", nil, "Authorization", "Basic abc"), 401)
	expect(t, e.do(nil, "GET", "/api/v1/calendars", nil, "Authorization", "Bearer garbage"), 401)
	expect(t, e.do(nil, "GET", "/api/v1/calendars", nil, "Authorization", "Bearer "+key+"x"), 401)
	expect(t, e.do(nil, "GET", "/api/v1/nope", nil, bearer...), 404)
	// The admin session cookie does not grant API access.
	expect(t, e.do(e.admin, "GET", "/api/v1/calendars", nil), 401)

	// Update scope without regenerating the key.
	r = e.do(e.admin, "PATCH", keyPath, map[string]any{"calendar_ids": []int64{ids["Private"], ids["Work"], ids["Family"]}})
	expect(t, r, 200)
	expect(t, e.do(e.admin, "PATCH", keyPath, map[string]any{"calendar_ids": []int64{12345}}), 400)
	// Family is disabled, so it is omitted even though it is granted.
	if n := calendarNames(t, e.do(nil, "GET", "/api/v1/calendars", nil, bearer...)); !slices.Equal(n, []string{"Private", "Work"}) {
		t.Fatalf("v1 calendars after scope change = %v", n)
	}
	expect(t, e.do(nil, "GET", "/api/v1/events?calendar_id="+itoa(ids["Family"]), nil, bearer...), 403)

	// A granted calendar removed on the server is flagged missing and omitted.
	e.dav.RemoveCalendar("private")
	if s := e.sync(); s.Result.Status != "ok" {
		t.Fatalf("sync after removal = %+v", s)
	}
	if n := calendarNames(t, e.do(nil, "GET", "/api/v1/calendars", nil, bearer...)); !slices.Equal(n, []string{"Work"}) {
		t.Fatalf("v1 calendars after server removal = %v", n)
	}
	r = e.do(e.admin, "GET", keyPath, nil)
	var inspected struct {
		Calendars []struct{ Name, Status string }
	}
	r.json(t, &inspected)
	statuses := map[string]string{}
	for _, c := range inspected.Calendars {
		statuses[c.Name] = c.Status
	}
	if statuses["Private"] != "missing" || statuses["Family"] != "disabled" || statuses["Work"] != "active" {
		t.Fatalf("grant statuses = %v", statuses)
	}
	// It comes back when the server lists it again, with its grant intact.
	e.dav.AddCalendar("private", "Private", "")
	e.sync()
	if n := calendarNames(t, e.do(nil, "GET", "/api/v1/calendars", nil, bearer...)); !slices.Equal(n, []string{"Private", "Work"}) {
		t.Fatalf("v1 calendars after reappearance = %v", n)
	}

	// Revocation.
	expect(t, e.do(e.admin, "DELETE", keyPath, nil), 200)
	expect(t, e.do(nil, "GET", "/api/v1/calendars", nil, bearer...), 401)
	expect(t, e.do(e.admin, "PATCH", keyPath, map[string]any{"name": "again"}), 409)
	r = e.do(e.admin, "GET", keyPath, nil)
	if !strings.Contains(string(r.body), `"status":"revoked"`) {
		t.Fatalf("revoked key status: %s", r.body)
	}
}

func TestCalDAVErrorsAreActionable(t *testing.T) {
	e := newEnv(t)
	e.login()

	expect(t, e.do(e.admin, "POST", "/api/admin/caldav/test-sync", nil), 400) // not configured

	e.configure("wrong-password")
	s := e.sync()
	if s.Result.Status != "error" || !strings.Contains(s.Result.Message, "rejected the credentials") ||
		s.Config.LastSyncStatus != "error" || s.Config.LastSyncError == "" {
		t.Fatalf("auth failure = %+v", s)
	}

	expect(t, e.do(e.admin, "PUT", "/api/admin/caldav", map[string]any{
		"server_url": "http://127.0.0.1:1/", "username": davUser, "password": davPass,
	}), 200)
	if s := e.sync(); s.Result.Status != "error" || !strings.Contains(s.Result.Message, "Could not connect") {
		t.Fatalf("connection failure = %+v", s)
	}

	e.configure(davPass)
	e.srv.Profile.CalDAVTimeout = 200 * time.Millisecond
	e.dav.SetDelay(time.Second)
	if s := e.sync(); s.Result.Status != "error" || !strings.Contains(s.Result.Message, "Timed out") {
		t.Fatalf("timeout = %+v", s)
	}
	e.dav.SetDelay(0)
	e.srv.Profile.CalDAVTimeout = 5 * time.Second

	if s := e.sync(); s.Result.Status != "ok" {
		t.Fatalf("recovery = %+v", s)
	}
	for _, slug := range []string{"work", "private", "family"} {
		e.dav.RemoveCalendar(slug)
	}
	s = e.sync()
	if s.Result.Status != "warning" || !strings.Contains(s.Result.Message, "no event calendars were found") {
		t.Fatalf("empty list = %+v", s)
	}
	// An empty listing does not wipe known calendars.
	if len(e.calendarIDs()) != 3 {
		t.Fatal("calendars should be kept on an empty listing")
	}
}

func TestFrontendFallback(t *testing.T) {
	e := newEnv(t)
	r := e.do(nil, "GET", "/some/client/route", nil)
	if r.status != 200 && r.status != 503 {
		t.Fatalf("frontend status = %d", r.status)
	}
	expect(t, e.do(nil, "GET", "/api/unknown", nil), 404)
	expect(t, e.do(nil, "GET", "/api/healthz", nil), 200)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
