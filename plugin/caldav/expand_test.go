package caldav

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

func parseICS(t *testing.T, ics string) *ical.Calendar {
	t.Helper()
	cal, err := ical.NewDecoder(strings.NewReader(strings.ReplaceAll(ics, "\n", "\r\n"))).Decode()
	if err != nil {
		t.Fatal(err)
	}
	return cal
}

func objs(cals ...*ical.Calendar) []Object {
	out := make([]Object, len(cals))
	for i, c := range cals {
		out[i] = Object{Path: fmt.Sprintf("/cal/%d.ics", i), ETag: `"e"`, Data: c}
	}
	return out
}

func wrap(body string) string {
	return "BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//test//EN\n" + body + "END:VCALENDAR\n"
}

var (
	winStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	winEnd   = time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
)

func TestExpandSingleAndAllDay(t *testing.T) {
	cal := parseICS(t, wrap(`BEGIN:VEVENT
UID:single
DTSTAMP:20260101T000000Z
DTSTART;TZID=America/New_York:20260110T090000
DTEND;TZID=America/New_York:20260110T100000
SUMMARY:Standup\, daily
LOCATION:Room 1
END:VEVENT
BEGIN:VEVENT
UID:allday
DTSTAMP:20260101T000000Z
DTSTART;VALUE=DATE:20260115
SUMMARY:Holiday
END:VEVENT
BEGIN:VEVENT
UID:outside
DTSTAMP:20260101T000000Z
DTSTART:20250101T000000Z
DTEND:20250101T010000Z
SUMMARY:Old
END:VEVENT
`))
	occ, warns := Expand(objs(cal), winStart, winEnd, time.UTC)
	if len(warns) != 0 {
		t.Fatalf("warnings: %v", warns)
	}
	if len(occ) != 2 {
		t.Fatalf("got %d occurrences: %+v", len(occ), occ)
	}
	if o := occ[0]; o.UID != "single" || o.Title != "Standup, daily" || o.Timezone != "America/New_York" ||
		!o.Start.Equal(time.Date(2026, 1, 10, 14, 0, 0, 0, time.UTC)) || o.End.Sub(o.Start) != time.Hour || o.Recurring {
		t.Errorf("single: %+v", o)
	}
	if o := occ[1]; !o.AllDay || !o.Start.Equal(time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)) ||
		!o.End.Equal(time.Date(2026, 1, 16, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("allday: %+v", o)
	}
}

