package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"

	"github.com/novapixel1010/beaconcal/plugin/caldav/caldavtest"
)

type apiEvent struct {
	ID                  int64     `json:"id"`
	CalendarID          int64     `json:"calendar_id"`
	UID                 string    `json:"uid"`
	Title               string    `json:"title"`
	Description         string    `json:"description"`
	Location            string    `json:"location"`
	Start               time.Time `json:"start"`
	End                 time.Time `json:"end"`
	AllDay              bool      `json:"all_day"`
	StartDate           string    `json:"start_date"`
	EndDate             string    `json:"end_date"`
	Timezone            string    `json:"timezone"`
	IsRecurringInstance bool      `json:"is_recurring_instance"`
}

func eventOf(t *testing.T, r resp) apiEvent {
	t.Helper()
	var body struct{ Event apiEvent }
	r.json(t, &body)
	return body.Event
}

// newKey creates an API key and returns its secret as bearer headers.
func (e *env) newKey(mode string, calIDs ...int64) []string {
	e.t.Helper()
	body := map[string]any{"name": "k-" + mode, "calendar_ids": calIDs}
	if mode != "" {
		body["access_mode"] = mode
	}
	r := e.do(e.admin, "POST", "/api/admin/api-keys", body)
	expect(e.t, r, 201)
	var created struct {
		Key    string
		APIKey struct {
			AccessMode string `json:"access_mode"`
		} `json:"api_key"`
	}
	r.json(e.t, &created)
	want := mode
	if want == "" {
		want = "read"
	}
	if created.APIKey.AccessMode != want {
		e.t.Fatalf("access_mode = %q, want %q", created.APIKey.AccessMode, want)
	}
	return []string{"Authorization", "Bearer " + created.Key}
}

func (e *env) v1Events(key []string) []apiEvent {
	e.t.Helper()
	start := time.Now().UTC().AddDate(0, 0, -10).Format(time.DateOnly)
	end := time.Now().UTC().AddDate(0, 0, 50).Format(time.DateOnly)
	r := e.do(nil, "GET", "/api/v1/events?start="+start+"&end="+end, nil, key...)
	expect(e.t, r, 200)
	var body struct{ Events []apiEvent }
	r.json(e.t, &body)
	return body.Events
}

func setupWrite(t *testing.T) (*env, map[string]int64) {
	e := newEnv(t)
	e.login()
	e.configure(davPass)
	if s := e.sync(); s.Result.Status != "ok" {
		t.Fatalf("sync: %+v", s)
	}
	return e, e.calendarIDs()
}

func objectTitle(t *testing.T, e *env, path string) string {
	t.Helper()
	o := e.dav.Object(path)
	if o == nil {
		t.Fatalf("object %s missing on server", path)
	}
	for _, ev := range o.Data.Events() {
		s, _ := ev.Props.Text(ical.PropSummary)
		return s
	}
	t.Fatalf("object %s has no event", path)
	return ""
}

