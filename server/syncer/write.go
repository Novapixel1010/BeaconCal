package syncer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/novapixel1010/beaconcal/plugin/caldav"
	"github.com/novapixel1010/beaconcal/store"
)

// Write-back strategy: the CalDAV server is the source of truth. Every write
// goes to the server first, conditional on the object's ETag (If-Match) or on
// its absence (If-None-Match: *). Local rows are updated only after the
// server accepted the change, from the exact object that was written, so the
// local copy never diverges silently. If the server rejects a write, nothing
// changes locally and the caller gets a descriptive error. Writes and syncs of
// the same calendar are serialised with per-calendar locks.

// WriteError is a failed event write with the HTTP status to report.
type WriteError struct {
	Status  int
	Code    string
	Message string
}

func (e *WriteError) Error() string { return e.Message }

func writeErr(status int, code, msg string) *WriteError {
	return &WriteError{Status: status, Code: code, Message: msg}
}

var errRecurring = writeErr(http.StatusConflict, "recurring_event",
	"Recurring events and their occurrences cannot be modified through the API yet. Edit them in your calendar app.")

// EventChange is the full set of fields written for an event.
type EventChange struct {
	Title       string
	Description string
	Location    string
	Start, End  time.Time
	AllDay      bool
	TZ          *time.Location // nil for UTC or all-day
}

func (c EventChange) fields(uid string) caldav.EventFields {
	return caldav.EventFields{UID: uid, Title: c.Title, Description: c.Description, Location: c.Location,
		Start: c.Start, End: c.End, AllDay: c.AllDay, TZ: c.TZ}
}

func (s *Syncer) checkWindow(c EventChange) error {
	ws, we := s.Window()
	if !c.Start.Before(we) || c.End.Before(ws) {
		return writeErr(http.StatusBadRequest, "outside_sync_window", fmt.Sprintf(
			"BeaconCal only stores events between %s and %s; this event is outside that range.",
			ws.UTC().Format(time.DateOnly), we.UTC().Format(time.DateOnly)))
	}
	return nil
}

func (s *Syncer) writeClient(ctx context.Context) (*caldav.Client, error) {
	cfg, err := s.store.GetCalDAVConfig(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil, writeErr(http.StatusServiceUnavailable, "caldav_not_configured", "CalDAV is not configured.")
	}
	if err != nil {
		return nil, err
	}
	password, err := s.keyring.Decrypt(cfg.EncryptedPassword)
	if err != nil {
		return nil, writeErr(http.StatusServiceUnavailable, "caldav_unavailable",
			"The saved CalDAV password cannot be decrypted; an administrator must re-enter it.")
	}
	return caldav.New(cfg.ServerURL, cfg.Username, password, s.prof.CalDAVTimeout)
}

// upstream converts a CalDAV failure into a WriteError.
func upstream(err error) error {
	var we *WriteError
	if errors.As(err, &we) {
		return err
	}
	switch caldav.ErrorKind(err) {
	case caldav.KindConflict:
		return writeErr(http.StatusConflict, "conflict", err.Error())
	case caldav.KindGone:
		return writeErr(http.StatusNotFound, "not_found", err.Error())
	case "timeout":
		return writeErr(http.StatusGatewayTimeout, "caldav_timeout", err.Error())
	case caldav.KindForbidden:
		return writeErr(http.StatusBadGateway, "caldav_rejected", err.Error())
	case "":
		return err
	default:
		return writeErr(http.StatusBadGateway, "caldav_error", err.Error())
	}
}

// store writes the local rows for an object that was just saved on the server.
func (s *Syncer) storeObject(ctx context.Context, cal *store.Calendar, uid string, obj caldav.Object) error {
	ws, we := s.Window()
	return s.store.ReplaceUIDEvents(ctx, cal.ID, uid, s.expand(ctx, cal, []caldav.Object{obj}, ws, we))
}

