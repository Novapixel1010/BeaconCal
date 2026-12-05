package store

import (
	"context"
	"database/sql"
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
	UpdatedAt           time.Time
}

// ReplaceCalendarEvents atomically replaces all stored events of a calendar
// with the given set and clears its sync error.
func (s *Store) ReplaceCalendarEvents(ctx context.Context, calendarID int64, events []Event) error {
	now := s.unix()
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM events WHERE calendar_id = ?`, calendarID); err != nil {
			return err
		}
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO events (calendar_id, external_uid, title, description, location, start_at, end_at,
				all_day, timezone, is_recurring_instance, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, e := range events {
			if _, err := stmt.ExecContext(ctx, calendarID, e.ExternalUID, e.Title, e.Description, e.Location,
				e.StartAt.Unix(), e.EndAt.Unix(), e.AllDay, e.Timezone, e.IsRecurringInstance, now); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE calendars SET sync_error = '' WHERE id = ?`, calendarID)
		return err
	})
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
	query := `SELECT id, calendar_id, external_uid, title, description, location, start_at, end_at,
			all_day, timezone, is_recurring_instance, updated_at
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
		var e Event
		var start, end, updated int64
		if err := rows.Scan(&e.ID, &e.CalendarID, &e.ExternalUID, &e.Title, &e.Description, &e.Location,
			&start, &end, &e.AllDay, &e.Timezone, &e.IsRecurringInstance, &updated); err != nil {
			return nil, err
		}
		e.StartAt, e.EndAt = time.Unix(start, 0).UTC(), time.Unix(end, 0).UTC()
		e.UpdatedAt = time.Unix(updated, 0).UTC()
		out = append(out, &e)
	}
	return out, rows.Err()
}