func TestWriteKeyAdminManagement(t *testing.T) {
	e, ids := setupWrite(t)
	// Invalid modes are rejected; omitted means read.
	expect(t, e.do(e.admin, "POST", "/api/admin/api-keys", map[string]any{"name": "x", "calendar_ids": []int64{}, "access_mode": "admin"}), 400)
	e.newKey("", ids["Work"])
	e.newKey("write", ids["Work"])

	r := e.do(e.admin, "POST", "/api/admin/api-keys", map[string]any{"name": "toggle", "calendar_ids": []int64{ids["Work"]}})
	expect(t, r, 201)
	var created struct {
		Key    string
		APIKey struct{ ID int64 } `json:"api_key"`
	}
	r.json(t, &created)
	key := []string{"Authorization", "Bearer " + created.Key}
	path := "/api/admin/api-keys/" + itoa(created.APIKey.ID)
	body := map[string]any{"calendar_id": ids["Work"], "title": "From API", "start": time.Now().UTC().Add(72 * time.Hour).Format(time.RFC3339),
		"end": time.Now().UTC().Add(73 * time.Hour).Format(time.RFC3339)}

	expect(t, e.do(nil, "POST", "/api/v1/events", body, key...), 403)
	expect(t, e.do(e.admin, "PATCH", path, map[string]any{"access_mode": "everything"}), 400)
	r = e.do(e.admin, "PATCH", path, map[string]any{"access_mode": "write"})
	expect(t, r, 200)
	var k struct {
		AccessMode string `json:"access_mode"`
	}
	r.json(t, &k)
	if k.AccessMode != "write" {
		t.Fatalf("access_mode after patch = %q", k.AccessMode)
	}
	// The change applies to the existing secret immediately.
	expect(t, e.do(nil, "POST", "/api/v1/events", body, key...), 201)
	// GET shows the mode too.
	r = e.do(e.admin, "GET", path, nil)
	r.json(t, &k)
	if k.AccessMode != "write" {
		t.Fatalf("GET access_mode = %q", k.AccessMode)
	}
	// Downgrading takes effect at once.
	expect(t, e.do(e.admin, "PATCH", path, map[string]any{"access_mode": "read"}), 200)
	expect(t, e.do(nil, "POST", "/api/v1/events", body, key...), 403)
	// Revoked keys cannot write (or read).
	expect(t, e.do(e.admin, "PATCH", path, map[string]any{"access_mode": "write"}), 200)
	expect(t, e.do(e.admin, "DELETE", path, nil), 200)
	expect(t, e.do(nil, "POST", "/api/v1/events", body, key...), 401)
}

