package caldav

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
)

// Occurrence is one concrete event instance within a time window.
type Occurrence struct {
	UID         string
	Title       string
	Description string
	Location    string
	Start       time.Time
	End         time.Time
	AllDay      bool
	// Timezone is the IANA zone the event was defined in ("" for all-day
	// events, "UTC" for UTC times, or the default zone for floating times).
	Timezone  string
	Recurring bool
	// ObjectPath and ETag identify the CalDAV object the event came from.
	ObjectPath string
	ETag       string
	// InstanceKey identifies an occurrence of a recurring event by its
	// original start time (Unix seconds); "" for single events.
	InstanceKey string
}

// Object is one CalDAV calendar object resource.
type Object struct {
	Path string
	ETag string
	Data *ical.Calendar
}

// maxOccurrencesPerEvent caps recurrence expansion to protect against
// pathological rules (e.g. FREQ=SECONDLY).
const maxOccurrencesPerEvent = 5000

// Expand turns the VEVENTs of one or more iCalendar objects into occurrences
// overlapping [windowStart, windowEnd). Recurring events are expanded
// client-side (RRULE, RDATE, EXDATE), RECURRENCE-ID overrides replace their
// instances, and cancelled events or instances are dropped. Floating times
// are interpreted in defaultLoc. Malformed events are skipped and reported in
// the returned warnings rather than failing the whole calendar.
func Expand(objects []Object, windowStart, windowEnd time.Time, defaultLoc *time.Location) ([]Occurrence, []string) {
	if defaultLoc == nil {
		defaultLoc = time.UTC
	}
	type group struct {
		master     *ical.Component
		overrides  []*ical.Component
		path, etag string
	}
	groups := map[string]*group{}
	var order []string
	var warnings []string
	for oi, obj := range objects {
		if obj.Data == nil {
			continue
		}
		for ei, ev := range obj.Data.Events() {
			uid := propText(ev.Component, ical.PropUID)
			if uid == "" {
				uid = fmt.Sprintf("beaconcal-generated-%d-%d", oi, ei)
			}
			g, ok := groups[uid]
			if !ok {
				g = &group{path: obj.Path, etag: obj.ETag}
				groups[uid] = g
				order = append(order, uid)
			}
			if ev.Props.Get(ical.PropRecurrenceID) != nil {
				g.overrides = append(g.overrides, ev.Component)
			} else if g.master == nil {
				g.master = ev.Component
			}
		}
	}

	var out []Occurrence
	overlaps := func(o Occurrence) bool {
		if o.End.Equal(o.Start) {
			return !o.Start.Before(windowStart) && o.Start.Before(windowEnd)
		}
		return o.Start.Before(windowEnd) && o.End.After(windowStart)
	}
	for _, uid := range order {
		g := groups[uid]
		overridden := map[int64]bool{}
		for _, ov := range g.overrides {
			rid, _, _, err := parseDateTime(ov.Props.Get(ical.PropRecurrenceID), defaultLoc)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("event %s: invalid RECURRENCE-ID: %v", uid, err))
				continue
			}
			overridden[rid.Unix()] = true
			if isCancelled(ov) {
				continue
			}
			o, err := baseOccurrence(uid, ov, defaultLoc)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("event %s: %v", uid, err))
				continue
			}
			o.Recurring = true
			o.InstanceKey = strconv.FormatInt(rid.Unix(), 10)
			o.ObjectPath, o.ETag = g.path, g.etag
			if overlaps(o) {
				out = append(out, o)
			}
		}
		if g.master == nil || isCancelled(g.master) {
			continue
		}
		base, err := baseOccurrence(uid, g.master, defaultLoc)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("event %s: %v", uid, err))
			continue
		}
		set, err := recurrenceSet(g.master, base, defaultLoc)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("event %s: %v", uid, err))
			continue
		}
		base.ObjectPath, base.ETag = g.path, g.etag
		if set == nil {
			if overlaps(base) {
				out = append(out, base)
			}
			continue
		}
		dur := base.End.Sub(base.Start)
		// Include instances that started before the window but are still running.
		starts := set.Between(windowStart.Add(-dur), windowEnd, true)
		if len(starts) > maxOccurrencesPerEvent {
			warnings = append(warnings, fmt.Sprintf("event %s: recurrence truncated to %d instances", uid, maxOccurrencesPerEvent))
			starts = starts[:maxOccurrencesPerEvent]
		}
		for _, st := range starts {
			if overridden[st.Unix()] {
				continue
			}
			o := base
			o.Start, o.End, o.Recurring = st, st.Add(dur), true
			o.InstanceKey = strconv.FormatInt(st.Unix(), 10)
			if o.AllDay {
				// Keep all-day boundaries on (UTC) midnight across DST.
				o.End = addDays(st, int(dur.Round(24*time.Hour)/(24*time.Hour)))
			}
			if overlaps(o) {
				out = append(out, o)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, warnings
}

func addDays(t time.Time, n int) time.Time { return t.AddDate(0, 0, n) }

func isCancelled(c *ical.Component) bool {
	return strings.EqualFold(propText(c, ical.PropStatus), "CANCELLED")
}

func propText(c *ical.Component, name string) string {
	p := c.Props.Get(name)
	if p == nil {
		return ""
	}
	if s, err := p.Text(); err == nil {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(p.Value)
}

func baseOccurrence(uid string, c *ical.Component, defaultLoc *time.Location) (Occurrence, error) {
	startProp := c.Props.Get(ical.PropDateTimeStart)
	if startProp == nil {
		return Occurrence{}, fmt.Errorf("missing DTSTART")
	}
	start, allDay, tz, err := parseDateTime(startProp, defaultLoc)
	if err != nil {
		return Occurrence{}, fmt.Errorf("invalid DTSTART: %w", err)
	}
	var end time.Time
	if p := c.Props.Get(ical.PropDateTimeEnd); p != nil {
		if end, _, _, err = parseDateTime(p, defaultLoc); err != nil {
			return Occurrence{}, fmt.Errorf("invalid DTEND: %w", err)
		}
	} else if p := c.Props.Get(ical.PropDuration); p != nil {
		d, err := p.Duration()
		if err != nil {
			return Occurrence{}, fmt.Errorf("invalid DURATION: %w", err)
		}
		end = start.Add(d)
	} else if allDay {
		end = addDays(start, 1)
	} else {
		end = start
	}
	if end.Before(start) {
		end = start
	}
	title := propText(c, ical.PropSummary)
	if title == "" {
		title = "(No title)"
	}
	return Occurrence{
		UID:         uid,
		Title:       title,
		Description: propText(c, ical.PropDescription),
		Location:    propText(c, ical.PropLocation),
		Start:       start,
		End:         end,
		AllDay:      allDay,
		Timezone:    tz,
	}, nil
}

const (
	dateLayout     = "20060102"
	dateTimeLayout = "20060102T150405"
)

// parseDateTime parses a DATE or DATE-TIME property value. All-day dates are
// returned as midnight UTC (they are floating calendar dates). Unknown TZIDs
// (e.g. Outlook's custom VTIMEZONE names) fall back to defaultLoc.
func parseDateTime(p *ical.Prop, defaultLoc *time.Location) (t time.Time, allDay bool, tz string, err error) {
	if p == nil {
		return time.Time{}, false, "", fmt.Errorf("missing value")
	}
	v := strings.TrimSpace(p.Value)
	if i := strings.IndexByte(v, ','); i >= 0 { // first of a list
		v = v[:i]
	}
	if p.ValueType() == ical.ValueDate || len(v) == len(dateLayout) {
		t, err = time.ParseInLocation(dateLayout, v, time.UTC)
		return t, true, "", err
	}
	if strings.HasSuffix(v, "Z") {
		t, err = time.ParseInLocation(dateTimeLayout, strings.TrimSuffix(v, "Z"), time.UTC)
		return t, false, "UTC", err
	}
	loc := defaultLoc
	if tzid := strings.Trim(p.Params.Get(ical.PropTimezoneID), `"`); tzid != "" {
		if l, lerr := time.LoadLocation(tzid); lerr == nil {
			loc = l
		}
	}
	t, err = time.ParseInLocation(dateTimeLayout, v, loc)
	return t, false, loc.String(), err
}

// parseDateList parses every value of an EXDATE/RDATE property (which may
// hold a comma-separated list), skipping PERIOD values.
func parseDateList(p ical.Prop, defaultLoc *time.Location) []time.Time {
	var out []time.Time
	if p.ValueType() == ical.ValuePeriod {
		return nil
	}
	for _, v := range strings.Split(p.Value, ",") {
		cp := p
		cp.Value = strings.TrimSpace(v)
		if t, _, _, err := parseDateTime(&cp, defaultLoc); err == nil {
			out = append(out, t)
		}
	}
	return out
}

func recurrenceSet(c *ical.Component, base Occurrence, defaultLoc *time.Location) (*rrule.Set, error) {
	rdates := c.Props.Values(ical.PropRecurrenceDates)
	rruleProp := c.Props.Get(ical.PropRecurrenceRule)
	if rruleProp == nil && len(rdates) == 0 {
		return nil, nil
	}
	set := &rrule.Set{}
	set.DTStart(base.Start)
	if rruleProp != nil {
		opt, err := rrule.StrToROptionInLocation(rruleProp.Value, base.Start.Location())
		if err != nil {
			return nil, fmt.Errorf("invalid RRULE: %w", err)
		}
		opt.Dtstart = base.Start
		if !opt.Until.IsZero() && base.AllDay {
			// An all-day UNTIL date is inclusive of that day.
			opt.Until = opt.Until.Add(24*time.Hour - time.Second)
		}
		r, err := rrule.NewRRule(*opt)
		if err != nil {
			return nil, fmt.Errorf("invalid RRULE: %w", err)
		}
		// RFC 5545: DTSTART is always the first instance and counts toward
		// COUNT, even when it does not match the rule.
		if first := r.After(base.Start, true); !first.Equal(base.Start) && opt.Count > 0 {
			if opt.Count == 1 {
				r = nil
			} else {
				opt.Count--
				if r, err = rrule.NewRRule(*opt); err != nil {
					return nil, fmt.Errorf("invalid RRULE: %w", err)
				}
			}
		}
		if r != nil {
			set.RRule(r)
		}
	}
	set.RDate(base.Start)
	for _, p := range rdates {
		for _, t := range parseDateList(p, defaultLoc) {
			set.RDate(t)
		}
	}
	for _, p := range c.Props.Values(ical.PropExceptionDates) {
		for _, t := range parseDateList(p, defaultLoc) {
			set.ExDate(t)
		}
	}
	return set, nil
}