// verify reads an object back after a write so that a success reported by
// the server (or a proxy) without the event actually being stored is an
// error rather than a silent divergence, and logs the outcome.
func (s *Syncer) verify(ctx context.Context, client *caldav.Client, cal *store.Calendar, action, path, uid string) (*caldav.Object, error) {
	obj, err := client.VerifyObject(ctx, path, uid)
	if err != nil {
		s.log.Warn("event write could not be confirmed on CalDAV server", "calendar", cal.Name, "path", path, "error", err)
		return nil, upstream(err)
	}
	s.log.Info("event "+action+" on CalDAV server", "calendar", cal.Name, "path", path)
	return obj, nil
}

func newUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b) + "-beaconcal", nil
}

// CreateEvent creates a single (non-recurring) event in cal on the CalDAV
// server and returns the stored event.
func (s *Syncer) CreateEvent(ctx context.Context, cal *store.Calendar, c EventChange) (*store.Event, error) {
	if err := s.checkWindow(c); err != nil {
		return nil, err
	}
	client, err := s.writeClient(ctx)
	if err != nil {
		return nil, err
	}
	uid, err := newUID()
	if err != nil {
		return nil, err
	}
	defer s.lockCalendars(cal.ID)()
	obj := caldav.Object{Path: caldav.ObjectPathFor(cal.ExternalID, uid), Data: caldav.NewEventObject(c.fields(uid), s.now())}
	if _, err = client.PutObject(ctx, obj.Path, obj.Data, caldav.Precondition{IfNoneMatch: true}); err != nil {
		return nil, upstream(err)
	}
	saved, err := s.verify(ctx, client, cal, "created", obj.Path, uid)
	if err != nil {
		return nil, err
	}
	if err := s.storeObject(ctx, cal, uid, *saved); err != nil {
		return nil, err
	}
	return s.store.GetEventByUID(ctx, cal.ID, uid)
}

// lockedEvent re-reads ev under the calendar lock and checks it is writable.
func (s *Syncer) lockedEvent(ctx context.Context, id int64) (*store.Event, error) {
	ev, err := s.store.GetEvent(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, writeErr(http.StatusNotFound, "not_found", "event not found")
	}
	if err != nil {
		return nil, err
	}
	if ev.IsRecurringInstance || ev.InstanceKey != "" {
		return nil, errRecurring
	}
	if ev.ObjectPath == "" {
		return nil, writeErr(http.StatusConflict, "not_indexed", "This event has not been fully synced yet; retry after the next sync.")
	}
	return ev, nil
}

// fetchSingle downloads ev's object and checks it still holds a single event.
// If it is gone from the server, the local copy is removed.
func (s *Syncer) fetchSingle(ctx context.Context, client *caldav.Client, ev *store.Event) (*caldav.Object, error) {
	obj, err := client.GetObject(ctx, ev.ObjectPath)
	if caldav.ErrorKind(err) == caldav.KindGone {
		_ = s.store.DeleteUIDEvents(ctx, ev.CalendarID, ev.ExternalUID)
		return nil, writeErr(http.StatusNotFound, "not_found", "The event no longer exists on the CalDAV server.")
	}
	if err != nil {
		return nil, upstream(err)
	}
	if _, err := caldav.SingleEvent(obj.Data); err != nil {
		if errors.Is(err, caldav.ErrRecurring) {
			return nil, errRecurring
		}
		return nil, writeErr(http.StatusBadGateway, "caldav_error", err.Error())
	}
	return obj, nil
}