func TestEventWriteFlows(t *testing.T) {
	e, ids := setupWrite(t)
	key := e.newKey("write", ids["Work"], ids["Private"])
	readKey := e.newKey("read", ids["Work"], ids["Private"])
	start := time.Now().UTC().Truncate(time.Hour).Add(72 * time.Hour)

	// Create a timed event in a named time zone.
	r := e.do(nil, "POST", "/api/v1/events", map[string]any{
		"calendar_id": ids["Work"], "title": "  Planning  ", "description": "Agenda", "location": "Room 1",
		"start": start.Format(time.RFC3339), "end": start.Add(90 * time.Minute).Format(time.RFC3339), "timezone": "Europe/Berlin",
	}, key...)
	expect(t, r, 201)
	created := eventOf(t, r)
	if created.ID == 0 || created.Title != "Planning" || created.CalendarID != ids["Work"] || created.Timezone != "Europe/Berlin" ||
		!created.Start.Equal(start) || !created.End.Equal(start.Add(90*time.Minute)) || created.Location != "Room 1" {
		t.Fatalf("created = %+v", created)
	}
	if loc := r.header.Get("Location"); loc != "/api/v1/events/"+itoa(created.ID) {
		t.Errorf("Location = %q", loc)
	}
	objPath := caldavtest.CalendarPath("work") + created.UID + ".ics"
	if got := objectTitle(t, e, objPath); got != "Planning" {
		t.Fatalf("server title = %q", got)
	}
	o := e.dav.Object(objPath)
	if p := o.Data.Events()[0].Props.Get(ical.PropDateTimeStart); p == nil || p.Params.Get(ical.ParamTimezoneID) != "Europe/Berlin" {
		t.Fatalf("DTSTART = %+v", p)
	}
	if len(o.Data.Children) < 2 || o.Data.Children[0].Name != ical.CompTimezone && o.Data.Children[1].Name != ical.CompTimezone {
		t.Errorf("expected a VTIMEZONE in the written object")
	}
	// Readable with GET by id, also via a read-only key.
	r = e.do(nil, "GET", "/api/v1/events/"+itoa(created.ID), nil, readKey...)
	expect(t, r, 200)
	if got := eventOf(t, r); got.Title != "Planning" {
		t.Fatalf("GET = %+v", got)
	}

	// The ID survives a full sync.
	e.sync()
	r = e.do(nil, "GET", "/api/v1/events/"+itoa(created.ID), nil, key...)
	expect(t, r, 200)

	// PATCH merges: only the title changes; the time is kept.
	r = e.do(nil, "PATCH", "/api/v1/events/"+itoa(created.ID), map[string]any{"title": "Planning v2", "description": ""}, key...)
	expect(t, r, 200)
	patched := eventOf(t, r)
	if patched.ID != created.ID || patched.Title != "Planning v2" || patched.Description != "" || patched.Location != "Room 1" ||
		!patched.Start.Equal(start) || patched.Timezone != "Europe/Berlin" {
		t.Fatalf("patched = %+v", patched)
	}
	if got := objectTitle(t, e, objPath); got != "Planning v2" {
		t.Fatalf("server title after patch = %q", got)
	}
	// Moving the start keeps the duration.
	r = e.do(nil, "PATCH", "/api/v1/events/"+itoa(created.ID), map[string]any{"start": start.Add(time.Hour).Format(time.RFC3339)}, key...)
	expect(t, r, 200)
	if got := eventOf(t, r); !got.End.Equal(start.Add(150 * time.Minute)) {
		t.Fatalf("end after moving start = %v", got.End)
	}

	// PUT replaces the event: switch to all-day, UTC dates.
	day := start.AddDate(0, 0, 1).Format(time.DateOnly)
	r = e.do(nil, "PUT", "/api/v1/events/"+itoa(created.ID), map[string]any{
		"calendar_id": ids["Work"], "title": "Offsite", "all_day": true, "start": day,
	}, key...)
	expect(t, r, 200)
	put := eventOf(t, r)
	if !put.AllDay || put.StartDate != day || put.EndDate != start.AddDate(0, 0, 2).Format(time.DateOnly) || put.Location != "" || put.Timezone != "" {
		t.Fatalf("put = %+v", put)
	}

	// Move to another allowed calendar.
	r = e.do(nil, "PATCH", "/api/v1/events/"+itoa(created.ID), map[string]any{"calendar_id": ids["Private"]}, key...)
	expect(t, r, 200)
	moved := eventOf(t, r)
	if moved.CalendarID != ids["Private"] || moved.ID != created.ID || moved.Title != "Offsite" {
		t.Fatalf("moved = %+v", moved)
	}
	if e.dav.Object(objPath) != nil {
		t.Fatal("object still in the source calendar after a move")
	}
	newPath := caldavtest.CalendarPath("private") + created.UID + ".ics"
	if got := objectTitle(t, e, newPath); got != "Offsite" {
		t.Fatalf("moved title = %q", got)
	}
	e.sync()
	for _, ev := range e.v1Events(key) {
		if ev.UID == created.UID && ev.CalendarID != ids["Private"] {
			t.Fatalf("after sync the event is in calendar %d", ev.CalendarID)
		}
	}

	// Delete.
	expect(t, e.do(nil, "DELETE", "/api/v1/events/"+itoa(created.ID), nil, key...), 204)
	if e.dav.Object(newPath) != nil {
		t.Fatal("object still on server after delete")
	}
	expect(t, e.do(nil, "GET", "/api/v1/events/"+itoa(created.ID), nil, key...), 404)
	expect(t, e.do(nil, "DELETE", "/api/v1/events/"+itoa(created.ID), nil, key...), 404)

	// Existing (synced) events are writable too.
	var workID int64
	for _, ev := range e.v1Events(key) {
		if ev.Title == "Work meeting" {
			workID = ev.ID
		}
	}
	expect(t, e.do(nil, "PATCH", "/api/v1/events/"+itoa(workID), map[string]any{"location": "HQ"}, key...), 200)
	if o := e.dav.Object(caldavtest.CalendarPath("work") + "work-1.ics"); o == nil {
		t.Fatal("synced object missing")
	} else if loc, _ := o.Data.Events()[0].Props.Text(ical.PropLocation); loc != "HQ" {
		t.Fatalf("location = %q", loc)
	}
}

