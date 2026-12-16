package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/novapixel1010/beaconcal/server/syncer"
	"github.com/novapixel1010/beaconcal/store"
)

// Write access model: an API key's access_mode ("read" or "write") applies to
// every calendar granted to the key. A write request must pass both checks:
// the key is a write key (else 403 read_only_key), and every calendar the
// request touches is granted to the key and available (else 403 forbidden).

const (
	maxTitleLen       = 500
	maxLocationLen    = 1000
	maxDescriptionLen = 20000
)

// eventInput is the body of POST/PUT/PATCH /api/v1/events. For PATCH, absent
// fields keep their current value.
type eventInput struct {
	CalendarID  *int64  `json:"calendar_id"`
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Location    *string `json:"location"`
	AllDay      *bool   `json:"all_day"`
	// Start and End are RFC 3339 timestamps, or YYYY-MM-DD dates (end
	// exclusive) for all-day events.
	Start *string `json:"start"`
	End   *string `json:"end"`
	// Timezone is the IANA zone timed events are stored in. Omitted or empty
	// means the calendar time zone set in the admin panel; "UTC" means UTC.
	Timezone *string `json:"timezone"`
}

type inputError struct{ msg string }

func (e inputError) Error() string { return e.msg }

func badInput(format string, a ...any) error { return inputError{fmt.Sprintf(format, a...)} }

// resolve validates in, merged over cur when cur is non-nil (PATCH), and
// returns the full change. defLoc is the calendar time zone.
func resolve(in *eventInput, cur *store.Event, defLoc *time.Location) (syncer.EventChange, error) {
	var c syncer.EventChange
	str := func(p *string, def string) string {
		if p != nil {
			return strings.TrimSpace(*p)
		}
		return def
	}
	var curTitle, curDesc, curLoc, curTZ string
	var curAllDay bool
	if cur != nil {
		curTitle, curDesc, curLoc, curAllDay, curTZ = cur.Title, cur.Description, cur.Location, cur.AllDay, cur.Timezone
	}
	c.Title = str(in.Title, curTitle)
	c.Description = str(in.Description, curDesc)
	c.Location = str(in.Location, curLoc)
	if c.Title == "" {
		return c, badInput("title is required")
	}
	if utf8.RuneCountInString(c.Title) > maxTitleLen {
		return c, badInput("title must be at most %d characters", maxTitleLen)
	}
	if utf8.RuneCountInString(c.Location) > maxLocationLen {
		return c, badInput("location must be at most %d characters", maxLocationLen)
	}
	if utf8.RuneCountInString(c.Description) > maxDescriptionLen {
		return c, badInput("description must be at most %d characters", maxDescriptionLen)
	}

	c.AllDay = curAllDay
	if in.AllDay != nil {
		c.AllDay = *in.AllDay
	}
	switchedKind := cur != nil && c.AllDay != curAllDay
	if cur == nil || switchedKind {
		if in.Start == nil {
			if switchedKind {
				return c, badInput("start is required when changing all_day")
			}
			return c, badInput("start is required")
		}
		if in.End == nil && !c.AllDay {
			if switchedKind {
				return c, badInput("end is required when changing all_day")
			}
			return c, badInput("end is required")
		}
	}

	if c.AllDay {
		if in.Timezone != nil && strings.TrimSpace(*in.Timezone) != "" {
			return c, badInput("timezone must be omitted for all-day events")
		}
		parseDate := func(name string, p *string, def time.Time) (time.Time, error) {
			if p == nil {
				return def, nil
			}
			t, err := time.ParseInLocation(time.DateOnly, strings.TrimSpace(*p), time.UTC)
			if err != nil {
				return t, badInput("%s must be a YYYY-MM-DD date for all-day events", name)
			}
			return t, nil
		}
		var curStart, curEnd time.Time
		if cur != nil {
			curStart, curEnd = cur.StartAt.UTC(), cur.EndAt.UTC()
		}
		var err error
		if c.Start, err = parseDate("start", in.Start, curStart); err != nil {
			return c, err
		}
		if in.End == nil && (cur == nil || switchedKind) {
			c.End = c.Start.AddDate(0, 0, 1)
		} else if in.End == nil && in.Start != nil {
			c.End = c.Start.Add(curEnd.Sub(curStart)) // keep the duration
		} else if c.End, err = parseDate("end", in.End, curEnd); err != nil {
			return c, err
		}
		if !c.End.After(c.Start) {
			return c, badInput("end must be after start (the end date of an all-day event is exclusive)")
		}
		return c, nil
	}

	// "" means the calendar time zone: for new events, for events switched
	// from all-day to timed, and when the request sends an empty timezone.
	tzName := ""
	if cur != nil && !switchedKind {
		tzName = curTZ
	}
	if in.Timezone != nil {
		tzName = strings.TrimSpace(*in.Timezone)
	}
	switch tzName {
	case "", "Local":
		c.TZ = defLoc
	case "UTC":
	default:
		loc, err := time.LoadLocation(tzName)
		if err != nil || strings.HasPrefix(tzName, "/") {
			return c, badInput("timezone %q is not a valid IANA time zone", tzName)
		}
		c.TZ = loc
	}
	if c.TZ != nil && c.TZ.String() == "UTC" {
		c.TZ = nil
	}
	parseTS := func(name string, p *string, def time.Time) (time.Time, error) {
		if p == nil {
			return def, nil
		}
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(*p))
		if err != nil {
			return t, badInput("%s must be an RFC 3339 timestamp, e.g. 2026-05-01T18:00:00+02:00", name)
		}
		return t, nil
	}
	var curStart, curEnd time.Time
	if cur != nil {
		curStart, curEnd = cur.StartAt, cur.EndAt
	}
	var err error
	if c.Start, err = parseTS("start", in.Start, curStart); err != nil {
		return c, err
	}
	if in.End == nil && in.Start != nil && cur != nil && !switchedKind {
		c.End = c.Start.Add(curEnd.Sub(curStart)) // keep the duration
	} else if c.End, err = parseTS("end", in.End, curEnd); err != nil {
		return c, err
	}
	if c.End.Before(c.Start) {
		return c, badInput("end must not be before start")
	}
	if c.End.Sub(c.Start) > maxEventSpan {
		return c, badInput("an event may last at most 366 days")
	}
	loc := time.UTC
	if c.TZ != nil {
		loc = c.TZ
	}
	c.Start, c.End = c.Start.In(loc), c.End.In(loc)
	return c, nil
}