func TestExpandRecurrenceWithExdateAndOverrides(t *testing.T) {
	cal := parseICS(t, wrap(`BEGIN:VEVENT
UID:weekly
DTSTAMP:20260101T000000Z
DTSTART:20251229T100000Z
DTEND:20251229T110000Z
RRULE:FREQ=WEEKLY;COUNT=6
EXDATE:20260112T100000Z
SUMMARY:Weekly
END:VEVENT
BEGIN:VEVENT
UID:weekly
DTSTAMP:20260101T000000Z
RECURRENCE-ID:20260105T100000Z
DTSTART:20260105T150000Z
DTEND:20260105T160000Z
SUMMARY:Weekly (moved)
END:VEVENT
BEGIN:VEVENT
UID:weekly
DTSTAMP:20260101T000000Z
RECURRENCE-ID:20260119T100000Z
DTSTART:20260119T100000Z
DTEND:20260119T110000Z
STATUS:CANCELLED
SUMMARY:Weekly
END:VEVENT
BEGIN:VEVENT
UID:gone
DTSTAMP:20260101T000000Z
DTSTART:20260120T100000Z
STATUS:CANCELLED
SUMMARY:Cancelled
END:VEVENT
`))
	occ, warns := Expand(objs(cal), winStart, winEnd, time.UTC)
	if len(warns) != 0 {
		t.Fatalf("warnings: %v", warns)
	}
	// Instances: Dec 29 (before window), Jan 5 (moved), Jan 12 (EXDATE),
	// Jan 19 (cancelled), Jan 26, Feb 2 (after window).
	var got []string
	for _, o := range occ {
		if !o.Recurring {
			t.Errorf("%s should be a recurring instance", o.Title)
		}
		got = append(got, o.Start.Format("01-02T15")+" "+o.Title)
	}
	want := []string{"01-05T15 Weekly (moved)", "01-26T10 Weekly"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestExpandAllDayRecurringAndFloating(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	cal := parseICS(t, wrap(`BEGIN:VEVENT
UID:bday
DTSTAMP:20260101T000000Z
DTSTART;VALUE=DATE:20200120
DTEND;VALUE=DATE:20200121
RRULE:FREQ=YEARLY
SUMMARY:Birthday
END:VEVENT
BEGIN:VEVENT
UID:floating
DTSTAMP:20260101T000000Z
DTSTART:20260103T080000
DURATION:PT30M
SUMMARY:Floating
END:VEVENT
BEGIN:VEVENT
UID:badtz
DTSTAMP:20260101T000000Z
DTSTART;TZID=Custom Outlook Zone:20260104T080000
DTEND;TZID=Custom Outlook Zone:20260104T090000
SUMMARY:Unknown zone
END:VEVENT
`))
	occ, warns := Expand(objs(cal), winStart, winEnd, ny)
	if len(warns) != 0 {
		t.Fatalf("warnings: %v", warns)
	}
	if len(occ) != 3 {
		t.Fatalf("got %+v", occ)
	}
	if o := occ[0]; o.UID != "floating" || !o.Start.Equal(time.Date(2026, 1, 3, 13, 0, 0, 0, time.UTC)) || o.End.Sub(o.Start) != 30*time.Minute {
		t.Errorf("floating: %+v", o)
	}
	if o := occ[1]; o.UID != "badtz" || o.Timezone != "America/New_York" {
		t.Errorf("unknown tz should fall back to default: %+v", o)
	}
	if o := occ[2]; o.UID != "bday" || !o.AllDay || o.Start.Format(time.DateOnly) != "2026-01-20" || o.End.Format(time.DateOnly) != "2026-01-21" {
		t.Errorf("birthday: %+v", o)
	}
}

func TestExpandSkipsMalformed(t *testing.T) {
	cal := parseICS(t, wrap(`BEGIN:VEVENT
UID:nostart
DTSTAMP:20260101T000000Z
SUMMARY:No start
END:VEVENT
BEGIN:VEVENT
UID:ok
DTSTAMP:20260101T000000Z
DTSTART:20260110T100000Z
END:VEVENT
`))
	occ, warns := Expand(objs(cal), winStart, winEnd, time.UTC)
	if len(occ) != 1 || occ[0].Title != "(No title)" || len(warns) != 1 {
		t.Fatalf("occ=%+v warns=%v", occ, warns)
	}
}

func TestExpandIncludesUnalignedDTSTART(t *testing.T) {
	// Thursday start with a Mon/Wed rule: DTSTART is still the first of COUNT=3.
	cal := parseICS(t, wrap(`BEGIN:VEVENT
UID:x
DTSTAMP:20260101T000000Z
DTSTART:20260101T090000Z
DTEND:20260101T100000Z
RRULE:FREQ=WEEKLY;BYDAY=MO,WE;COUNT=3
SUMMARY:X
END:VEVENT
`))
	occ, _ := Expand(objs(cal), winStart, winEnd, time.UTC)
	var got []string
	for _, o := range occ {
		got = append(got, o.Start.Format("01-02"))
	}
	if want := "01-01|01-05|01-07"; strings.Join(got, "|") != want {
		t.Fatalf("got %v, want %s", got, want)
	}
}

func TestExpandInstanceKeysAndObjectPaths(t *testing.T) {
	cal := parseICS(t, wrap(`BEGIN:VEVENT
UID:r
DTSTAMP:20260101T000000Z
DTSTART:20260105T100000Z
DTEND:20260105T110000Z
RRULE:FREQ=DAILY;COUNT=2
SUMMARY:R
END:VEVENT
BEGIN:VEVENT
UID:r
DTSTAMP:20260101T000000Z
RECURRENCE-ID:20260106T100000Z
DTSTART:20260106T150000Z
DTEND:20260106T160000Z
SUMMARY:R moved
END:VEVENT
BEGIN:VEVENT
UID:s
DTSTAMP:20260101T000000Z
DTSTART:20260107T100000Z
SUMMARY:S
END:VEVENT
`))
	occ, _ := Expand(objs(cal), winStart, winEnd, time.UTC)
	if len(occ) != 3 {
		t.Fatalf("got %+v", occ)
	}
	jan5 := time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC).Unix()
	jan6 := time.Date(2026, 1, 6, 10, 0, 0, 0, time.UTC).Unix()
	want := []string{fmt.Sprint(jan5), fmt.Sprint(jan6), ""}
	for i, o := range occ {
		if o.InstanceKey != want[i] || o.ObjectPath != "/cal/0.ics" || o.ETag != `"e"` {
			t.Errorf("occurrence %d: %+v", i, o)
		}
	}
}