func TestEventWriteAuthorization(t *testing.T) {
	e, ids := setupWrite(t)
	writeKey := e.newKey("write", ids["Work"])
	readKey := e.newKey("", ids["Work"], ids["Private"])
	start := time.Now().UTC().Add(72 * time.Hour)
	body := func(cal int64) map[string]any {
		return map[string]any{"calendar_id": cal, "title": "T", "start": start.Format(time.RFC3339), "end": start.Add(time.Hour).Format(time.RFC3339)}
	}
	before := len(e.dav.Objects("private")) + len(e.dav.Objects("work"))

	var workID, privateID int64
	for _, ev := range e.v1Events(readKey) {
		switch ev.Title {
		case "Work meeting":
			workID = ev.ID
		case "Secret thing":
			privateID = ev.ID
		}
	}

	// Read-only key: 403 for every write, even on its own calendars.
	r := e.do(nil, "POST", "/api/v1/events", body(ids["Work"]), readKey...)
	expect(t, r, 403)
	if !strings.Contains(string(r.body), "read_only_key") {
		t.Errorf("body = %s", r.body)
	}
	expect(t, e.do(nil, "PATCH", "/api/v1/events/"+itoa(workID), map[string]any{"title": "x"}, readKey...), 403)
	expect(t, e.do(nil, "PUT", "/api/v1/events/"+itoa(workID), body(ids["Work"]), readKey...), 403)
	expect(t, e.do(nil, "DELETE", "/api/v1/events/"+itoa(workID), nil, readKey...), 403)

	// Write key on a calendar it was not granted: 403.
	expect(t, e.do(nil, "POST", "/api/v1/events", body(ids["Private"]), writeKey...), 403)
	expect(t, e.do(nil, "POST", "/api/v1/events", body(99999), writeKey...), 403)
	expect(t, e.do(nil, "PATCH", "/api/v1/events/"+itoa(privateID), map[string]any{"title": "x"}, writeKey...), 403)
	expect(t, e.do(nil, "DELETE", "/api/v1/events/"+itoa(privateID), nil, writeKey...), 403)
	expect(t, e.do(nil, "GET", "/api/v1/events/"+itoa(privateID), nil, writeKey...), 403)
	// ...nor move an allowed event into it.
	expect(t, e.do(nil, "PATCH", "/api/v1/events/"+itoa(workID), map[string]any{"calendar_id": ids["Private"]}, writeKey...), 403)
	// Unknown event: 404.
	expect(t, e.do(nil, "PATCH", "/api/v1/events/987654", map[string]any{"title": "x"}, writeKey...), 404)
	expect(t, e.do(nil, "DELETE", "/api/v1/events/987654", nil, writeKey...), 404)
	expect(t, e.do(nil, "DELETE", "/api/v1/events/abc", nil, writeKey...), 400)

	// A disabled calendar is not writable even if granted.
	expect(t, e.do(e.admin, "PATCH", "/api/admin/calendars/"+itoa(ids["Work"]), map[string]any{"enabled": false}), 200)
	expect(t, e.do(nil, "POST", "/api/v1/events", body(ids["Work"]), writeKey...), 403)
	expect(t, e.do(e.admin, "PATCH", "/api/admin/calendars/"+itoa(ids["Work"]), map[string]any{"enabled": true}), 200)

	// Visitor and admin sessions grant no write access.
	expect(t, e.do(e.admin, "POST", "/api/v1/events", body(ids["Work"])), 401)
	expect(t, e.do(nil, "POST", "/api/v1/events", body(ids["Work"])), 401)
	expect(t, e.do(e.admin, "POST", "/api/events", body(ids["Work"])), 404)

	if after := len(e.dav.Objects("private")) + len(e.dav.Objects("work")); after != before {
		t.Fatalf("server objects changed from %d to %d", before, after)
	}
	if ev := e.dav.Object(caldavtest.CalendarPath("work") + "work-1.ics"); ev == nil {
		t.Fatal("work-1 deleted")
	}
}

