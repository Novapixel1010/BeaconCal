package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Event is a single (possibly expanded recurring) event occurrence.
type Event struct {
	ID                  int64
	CalendarID          int64
	ExternalUID         string
	Title               string
	Description         string
	Location            string
	StartAt             time.Time
	EndAt               time.Time
	AllDay              bool
	Timezone            string
	IsRecurringInstance bool
	// ObjectPath and ETag identify the CalDAV object the event came from.
	ObjectPath string
	ETag       string
	// InstanceKey distinguishes occurrences of a recurring event ("" for
	// single events). (CalendarID, ExternalUID, InstanceKey) is stable across
	// syncs, so event IDs are too.
	InstanceKey string
	UpdatedAt   time.Time
}

const eventCols = `id, calendar_id, external_uid, title, description, location, start_at, end_at,
	all_day, timezone, is_recurring_instance, object_path, etag, instance_key, updated_at`

func scanEvent(row interface{ Scan(...any) error }) (*Event, error) {
	var e Event
	var start, end, updated int64
	err := row.Scan(&e.ID, &e.CalendarID, &e.ExternalUID, &e.Title, &e.Description, &e.Location,
		&start, &end, &e.AllDay, &e.Timezone, &e.IsRecurringInstance, &e.ObjectPath, &e.ETag, &e.InstanceKey, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	e.StartAt, e.EndAt = time.Unix(start, 0).UTC(), time.Unix(end, 0).UTC()
	e.UpdatedAt = time.Unix(updated, 0).UTC()
	return &e, nil
}

// replaceEvents replaces the events of a calendar (or of one UID in it when
// uid is non-nil) with the given set, reusing the IDs of rows with the same
// (UID, instance key).
func (s *Store) replaceEvents(ctx context.Context, tx *sql.Tx, calendarID int64, uid *string, events []Event) error {
	now := s.unix()
	q := `SELECT id, external_uid, instance_key FROM events WHERE calendar_id = ?`
	args := []any{calendarID}
	if uid != nil {
		q += ` AND external_uid = ?`
		args = append(args, *uid)
	}
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	existing := map[string]int64{}
	for rows.Next() {
		var id int64
		var u, k string
		if err := rows.Scan(&id, &u, &k); err != nil {
			rows.Close()
			return err
		}
		existing[u+"\x00"+k] = id
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	upd, err := tx.PrepareContext(ctx, `UPDATE events SET title = ?, description = ?, location = ?, start_at = ?, end_at = ?,
		all_day = ?, timezone = ?, is_recurring_instance = ?, object_path = ?, etag = ?, updated_at = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer upd.Close()
	ins, err := tx.PrepareContext(ctx, `INSERT INTO events (calendar_id, external_uid, title, description, location, start_at, end_at,
		all_day, timezone, is_recurring_instance, object_path, etag, instance_key, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer ins.Close()

	for _, e := range events {
		key := e.ExternalUID + "\x00" + e.InstanceKey
		if id, ok := existing[key]; ok {
			delete(existing, key) // a duplicate key gets a fresh row
			if _, err := upd.ExecContext(ctx, e.Title, e.Description, e.Location, e.StartAt.Unix(), e.EndAt.Unix(),
				e.AllDay, e.Timezone, e.IsRecurringInstance, e.ObjectPath, e.ETag, now, id); err != nil {
				return err
			}
			continue
		}
		if _, err := ins.ExecContext(ctx, calendarID, e.ExternalUID, e.Title, e.Description, e.Location,
			e.StartAt.Unix(), e.EndAt.Unix(), e.AllDay, e.Timezone, e.IsRecurringInstance, e.ObjectPath, e.ETag, e.InstanceKey, now); err != nil {
			return err
		}
	}
	for _, id := range existing {
		if _, err := tx.ExecContext(ctx, `DELETE FROM events WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

// ReplaceCalendarEvents atomically replaces all stored events of a calendar
// with the given set and clears its sync error. IDs of unchanged occurrences
// are preserved.
func (s *Store) ReplaceCalendarEvents(ctx context.Context, calendarID int64, events []Event) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.replaceEvents(ctx, tx, calendarID, nil, events); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE calendars SET sync_error = '' WHERE id = ?`, calendarID)
		return err
	})
}

// ReplaceUIDEvents replaces the stored occurrences of one event (by UID) in a
// calendar, e.g. after writing that event to the CalDAV server.
func (s *Store) ReplaceUIDEvents(ctx context.Context, calendarID int64, uid string, events []Event) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return s.replaceEvents(ctx, tx, calendarID, &uid, events) })
}

// DeleteUIDEvents removes every stored occurrence of a UID from a calendar.
func (s *Store) DeleteUIDEvents(ctx context.Context, calendarID int64, uid string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM events WHERE calendar_id = ? AND external_uid = ?`, calendarID, uid)
	return err
}

// MoveUIDEvents moves the rows of a UID to another calendar, keeping their
// IDs. Rows already in the target calendar with that UID are replaced.
func (s *Store) MoveUIDEvents(ctx context.Context, fromCalendarID, toCalendarID int64, uid string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM events WHERE calendar_id = ? AND external_uid = ?`, toCalendarID, uid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE events SET calendar_id = ? WHERE calendar_id = ? AND external_uid = ?`,
		toCalendarID, fromCalendarID, uid); err != nil {
		return err
	}
	return tx.Commit()
}

// GetEvent returns one event by ID.
func (s *Store) GetEvent(ctx context.Context, id int64) (*Event, error) {
	return scanEvent(s.db.QueryRowContext(ctx, `SELECT `+eventCols+` FROM events WHERE id = ?`, id))
}

// GetEventByUID returns the single (non-recurring) event with a UID in a calendar.
func (s *Store) GetEventByUID(ctx context.Context, calendarID int64, uid string) (*Event, error) {
	return scanEvent(s.db.QueryRowContext(ctx,
		`SELECT `+eventCols+` FROM events WHERE calendar_id = ? AND external_uid = ? AND instance_key = '' ORDER BY id LIMIT 1`,
		calendarID, uid))
}

// EventQuery selects events overlapping [Start, End) in the given calendars.
type EventQuery struct {
	CalendarIDs []int64
	Start, End  time.Time
	Limit       int
}

// ListEvents returns events matching q, ordered by start time. Callers are
// responsible for passing only calendar IDs the requester may read.
func (s *Store) ListEvents(ctx context.Context, q EventQuery) ([]*Event, error) {
	if len(q.CalendarIDs) == 0 {
		return []*Event{}, nil
	}
	args := int64Args(q.CalendarIDs)
	args = append(args, q.End.Unix(), q.Start.Unix())
	query := `SELECT ` + eventCols + `
		FROM events WHERE calendar_id IN (` + placeholders(len(q.CalendarIDs)) + `)
			AND start_at < ? AND end_at > ?
		ORDER BY start_at, end_at, id`
	if q.Limit > 0 {
		query += ` LIMIT ?`
		args = append(args, q.Limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Event{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
