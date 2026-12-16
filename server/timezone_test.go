package server

import (
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"

	"github.com/novapixel1010/beaconcal/plugin/caldav/caldavtest"
)

type tzSetting struct {
	Timezone  string `json:"timezone"`
	Effective string `json:"effective"`
	Default   string `json:"default"`
}

func TestCalendarTimezoneSetting(t *testing.T) {
	e, ids := setupWrite(t)
	key := e.newKey("write", ids["Work"])

	r := e.do(e.admin, "GET", "/api/admin/timezone", nil)
	expect(t, r, 200)
	var tz tzSetting
	r.json(t, &tz)
	if tz != (tzSetting{Timezone: "", Effective: "UTC", Default: "UTC"}) {
		t.Fatalf("initial = %+v", tz)
	}
	for _, bad := range []string{"Mars/Olympus", "Local", "../etc/passwd", "/etc/localtime"} {
		expect(t, e.do(e.admin, "PUT", "/api/admin/timezone", map[string]any{"timezone": bad}), 400)
	}
	expect(t, e.do(nil, "PUT", "/api/admin/timezone", map[string]any{"timezone": "America/Chicago"}), 401)
	r = e.do(e.admin, "PUT", "/api/admin/timezone", map[string]any{"timezone": "America/Chicago"})
	expect(t, r, 200)
	r.json(t, &tz)
	if tz.Timezone != "America/Chicago" || tz.Effective != "America/Chicago" {
		t.Fatalf("after put = %+v", tz)
	}

	// Calendar listings report it, for the web view and for integrations.
	var cals struct{ Timezone string }
	e.do(nil, "GET", "/api/v1/calendars", nil, key...).json(t, &cals)
	if cals.Timezone != "America/Chicago" {
		t.Fatalf("v1 timezone = %q", cals.Timezone)
	}
	expect(t, e.do(e.admin, "PATCH", "/api/admin/calendars/"+itoa(ids["Work"]), map[string]any{"is_visible_on_frontend": true}), 200)
	e.do(nil, "GET", "/api/calendars", nil).json(t, &cals)
	if cals.Timezone != "America/Chicago" {
		t.Fatalf("public timezone = %q", cals.Timezone)
	}

	// API writes without a timezone use the calendar zone; "UTC" opts out.
	start := time.Now().UTC().Truncate(time.Hour).Add(72 * time.Hour)
	body := map[string]any{"calendar_id": ids["Work"], "title": "Local", "start": start.Format(time.RFC3339), "end": start.Add(time.Hour).Format(time.RFC3339)}
	r = e.do(nil, "POST", "/api/v1/events", body, key...)
	expect(t, r, 201)
	ev := eventOf(t, r)
	if ev.Timezone != "America/Chicago" || !ev.Start.Equal(start) {
		t.Fatalf("created = %+v", ev)
	}
	// Responses give times in the calendar zone, with its UTC offset.
	chi, _ := time.LoadLocation("America/Chicago")
	if want := `"start":"` + start.In(chi).Format(time.RFC3339) + `"`; !strings.Contains(string(r.body), want) {
		t.Fatalf("create response %s lacks %s", r.body, want)
	}
	lr := e.do(nil, "GET", "/api/v1/events?start="+start.Format(time.DateOnly)+"&end="+start.AddDate(0, 0, 2).Format(time.DateOnly), nil, key...)
	expect(t, lr, 200)
	if !strings.Contains(string(lr.body), `"timezone":"America/Chicago","events"`) ||
		!strings.Contains(string(lr.body), start.In(chi).Format(time.RFC3339)) {
		t.Fatalf("list response = %s", lr.body)
	}
	// Date-only query parameters are days in the calendar zone: an event at
	// 23:30 Chicago time (05:30 UTC the next day) belongs to its Chicago day.
	late := time.Date(start.Year(), start.Month(), start.Day(), 23, 30, 0, 0, chi)
	expect(t, e.do(nil, "POST", "/api/v1/events", map[string]any{"calendar_id": ids["Work"], "title": "Late",
		"start": late.Format(time.RFC3339), "end": late.Add(20 * time.Minute).Format(time.RFC3339)}, key...), 201)
	lateDay := late.Format(time.DateOnly)
	dr := e.do(nil, "GET", "/api/v1/events?start="+lateDay+"&end="+late.AddDate(0, 0, 1).Format(time.DateOnly), nil, key...)
	expect(t, dr, 200)
	if !strings.Contains(string(dr.body), `"title":"Late"`) {
		t.Fatalf("late event missing from its Chicago day: %s", dr.body)
	}
	dr = e.do(nil, "GET", "/api/v1/events?start="+late.AddDate(0, 0, 1).Format(time.DateOnly)+"&end="+late.AddDate(0, 0, 2).Format(time.DateOnly), nil, key...)
	if strings.Contains(string(dr.body), `"title":"Late"`) {
		t.Fatalf("late event leaked into the next Chicago day: %s", dr.body)
	}

	// All-day events are dates: midnight in the calendar zone.
	r = e.do(nil, "POST", "/api/v1/events", map[string]any{"calendar_id": ids["Work"], "title": "Day off", "all_day": true,
		"start": start.Format(time.DateOnly)}, key...)
	expect(t, r, 201)
	day0 := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, chi)
	if want := `"start":"` + day0.Format(time.RFC3339) + `"`; !strings.Contains(string(r.body), want) ||
		!strings.Contains(string(r.body), `"start_date":"`+start.Format(time.DateOnly)+`"`) {
		t.Fatalf("all-day response %s lacks %s", r.body, want)
	}
	o := e.dav.Object(caldavtest.CalendarPath("work") + ev.UID + ".ics")
	if p := o.Data.Events()[0].Props.Get(ical.PropDateTimeStart); p.Params.Get(ical.ParamTimezoneID) != "America/Chicago" {
		t.Fatalf("DTSTART = %+v", p)
	}
	body["timezone"] = "UTC"
	r = e.do(nil, "POST", "/api/v1/events", body, key...)
	expect(t, r, 201)
	if ev := eventOf(t, r); ev.Timezone != "UTC" {
		t.Fatalf("explicit UTC = %+v", ev)
	}
	// PATCH keeps an event's own zone.
	r = e.do(nil, "PATCH", "/api/v1/events/"+itoa(eventOf(t, r).ID), map[string]any{"title": "Still UTC"}, key...)
	expect(t, r, 200)
	if ev := eventOf(t, r); ev.Timezone != "UTC" {
		t.Fatalf("patched = %+v", ev)
	}

	// Floating times are interpreted in the calendar zone.
	day := time.Now().UTC().AddDate(0, 0, 5).Format("20060102")
	e.dav.AddICS("work", "floating", "BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//t//EN\nBEGIN:VEVENT\nUID:floating\nDTSTAMP:20260101T000000Z\nDTSTART:"+
		day+"T090000\nDTEND:"+day+"T100000\nSUMMARY:Floating\nEND:VEVENT\nEND:VCALENDAR\n")
	e.sync()
	chicago, _ := time.LoadLocation("America/Chicago")
	d, _ := time.ParseInLocation("20060102", day, chicago)
	want := d.Add(9 * time.Hour)
	found := false
	for _, ev := range e.v1Events(key) {
		if ev.Title == "Floating" {
			found = true
			if !ev.Start.Equal(want) {
				t.Fatalf("floating start = %v, want %v", ev.Start, want)
			}
		}
	}
	if !found {
		t.Fatal("floating event not synced")
	}

	// Resetting falls back to the server default.
	r = e.do(e.admin, "PUT", "/api/admin/timezone", map[string]any{"timezone": ""})
	expect(t, r, 200)
	r.json(t, &tz)
	if tz.Timezone != "" || tz.Effective != "UTC" {
		t.Fatalf("after reset = %+v", tz)
	}
}