func TestEventWriteValidation(t *testing.T) {
	e, ids := setupWrite(t)
	key := e.newKey("write", ids["Work"])
	start := time.Now().UTC().Add(72 * time.Hour)
	ts := func(d time.Duration) string { return start.Add(d).Format(time.RFC3339) }
	cal := ids["Work"]
	for name, body := range map[string]map[string]any{
		"missing calendar":    {"title": "T", "start": ts(0), "end": ts(time.Hour)},
		"missing title":       {"calendar_id": cal, "start": ts(0), "end": ts(time.Hour)},
		"blank title":         {"calendar_id": cal, "title": "  ", "start": ts(0), "end": ts(time.Hour)},
		"long title":          {"calendar_id": cal, "title": strings.Repeat("x", 501), "start": ts(0), "end": ts(time.Hour)},
		"missing start":       {"calendar_id": cal, "title": "T", "end": ts(time.Hour)},
		"missing end":         {"calendar_id": cal, "title": "T", "start": ts(0)},
		"bad start":           {"calendar_id": cal, "title": "T", "start": "tomorrow", "end": ts(time.Hour)},
		"end before start":    {"calendar_id": cal, "title": "T", "start": ts(time.Hour), "end": ts(0)},
		"bad timezone":        {"calendar_id": cal, "title": "T", "start": ts(0), "end": ts(time.Hour), "timezone": "Mars/Olympus"},
		"all-day with tz":     {"calendar_id": cal, "title": "T", "all_day": true, "start": "2026-12-30", "timezone": "Europe/Berlin"},
		"all-day timestamp":   {"calendar_id": cal, "title": "T", "all_day": true, "start": ts(0)},
		"all-day end<=start":  {"calendar_id": cal, "title": "T", "all_day": true, "start": "2026-12-30", "end": "2026-12-30"},
		"outside sync window": {"calendar_id": cal, "title": "T", "start": "2035-01-01T10:00:00Z", "end": "2035-01-01T11:00:00Z"},
		"unknown field":       {"calendar_id": cal, "title": "T", "start": ts(0), "end": ts(time.Hour), "rrule": "FREQ=DAILY"},
	} {
		r := e.do(nil, "POST", "/api/v1/events", body, key...)
		if r.status != 400 {
			t.Errorf("%s: status %d, body %s", name, r.status, r.body)
		}
	}
	// Wrong content type.
	r := e.do(nil, "POST", "/api/v1/events", nil, append(key, "Content-Type", "text/plain")...)
	expect(t, r, 415)

	// PATCH switching to all_day needs start.
	r = e.do(nil, "POST", "/api/v1/events", map[string]any{"calendar_id": cal, "title": "T", "start": ts(0), "end": ts(time.Hour)}, key...)
	expect(t, r, 201)
	id := itoa(eventOf(t, r).ID)
	expect(t, e.do(nil, "PATCH", "/api/v1/events/"+id, map[string]any{"all_day": true}, key...), 400)
	// PUT requires calendar_id.
	expect(t, e.do(nil, "PUT", "/api/v1/events/"+id, map[string]any{"title": "T", "start": ts(0), "end": ts(time.Hour)}, key...), 400)
	if n := len(e.dav.Objects("work")); n != 2 {
		t.Fatalf("work has %d objects, want 2", n)
	}
}

