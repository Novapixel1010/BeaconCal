package caldav

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

func roundTrip(t *testing.T, cal *ical.Calendar) (*ical.Calendar, string) {
	t.Helper()
	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(cal); err != nil {
		t.Fatalf("encode: %v", err)
	}
	out, err := ical.NewDecoder(strings.NewReader(buf.String())).Decode()
	if err != nil {
		t.Fatalf("decode: %v\n%s", err, buf.String())
	}
	return out, buf.String()
}

func TestNewEventObjectTimedWithZone(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	start := time.Date(2026, 3, 8, 9, 0, 0, 0, ny) // DST starts this day
	cal := NewEventObject(EventFields{UID: "u1", Title: "Club night", Location: "Hall", Start: start, End: start.Add(2 * time.Hour), TZ: ny}, start)
	got, text := roundTrip(t, cal)
	if !strings.Contains(text, "DTSTART;TZID=America/New_York:20260308T090000") || !strings.Contains(text, "BEGIN:VTIMEZONE") ||
		!strings.Contains(text, "BEGIN:DAYLIGHT") || !strings.Contains(text, "TZOFFSETTO:-0400") {
		t.Fatalf("unexpected ICS:\n%s", text)
	}
	occ, warns := Expand([]Object{{Data: got}}, start.Add(-time.Hour), start.Add(time.Hour*24), time.UTC)
	if len(warns) != 0 || len(occ) != 1 || !occ[0].Start.Equal(start) || occ[0].Title != "Club night" || occ[0].Timezone != "America/New_York" {
		t.Fatalf("occ=%+v warns=%v", occ, warns)
	}
}

func TestNewEventObjectAllDayAndUTC(t *testing.T) {
	d := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	_, text := roundTrip(t, NewEventObject(EventFields{UID: "a", Title: "Holiday", Start: d, End: d.AddDate(0, 0, 2), AllDay: true}, d))
	if !strings.Contains(text, "DTSTART;VALUE=DATE:20260501") || !strings.Contains(text, "DTEND;VALUE=DATE:20260503") {
		t.Fatalf("all-day ICS:\n%s", text)
	}
	_, text = roundTrip(t, NewEventObject(EventFields{UID: "b", Title: "UTC", Start: d.Add(time.Hour), End: d.Add(2 * time.Hour)}, d))
	if !strings.Contains(text, "DTSTART:20260501T010000Z") || strings.Contains(text, "VTIMEZONE") {
		t.Fatalf("UTC ICS:\n%s", text)
	}
}

func TestUpdateEventObjectPreservesOtherProps(t *testing.T) {
	cal := parseICS(t, wrap(`BEGIN:VEVENT
UID:x
DTSTAMP:20260101T000000Z
DTSTART:20260110T100000Z
DURATION:PT1H
SUMMARY:Old
LOCATION:Old place
SEQUENCE:2
CATEGORIES:club
BEGIN:VALARM
ACTION:DISPLAY
DESCRIPTION:Reminder
TRIGGER:-PT15M
END:VALARM
END:VEVENT
`))
	start := time.Date(2026, 1, 11, 18, 0, 0, 0, time.UTC)
	if err := UpdateEventObject(cal, EventFields{Title: "New", Start: start, End: start.Add(time.Hour)}, start); err != nil {
		t.Fatal(err)
	}
	_, text := roundTrip(t, cal)
	for _, want := range []string{"SUMMARY:New", "SEQUENCE:3", "CATEGORIES:club", "BEGIN:VALARM", "DTSTART:20260111T180000Z", "DTEND:20260111T190000Z"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	for _, gone := range []string{"LOCATION", "DURATION", "SUMMARY:Old"} {
		if strings.Contains(text, gone) {
			t.Errorf("unexpected %q in\n%s", gone, text)
		}
	}
}

func TestSingleEventRejectsRecurring(t *testing.T) {
	cal := parseICS(t, wrap(`BEGIN:VEVENT
UID:r
DTSTAMP:20260101T000000Z
DTSTART:20260110T100000Z
RRULE:FREQ=DAILY
END:VEVENT
`))
	if _, err := SingleEvent(cal); err != ErrRecurring {
		t.Fatalf("err = %v", err)
	}
}
