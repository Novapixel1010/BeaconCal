// Package syncer pulls calendars and events from the configured CalDAV
// server into the local store, periodically and on demand.
package syncer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/novapixel1010/beaconcal/internal/profile"
	"github.com/novapixel1010/beaconcal/internal/secret"
	"github.com/novapixel1010/beaconcal/plugin/caldav"
	"github.com/novapixel1010/beaconcal/store"
)

// Interval bounds for periodic syncing.
const (
	MinIntervalSeconds     = 60
	DefaultIntervalSeconds = 900
	MaxIntervalSeconds     = 7 * 24 * 3600
)

// CalendarError reports a failure for one calendar during a sync pass.
type CalendarError struct {
	CalendarID int64  `json:"calendar_id"`
	Name       string `json:"name"`
	Message    string `json:"message"`
}

// Result summarises one sync pass.
type Result struct {
	Status         string          `json:"status"` // ok, warning, error
	Message        string          `json:"message"`
	CalendarsFound int             `json:"calendars_found"`
	EventsSynced   int             `json:"events_synced"`
	CalendarErrors []CalendarError `json:"calendar_errors"`
	FinishedAt     time.Time       `json:"finished_at"`
}

// ErrNotConfigured is returned when no CalDAV server has been configured.
var ErrNotConfigured = errors.New("CalDAV is not configured yet")

// Syncer runs sync passes. Only one pass runs at a time.
type Syncer struct {
	store   *store.Store
	keyring *secret.Keyring
	prof    *profile.Profile
	log     *slog.Logger
	now     func() time.Time

	mu      sync.Mutex // serialises full sync passes
	trigger chan struct{}

	// calLocks serialise everything that reads or writes one calendar's
	// events (sync of that calendar and API writes to it), so a sync never
	// overwrites the result of a concurrent write with a stale snapshot.
	calLocksMu sync.Mutex
	calLocks   map[int64]*sync.Mutex
}

// lockCalendars locks the given calendars in ascending ID order (to avoid
// deadlocks) and returns a function that unlocks them.
func (s *Syncer) lockCalendars(ids ...int64) func() {
	slices.Sort(ids)
	ids = slices.Compact(ids)
	s.calLocksMu.Lock()
	locks := make([]*sync.Mutex, len(ids))
	for i, id := range ids {
		if s.calLocks[id] == nil {
			s.calLocks[id] = &sync.Mutex{}
		}
		locks[i] = s.calLocks[id]
	}
	s.calLocksMu.Unlock()
	for _, l := range locks {
		l.Lock()
	}
	return func() {
		for i := len(locks) - 1; i >= 0; i-- {
			locks[i].Unlock()
		}
	}
}

// Window returns the time range of events BeaconCal syncs and stores.
func (s *Syncer) Window() (start, end time.Time) {
	now := s.now()
	return now.AddDate(0, 0, -s.prof.SyncPastDays), now.AddDate(0, 0, s.prof.SyncFutureDays)
}

// New creates a Syncer.
func New(st *store.Store, kr *secret.Keyring, prof *profile.Profile, log *slog.Logger) *Syncer {
	return &Syncer{store: st, keyring: kr, prof: prof, log: log, now: time.Now, trigger: make(chan struct{}, 1), calLocks: map[int64]*sync.Mutex{}}
}

// Trigger requests a background sync as soon as possible without blocking.
func (s *Syncer) Trigger() {
	select {
	case s.trigger <- struct{}{}:
	default:
	}
}

// Run syncs periodically until ctx is cancelled. Failures are logged and
// recorded but never stop the loop.
func (s *Syncer) Run(ctx context.Context) {
	wait := 5 * time.Second // first pass shortly after startup
	for {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-s.trigger:
			timer.Stop()
		}
		wait = s.runOnce(ctx)
	}
}

func (s *Syncer) runOnce(ctx context.Context) (next time.Duration) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("caldav sync panicked", "panic", r)
			next = time.Minute
		}
	}()
	passCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	res, err := s.SyncNow(passCtx)
	switch {
	case errors.Is(err, ErrNotConfigured):
		return time.Minute
	case err != nil:
		s.log.Error("caldav sync failed", "error", err)
	default:
		s.log.Info("caldav sync finished", "status", res.Status, "calendars", res.CalendarsFound, "events", res.EventsSynced, "message", res.Message)
	}
	cfg, err := s.store.GetCalDAVConfig(ctx)
	if err != nil {
		return time.Minute
	}
	return time.Duration(ClampInterval(cfg.SyncIntervalSeconds)) * time.Second
}

// ClampInterval keeps a sync interval within the supported bounds.
func ClampInterval(sec int) int {
	if sec <= 0 {
		return DefaultIntervalSeconds
	}
	return min(max(sec, MinIntervalSeconds), MaxIntervalSeconds)
}

// SyncNow performs a full sync pass and records its outcome. It returns
// ErrNotConfigured when there is nothing to sync, and an error only for
// local (database) failures; CalDAV problems are reported in the Result.
func (s *Syncer) SyncNow(ctx context.Context) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, err := s.store.GetCalDAVConfig(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrNotConfigured
	}
	if err != nil {
		return nil, err
	}
	res := s.sync(ctx, cfg)
	res.FinishedAt = s.now().UTC().Truncate(time.Second)
	// Record even if ctx was cancelled mid-pass.
	recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.store.RecordSyncResult(recCtx, cfg.ID, res.FinishedAt, res.Status, statusMessage(res)); err != nil {
		return nil, err
	}
	return res, nil
}