func TestEventWriteUpstreamBehaviour(t *testing.T) {
	e, ids := setupWrite(t)
	key := e.newKey("write", ids["Work"], ids["Family"])
	soon := time.Now().UTC().Add(72 * time.Hour).Format("20060102T150405Z")

	// Recurring events cannot be modified.
	e.dav.AddICS("family", "weekly", "BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//t//EN\nBEGIN:VEVENT\nUID:weekly\nDTSTAMP:20260101T000000Z\nDTSTART:"+
		soon+"\nDURATION:PT1H\nRRULE:FREQ=WEEKLY;COUNT=3\nSUMMARY:Weekly\nEND:VEVENT\nEND:VCALENDAR\n")
	e.sync()
	var weekly, workID int64
	for _, ev := range e.v1Events(key) {
		if ev.Title == "Weekly" {
			weekly = ev.ID
		}
		if ev.Title == "Work meeting" {
			workID = ev.ID
		}
	}
	if weekly == 0 {
		t.Fatal("weekly event not synced")
	}
	expect(t, e.do(nil, "PATCH", "/api/v1/events/"+itoa(weekly), map[string]any{"title": "x"}, key...), 409)
	expect(t, e.do(nil, "DELETE", "/api/v1/events/"+itoa(weekly), nil, key...), 409)

	// Another client changed the event since BeaconCal last synced: the
	// update applies to the latest version (re-read with its ETag), and keeps
	// properties BeaconCal does not manage.
	e.dav.AddICS("work", "work-1", "BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//t//EN\nBEGIN:VEVENT\nUID:work-1\nDTSTAMP:20260101T000000Z\nDTSTART:"+
		soon+"\nDURATION:PT1H\nSUMMARY:Work meeting (edited elsewhere)\nCATEGORIES:KEEP\nEND:VEVENT\nEND:VCALENDAR\n")
	expect(t, e.do(nil, "PATCH", "/api/v1/events/"+itoa(workID), map[string]any{"location": "HQ"}, key...), 200)
	o := e.dav.Object(caldavtest.CalendarPath("work") + "work-1.ics")
	if cats, _ := o.Data.Events()[0].Props.Text(ical.PropCategories); cats != "KEEP" {
		t.Errorf("CATEGORIES lost: %q", cats)
	}

	// A read-only CalDAV share: clear error, nothing changes locally.
	e.dav.SetReadOnly(true)
	r := e.do(nil, "PATCH", "/api/v1/events/"+itoa(workID), map[string]any{"title": "Nope"}, key...)
	expect(t, r, 502)
	if !strings.Contains(string(r.body), "read-only") {
		t.Errorf("body = %s", r.body)
	}
	expect(t, e.do(nil, "DELETE", "/api/v1/events/"+itoa(workID), nil, key...), 502)
	start := time.Now().UTC().Add(72 * time.Hour)
	expect(t, e.do(nil, "POST", "/api/v1/events", map[string]any{"calendar_id": ids["Work"], "title": "T",
		"start": start.Format(time.RFC3339), "end": start.Add(time.Hour).Format(time.RFC3339)}, key...), 502)
	r = e.do(nil, "GET", "/api/v1/events/"+itoa(workID), nil, key...)
	expect(t, r, 200)
	if ev := eventOf(t, r); ev.Title == "Nope" || ev.Location != "HQ" {
		t.Fatalf("local copy diverged: %+v", ev)
	}
	if n := len(e.dav.Objects("work")); n != 1 {
		t.Fatalf("work has %d objects", n)
	}
	e.dav.SetReadOnly(false)

	// Deleted on the server by someone else: 404, and the stale local copy is dropped.
	e.dav.AddICS("work", "gone", "BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//t//EN\nBEGIN:VEVENT\nUID:gone\nDTSTAMP:20260101T000000Z\nDTSTART:"+
		soon+"\nDURATION:PT1H\nSUMMARY:Gone soon\nEND:VEVENT\nEND:VCALENDAR\n")
	e.sync()
	var goneID int64
	for _, ev := range e.v1Events(key) {
		if ev.Title == "Gone soon" {
			goneID = ev.ID
		}
	}
	expect(t, e.do(nil, "GET", "/api/v1/events/"+itoa(goneID), nil, key...), 200)
	removeObject(t, e, caldavtest.CalendarPath("work")+"gone.ics")
	expect(t, e.do(nil, "PATCH", "/api/v1/events/"+itoa(goneID), map[string]any{"title": "x"}, key...), 404)
	expect(t, e.do(nil, "GET", "/api/v1/events/"+itoa(goneID), nil, key...), 404)

}