// writableCalendar returns calendar id if the key may write to it.
func writableCalendar(cals []*store.Calendar, id int64) *store.Calendar {
	for _, c := range cals {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (s *Service) writeKeyCalendars(w http.ResponseWriter, r *http.Request) ([]*store.Calendar, bool) {
	key := r.Context().Value(apiKeyCtx).(*store.APIKey)
	if !key.CanWrite() {
		writeError(w, http.StatusForbidden, "read_only_key", "this API key is read-only; an administrator can grant it write access")
		return nil, false
	}
	cals, err := s.Store.ListAPIKeyCalendars(r.Context(), key.ID, true)
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	return cals, true
}

func forbiddenCalendar(w http.ResponseWriter) {
	writeError(w, http.StatusForbidden, "forbidden", "this API key is not allowed to write to the requested calendar")
}

func (s *Service) writeFailure(w http.ResponseWriter, r *http.Request, err error) {
	var ie inputError
	var we *syncer.WriteError
	switch {
	case errors.As(err, &ie):
		writeError(w, http.StatusBadRequest, "invalid_argument", ie.msg)
	case errors.As(err, &we):
		if we.Status >= 500 {
			s.Log.Warn("event write failed upstream", "method", r.Method, "path", r.URL.Path, "error", we.Message)
		}
		writeError(w, we.Status, we.Code, we.Message)
	default:
		s.internalError(w, r, err)
	}
}

// targetEvent loads the event named in the path and checks the key may
// write to its calendar.
func (s *Service) targetEvent(w http.ResponseWriter, r *http.Request, cals []*store.Calendar) (*store.Event, *store.Calendar, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_argument", "invalid event id")
		return nil, nil, false
	}
	ev, err := s.Store.GetEvent(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "event not found")
		return nil, nil, false
	}
	if err != nil {
		s.internalError(w, r, err)
		return nil, nil, false
	}
	cal := writableCalendar(cals, ev.CalendarID)
	if cal == nil {
		forbiddenCalendar(w)
		return nil, nil, false
	}
	if ev.IsRecurringInstance || ev.InstanceKey != "" {
		writeError(w, http.StatusConflict, "recurring_event",
			"Recurring events and their occurrences cannot be modified through the API yet. Edit them in your calendar app.")
		return nil, nil, false
	}
	return ev, cal, true
}

