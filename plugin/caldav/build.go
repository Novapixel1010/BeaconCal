package caldav

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"
)

// EventFields are the event properties BeaconCal can write.
type EventFields struct {
	UID         string
	Title       string
	Description string
	Location    string
	Start, End  time.Time // for all-day events, midnight UTC of the dates (End exclusive)
	AllDay      bool
	// TZ, if set and not UTC, writes timed events with this TZID (and a
	// matching VTIMEZONE). nil writes UTC times.
	TZ *time.Location
}

// ErrRecurring is returned when an object holds a recurring event, which the
// write API does not modify.
var ErrRecurring = errors.New("recurring events cannot be modified through the API")

// SingleEvent returns the only VEVENT of an object, or ErrRecurring if the
// object describes a recurring series (RRULE, RDATE, overrides).
func SingleEvent(cal *ical.Calendar) (*ical.Component, error) {
	events := cal.Events()
	if len(events) != 1 {
		if len(events) == 0 {
			return nil, errors.New("calendar object contains no event")
		}
		return nil, ErrRecurring
	}
	ev := events[0].Component
	for _, p := range []string{ical.PropRecurrenceRule, ical.PropRecurrenceDates, ical.PropRecurrenceID} {
		if ev.Props.Get(p) != nil {
			return nil, ErrRecurring
		}
	}
	return ev, nil
}

// NewEventObject builds a calendar object holding one new event.
func NewEventObject(f EventFields, now time.Time) *ical.Calendar {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//BeaconCal//BeaconCal API//EN")
	ev := ical.NewEvent()
	ev.Props.SetText(ical.PropUID, f.UID)
	ev.Props.SetDateTime(ical.PropDateTimeStamp, now.UTC())
	ev.Props.SetDateTime(ical.PropCreated, now.UTC())
	cal.Children = append(cal.Children, ev.Component)
	applyFields(cal, ev.Component, f, now)
	return cal
}

// UpdateEventObject applies f to the single event of cal, preserving every
// property BeaconCal does not manage (attendees, alarms, categories, ...).
func UpdateEventObject(cal *ical.Calendar, f EventFields, now time.Time) error {
	ev, err := SingleEvent(cal)
	if err != nil {
		return err
	}
	seq := 0
	if p := ev.Props.Get(ical.PropSequence); p != nil {
		seq, _ = p.Int()
	}
	ev.Props.Del(ical.PropSequence)
	sp := ical.NewProp(ical.PropSequence)
	sp.Value = strconv.Itoa(seq + 1)
	ev.Props.Set(sp)
	ev.Props.SetDateTime(ical.PropDateTimeStamp, now.UTC())
	applyFields(cal, ev, f, now)
	return nil
}

func setText(c *ical.Component, name, value string) {
	c.Props.Del(name)
	if value != "" {
		c.Props.SetText(name, value)
	}
}

func applyFields(cal *ical.Calendar, ev *ical.Component, f EventFields, now time.Time) {
	setText(ev, ical.PropSummary, f.Title)
	setText(ev, ical.PropDescription, f.Description)
	setText(ev, ical.PropLocation, f.Location)
	ev.Props.SetDateTime(ical.PropLastModified, now.UTC())
	for _, p := range []string{ical.PropDateTimeStart, ical.PropDateTimeEnd, ical.PropDuration} {
		ev.Props.Del(p)
	}
	start, end := ical.NewProp(ical.PropDateTimeStart), ical.NewProp(ical.PropDateTimeEnd)
	switch {
	case f.AllDay:
		start.SetDate(f.Start.UTC())
		end.SetDate(f.End.UTC())
	case f.TZ == nil || f.TZ == time.UTC || f.TZ.String() == "UTC":
		start.SetDateTime(f.Start.UTC())
		end.SetDateTime(f.End.UTC())
	default:
		start.SetDateTime(f.Start.In(f.TZ))
		end.SetDateTime(f.End.In(f.TZ))
		ensureTimezone(cal, f.TZ, f.Start, f.End)
	}
	ev.Props.Set(start)
	ev.Props.Set(end)
}

// ensureTimezone adds (or replaces) the VTIMEZONE for loc, as RFC 5545
// requires one for every TZID used.
func ensureTimezone(cal *ical.Calendar, loc *time.Location, start, end time.Time) {
	kept := cal.Children[:0]
	for _, c := range cal.Children {
		if c.Name == ical.CompTimezone && propText(c, ical.PropTimezoneID) == loc.String() {
			continue
		}
		kept = append(kept, c)
	}
	cal.Children = append([]*ical.Component{VTimezone(loc, start, end)}, kept...)
}

func formatOffset(sec int) string {
	sign := "+"
	if sec < 0 {
		sign, sec = "-", -sec
	}
	return fmt.Sprintf("%s%02d%02d", sign, sec/3600, sec/60%60)
}

// VTimezone builds a VTIMEZONE for loc describing its UTC offsets from a year
// before start to a year after end, using explicit observances (one per
// transition) computed from Go's time zone database.
func VTimezone(loc *time.Location, start, end time.Time) *ical.Component {
	tz := ical.NewComponent(ical.CompTimezone)
	tz.Props.SetText(ical.PropTimezoneID, loc.String())
	from := start.AddDate(-1, 0, 0).UTC()
	to := end.AddDate(1, 0, 0).UTC()

	observance := func(at time.Time, prevOffset int) {
		local := at.In(loc)
		name, offset := local.Zone()
		kind := ical.CompTimezoneStandard
		if local.IsDST() {
			kind = ical.CompTimezoneDaylight
		}
		c := ical.NewComponent(kind)
		dt := ical.NewProp(ical.PropDateTimeStart)
		// DTSTART of an observance is the local time in the previous offset.
		dt.Value = at.In(time.FixedZone("", prevOffset)).Format(dateTimeLayout)
		c.Props.Set(dt)
		of := ical.NewProp(ical.PropTimezoneOffsetFrom)
		of.Value = formatOffset(prevOffset)
		c.Props.Set(of)
		ot := ical.NewProp(ical.PropTimezoneOffsetTo)
		ot.Value = formatOffset(offset)
		c.Props.Set(ot)
		if name != "" && !strings.HasPrefix(name, "+") && !strings.HasPrefix(name, "-") {
			c.Props.SetText(ical.PropTimezoneName, name)
		}
		tz.Children = append(tz.Children, c)
	}

	_, offset := from.In(loc).Zone()
	observance(from, offset)
	for day := from; day.Before(to); day = day.Add(24 * time.Hour) {
		next := day.Add(24 * time.Hour)
		_, o1 := day.In(loc).Zone()
		_, o2 := next.In(loc).Zone()
		if o1 == o2 {
			continue
		}
		lo, hi := day, next // find the transition to the second
		for hi.Sub(lo) > time.Second {
			mid := lo.Add(hi.Sub(lo) / 2)
			if _, om := mid.In(loc).Zone(); om == o1 {
				lo = mid
			} else {
				hi = mid
			}
		}
		observance(hi, o1)
	}
	return tz
}