// removeObject deletes an object directly on the CalDAV server, as another
// client would.
func removeObject(t *testing.T, e *env, path string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodDelete, e.dav.URL+path, nil)
	req.SetBasicAuth(davUser, davPass)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("delete %s: %d", path, res.StatusCode)
	}
}

// Background syncs and API writes of the same calendar are serialised: none
// of the writes is lost or reverted by a concurrent sync.
func TestEventWritesRaceWithSync(t *testing.T) {
	e, ids := setupWrite(t)
	key := e.newKey("write", ids["Work"])
	start := time.Now().UTC().Add(72 * time.Hour)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 5 {
			e.do(e.admin, "POST", "/api/admin/caldav/test-sync", nil)
		}
	}()
	var created []int64
	for i := range 5 {
		r := e.do(nil, "POST", "/api/v1/events", map[string]any{"calendar_id": ids["Work"], "title": "Race " + itoa(int64(i)),
			"start": start.Format(time.RFC3339), "end": start.Add(time.Hour).Format(time.RFC3339)}, key...)
		expect(t, r, 201)
		created = append(created, eventOf(t, r).ID)
	}
	<-done
	e.sync()
	got := map[int64]bool{}
	for _, ev := range e.v1Events(key) {
		got[ev.ID] = true
	}
	for _, id := range created {
		if !got[id] {
			t.Errorf("event %d missing after concurrent syncs", id)
		}
	}
	if n := len(e.dav.Objects("work")); n != 6 {
		t.Errorf("work has %d objects, want 6", n)
	}
}

// A write the CalDAV server does not really store must fail loudly instead
// of appearing in BeaconCal only.
func TestEventWritesAreConfirmedOnServer(t *testing.T) {
	e, ids := setupWrite(t)
	key := e.newKey("write", ids["Work"])
	start := time.Now().UTC().Add(72 * time.Hour)
	body := map[string]any{"calendar_id": ids["Work"], "title": "Must land",
		"start": start.Format(time.RFC3339), "end": start.Add(time.Hour).Format(time.RFC3339)}
	countLocal := func() int {
		n := 0
		for _, ev := range e.v1Events(key) {
			if ev.Title == "Must land" {
				n++
			}
		}
		return n
	}

	// A redirect (Go would otherwise turn the PUT into a GET and succeed).
	e.dav.SetRedirectWrites(e.dav.URL + "/")
	r := e.do(nil, "POST", "/api/v1/events", body, key...)
	expect(t, r, 502)
	if !strings.Contains(string(r.body), "redirected") {
		t.Errorf("body = %s", r.body)
	}
	e.dav.SetRedirectWrites("")

	// Success reported, nothing stored.
	e.dav.SetDropWrites(true)
	r = e.do(nil, "POST", "/api/v1/events", body, key...)
	expect(t, r, 502)
	if !strings.Contains(string(r.body), "not saved") {
		t.Errorf("body = %s", r.body)
	}
	if n := countLocal(); n != 0 {
		t.Fatalf("%d phantom local events", n)
	}
	e.dav.SetDropWrites(false)

	// Normal write: on the server and local.
	expect(t, e.do(nil, "POST", "/api/v1/events", body, key...), 201)
	if n := countLocal(); n != 1 {
		t.Fatalf("local events = %d", n)
	}
	found := false
	for _, o := range e.dav.Objects("work") {
		if s, _ := o.Data.Events()[0].Props.Text(ical.PropSummary); s == "Must land" {
			found = true
		}
	}
	if !found {
		t.Fatal("event not on CalDAV server")
	}
}