func (s *Service) handleV1GetEvent(w http.ResponseWriter, r *http.Request) {
	key := r.Context().Value(apiKeyCtx).(*store.APIKey)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_argument", "invalid event id")
		return
	}
	ev, err := s.Store.GetEvent(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "event not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	cals, err := s.Store.ListAPIKeyCalendars(r.Context(), key.ID, true)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if writableCalendar(cals, ev.CalendarID) == nil {
		writeError(w, http.StatusForbidden, "forbidden", "this API key is not allowed to read the requested calendar")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"event": toEvents([]*store.Event{ev}, s.Syncer.Location(r.Context()))[0]})
}

func (s *Service) handleV1CreateEvent(w http.ResponseWriter, r *http.Request) {
	cals, ok := s.writeKeyCalendars(w, r)
	if !ok {
		return
	}
	var in eventInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.CalendarID == nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", "calendar_id is required")
		return
	}
	cal := writableCalendar(cals, *in.CalendarID)
	if cal == nil {
		forbiddenCalendar(w)
		return
	}
	change, err := resolve(&in, nil, s.Syncer.Location(r.Context()))
	if err != nil {
		s.writeFailure(w, r, err)
		return
	}
	ev, err := s.Syncer.CreateEvent(r.Context(), cal, change)
	if err != nil {
		s.writeFailure(w, r, err)
		return
	}
	w.Header().Set("Location", fmt.Sprintf("/api/v1/events/%d", ev.ID))
	writeJSON(w, http.StatusCreated, map[string]any{"event": toEvents([]*store.Event{ev}, s.Syncer.Location(r.Context()))[0]})
}

func (s *Service) handleV1UpdateEvent(w http.ResponseWriter, r *http.Request) {
	cals, ok := s.writeKeyCalendars(w, r)
	if !ok {
		return
	}
	var in eventInput
	if !decodeJSON(w, r, &in) {
		return
	}
	ev, from, ok := s.targetEvent(w, r, cals)
	if !ok {
		return
	}
	to := from
	if in.CalendarID != nil {
		if to = writableCalendar(cals, *in.CalendarID); to == nil {
			forbiddenCalendar(w)
			return
		}
	}
	var base *store.Event
	if r.Method == http.MethodPatch {
		base = ev
	} else if in.CalendarID == nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", "calendar_id is required (use PATCH to change only some fields)")
		return
	}
	change, err := resolve(&in, base, s.Syncer.Location(r.Context()))
	if err != nil {
		s.writeFailure(w, r, err)
		return
	}
	updated, err := s.Syncer.UpdateEvent(r.Context(), ev.ID, from, to, change)
	if err != nil {
		s.writeFailure(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"event": toEvents([]*store.Event{updated}, s.Syncer.Location(r.Context()))[0]})
}

func (s *Service) handleV1DeleteEvent(w http.ResponseWriter, r *http.Request) {
	cals, ok := s.writeKeyCalendars(w, r)
	if !ok {
		return
	}
	ev, cal, ok := s.targetEvent(w, r, cals)
	if !ok {
		return
	}
	if err := s.Syncer.DeleteEvent(r.Context(), ev.ID, cal); err != nil {
		s.writeFailure(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