// UpdateEvent replaces the fields of a single event, optionally moving it
// from calendar from to calendar to.
func (s *Syncer) UpdateEvent(ctx context.Context, eventID int64, from, to *store.Calendar, c EventChange) (*store.Event, error) {
	if err := s.checkWindow(c); err != nil {
		return nil, err
	}
	client, err := s.writeClient(ctx)
	if err != nil {
		return nil, err
	}
	defer s.lockCalendars(from.ID, to.ID)()
	ev, err := s.lockedEvent(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if ev.CalendarID != from.ID {
		return nil, writeErr(http.StatusConflict, "conflict", "The event moved to another calendar in the meantime; fetch it again.")
	}
	obj, err := s.fetchSingle(ctx, client, ev)
	if err != nil {
		return nil, err
	}
	if err := caldav.UpdateEventObject(obj.Data, c.fields(ev.ExternalUID), s.now()); err != nil {
		return nil, upstream(err)
	}

	if from.ID == to.ID {
		if _, err = client.PutObject(ctx, obj.Path, obj.Data, caldav.Precondition{IfMatch: obj.ETag}); err != nil {
			return nil, upstream(err)
		}
		saved, err := s.verify(ctx, client, to, "updated", obj.Path, ev.ExternalUID)
		if err != nil {
			return nil, err
		}
		if err := s.storeObject(ctx, to, ev.ExternalUID, *saved); err != nil {
			return nil, err
		}
		return s.store.GetEventByUID(ctx, to.ID, ev.ExternalUID)
	}

	// Move: create in the target, then delete from the source. If the delete
	// fails, undo the create so the event is not duplicated.
	oldPath, oldETag := obj.Path, obj.ETag
	moved := caldav.Object{Path: caldav.ObjectPathFor(to.ExternalID, ev.ExternalUID), Data: obj.Data}
	if _, err = client.PutObject(ctx, moved.Path, moved.Data, caldav.Precondition{IfNoneMatch: true}); err != nil {
		return nil, upstream(err)
	}
	// Only delete the original once the copy is confirmed on the server.
	saved, err := s.verify(ctx, client, to, "moved", moved.Path, ev.ExternalUID)
	if err != nil {
		return nil, err
	}
	moved = *saved
	if err := client.DeleteObject(ctx, oldPath, caldav.Precondition{IfMatch: oldETag}); err != nil && caldav.ErrorKind(err) != caldav.KindGone {
		if rbErr := client.DeleteObject(context.WithoutCancel(ctx), moved.Path, caldav.Precondition{IfMatch: moved.ETag}); rbErr != nil {
			s.log.Error("could not roll back event move; it may now exist in both calendars", "uid", ev.ExternalUID, "error", rbErr)
		}
		return nil, upstream(err)
	}
	if err := s.store.MoveUIDEvents(ctx, from.ID, to.ID, ev.ExternalUID); err != nil {
		return nil, err
	}
	if err := s.storeObject(ctx, to, ev.ExternalUID, moved); err != nil {
		return nil, err
	}
	return s.store.GetEventByUID(ctx, to.ID, ev.ExternalUID)
}

// DeleteEvent deletes a single event from the CalDAV server and locally.
func (s *Syncer) DeleteEvent(ctx context.Context, eventID int64, cal *store.Calendar) error {
	client, err := s.writeClient(ctx)
	if err != nil {
		return err
	}
	defer s.lockCalendars(cal.ID)()
	ev, err := s.lockedEvent(ctx, eventID)
	if err != nil {
		return err
	}
	obj, err := s.fetchSingle(ctx, client, ev)
	var we *WriteError
	if errors.As(err, &we) && we.Status == http.StatusNotFound {
		return nil // already gone upstream; local copy removed
	}
	if err != nil {
		return err
	}
	if err := client.DeleteObject(ctx, obj.Path, caldav.Precondition{IfMatch: obj.ETag}); err != nil && caldav.ErrorKind(err) != caldav.KindGone {
		return upstream(err)
	}
	if _, err := client.GetObject(ctx, obj.Path); err == nil {
		return writeErr(http.StatusBadGateway, "caldav_not_deleted", fmt.Sprintf(
			"The CalDAV server accepted the delete, but the event is still at %s.", obj.Path))
	}
	s.log.Info("event deleted on CalDAV server", "calendar", cal.Name, "path", obj.Path)
	return s.store.DeleteUIDEvents(ctx, ev.CalendarID, ev.ExternalUID)
}