func statusMessage(r *Result) string {
	if r.Status == store.SyncStatusOK {
		return ""
	}
	return r.Message
}

func (s *Syncer) sync(ctx context.Context, cfg *store.CalDAVConfig) *Result {
	fail := func(msg string) *Result {
		return &Result{Status: store.SyncStatusError, Message: msg, CalendarErrors: []CalendarError{}}
	}
	password, err := s.keyring.Decrypt(cfg.EncryptedPassword)
	if err != nil {
		return fail("The saved CalDAV password could not be decrypted. Re-enter the password in CalDAV Settings (this happens when BEACONCAL_ENCRYPTION_KEY changes).")
	}
	client, err := caldav.New(cfg.ServerURL, cfg.Username, password, s.prof.CalDAVTimeout)
	if err != nil {
		return fail(err.Error())
	}
	remote, err := client.DiscoverCalendars(ctx)
	if err != nil {
		return fail(err.Error())
	}
	if len(remote) == 0 {
		// Do not mark existing calendars missing on an empty listing: it is
		// more often a misconfigured URL than a deliberate deletion.
		return &Result{Status: store.SyncStatusWarning, CalendarErrors: []CalendarError{},
			Message: "Connected to the CalDAV server, but no event calendars were found for this account. Check that the URL points at your account (principal or calendar home) and that the account has at least one calendar."}
	}

	rcs := make([]store.RemoteCalendar, len(remote))
	for i, r := range remote {
		rcs[i] = store.RemoteCalendar{ExternalID: r.Path, Name: r.Name, Color: r.Color}
	}
	cals, err := s.store.ReconcileCalendars(ctx, cfg.ID, rcs)
	if err != nil {
		return fail("Saving calendars failed: " + err.Error())
	}

	res := &Result{CalendarsFound: len(remote), CalendarErrors: []CalendarError{}}
	winStart, winEnd := s.Window()
	attempted := 0
	for _, cal := range cals {
		if !cal.Available() {
			continue
		}
		attempted++
		n, err := s.syncCalendar(ctx, client, cal, winStart, winEnd)
		if err != nil {
			msg := err.Error()
			res.CalendarErrors = append(res.CalendarErrors, CalendarError{CalendarID: cal.ID, Name: cal.Name, Message: msg})
			_ = s.store.SetCalendarSyncError(context.WithoutCancel(ctx), cal.ID, msg)
			continue
		}
		res.EventsSynced += n
	}

	switch {
	case len(res.CalendarErrors) == 0:
		res.Status = store.SyncStatusOK
		res.Message = fmt.Sprintf("Synced %d events from %d calendars.", res.EventsSynced, attempted)
	case len(res.CalendarErrors) == attempted:
		res.Status = store.SyncStatusError
		res.Message = "Every calendar failed to sync: " + res.CalendarErrors[0].Message
	default:
		names := make([]string, len(res.CalendarErrors))
		for i, e := range res.CalendarErrors {
			names[i] = e.Name
		}
		res.Status = store.SyncStatusWarning
		res.Message = fmt.Sprintf("Synced %d events; %d calendar(s) failed: %s.", res.EventsSynced, len(names), strings.Join(names, ", "))
	}
	return res
}

func (s *Syncer) syncCalendar(ctx context.Context, client *caldav.Client, cal *store.Calendar, start, end time.Time) (int, error) {
	defer s.lockCalendars(cal.ID)()
	objs, err := client.FetchEvents(ctx, cal.ExternalID, start, end)
	if err != nil {
		return 0, err
	}
	events := s.expand(ctx, cal, objs, start, end)
	if err := s.store.ReplaceCalendarEvents(ctx, cal.ID, events); err != nil {
		return 0, fmt.Errorf("saving events failed: %w", err)
	}
	return len(events), nil
}

// Location returns the calendar time zone: the one chosen in the admin
// panel, or BEACONCAL_TIMEZONE when none was chosen. It is used for floating
// (zone-less) iCalendar times, for API writes that name no time zone, and
// by the web calendar.
func (s *Syncer) Location(ctx context.Context) *time.Location {
	tz, err := s.store.GetTimezoneSetting(ctx)
	if err != nil {
		s.log.Warn("could not read the time zone setting", "error", err)
	}
	if tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
		s.log.Warn("ignoring invalid saved time zone", "timezone", tz)
	}
	return s.prof.DefaultTimezone
}

// DefaultLocation is the BEACONCAL_TIMEZONE zone, used when no time zone
// has been chosen in the admin panel.
func (s *Syncer) DefaultLocation() *time.Location { return s.prof.DefaultTimezone }

func (s *Syncer) expand(ctx context.Context, cal *store.Calendar, objs []caldav.Object, start, end time.Time) []store.Event {
	occ, warnings := caldav.Expand(objs, start, end, s.Location(ctx))
	for _, w := range warnings {
		s.log.Warn("skipped malformed calendar data", "calendar", cal.Name, "detail", w)
	}
	events := make([]store.Event, len(occ))
	for i, o := range occ {
		events[i] = store.Event{
			ExternalUID: o.UID, Title: o.Title, Description: o.Description, Location: o.Location,
			StartAt: o.Start, EndAt: o.End, AllDay: o.AllDay, Timezone: o.Timezone, IsRecurringInstance: o.Recurring,
			ObjectPath: o.ObjectPath, ETag: o.ETag, InstanceKey: o.InstanceKey,
		}
	}
	return events
}
