package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Calendar is a calendar discovered on a CalDAV server.
type Calendar struct {
	ID                  int64
	CalDAVConfigID      int64
	ExternalID          string
	Name                string
	Color               string
	IsVisibleOnFrontend bool
	Enabled             bool
	MissingSince        *time.Time
	SyncError           string
	UpdatedAt           time.Time
}

// Available reports whether the calendar may be served by any read API:
// it must be enabled and still present on the CalDAV server.
func (c *Calendar) Available() bool { return c.Enabled && c.MissingSince == nil }

const calendarCols = `c.id, c.caldav_config_id, c.external_id, c.name, c.color, c.is_visible_on_frontend,
	c.enabled, c.missing_since, c.sync_error, c.updated_at`

// availableCond restricts a query on alias c to calendars that can be served.
const availableCond = `c.enabled = 1 AND c.missing_since IS NULL`

func scanCalendar(row interface{ Scan(...any) error }) (*Calendar, error) {
	var c Calendar
	var missing sql.NullInt64
	var updated int64
	err := row.Scan(&c.ID, &c.CalDAVConfigID, &c.ExternalID, &c.Name, &c.Color, &c.IsVisibleOnFrontend,
		&c.Enabled, &missing, &c.SyncError, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c.MissingSince = nullUnix(missing)
	c.UpdatedAt = time.Unix(updated, 0).UTC()
	return &c, nil
}

func (s *Store) queryCalendars(ctx context.Context, query string, args ...any) ([]*Calendar, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Calendar{}
	for rows.Next() {
		c, err := scanCalendar(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListCalendars returns every known calendar, for the admin panel.
func (s *Store) ListCalendars(ctx context.Context) ([]*Calendar, error) {
	return s.queryCalendars(ctx, `SELECT `+calendarCols+` FROM calendars c ORDER BY c.name COLLATE NOCASE, c.id`)
}

// ListFrontendCalendars returns calendars that are enabled, present on the
// server, and marked visible on the public frontend.
func (s *Store) ListFrontendCalendars(ctx context.Context) ([]*Calendar, error) {
	return s.queryCalendars(ctx, `SELECT `+calendarCols+` FROM calendars c
		WHERE `+availableCond+` AND c.is_visible_on_frontend = 1
		ORDER BY c.name COLLATE NOCASE, c.id`)
}

// ListAPIKeyCalendars returns the calendars granted to an API key. With
// availableOnly, disabled and missing calendars are omitted. Frontend
// visibility is deliberately ignored: API access is independent of it.
func (s *Store) ListAPIKeyCalendars(ctx context.Context, apiKeyID int64, availableOnly bool) ([]*Calendar, error) {
	q := `SELECT ` + calendarCols + ` FROM calendars c
		JOIN api_key_calendars akc ON akc.calendar_id = c.id
		WHERE akc.api_key_id = ?`
	if availableOnly {
		q += ` AND ` + availableCond
	}
	q += ` ORDER BY c.name COLLATE NOCASE, c.id`
	return s.queryCalendars(ctx, q, apiKeyID)
}

// GetCalendar returns one calendar by ID.
func (s *Store) GetCalendar(ctx context.Context, id int64) (*Calendar, error) {
	return scanCalendar(s.db.QueryRowContext(ctx, `SELECT `+calendarCols+` FROM calendars c WHERE c.id = ?`, id))
}

// CalendarPatch changes admin-controlled calendar flags; nil fields are kept.
type CalendarPatch struct {
	IsVisibleOnFrontend *bool
	Enabled             *bool
}

// UpdateCalendar applies a CalendarPatch.
func (s *Store) UpdateCalendar(ctx context.Context, id int64, p CalendarPatch) (*Calendar, error) {
	c, err := s.GetCalendar(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.IsVisibleOnFrontend != nil {
		c.IsVisibleOnFrontend = *p.IsVisibleOnFrontend
	}
	if p.Enabled != nil {
		c.Enabled = *p.Enabled
	}
	_, err = s.db.ExecContext(ctx, `UPDATE calendars SET is_visible_on_frontend = ?, enabled = ?, updated_at = ? WHERE id = ?`,
		c.IsVisibleOnFrontend, c.Enabled, s.unix(), id)
	if err != nil {
		return nil, err
	}
	return s.GetCalendar(ctx, id)
}

// RemoteCalendar is a calendar as reported by the CalDAV server.
type RemoteCalendar struct {
	ExternalID string
	Name       string
	Color      string
}

// ReconcileCalendars upserts the calendars reported by the server for a
// config and flags those no longer reported as missing (their API key grants
// are kept, and they reappear automatically if the server lists them again).
// New calendars start enabled but hidden from the frontend, so nothing becomes
// public until an admin opts in. It returns the config's calendars.
func (s *Store) ReconcileCalendars(ctx context.Context, configID int64, remote []RemoteCalendar) ([]*Calendar, error) {
	now := s.unix()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		seen := map[string]bool{}
		for _, rc := range remote {
			seen[rc.ExternalID] = true
			_, err := tx.ExecContext(ctx, `
				INSERT INTO calendars (caldav_config_id, external_id, name, color, is_visible_on_frontend, enabled, updated_at)
				VALUES (?, ?, ?, ?, 0, 1, ?)
				ON CONFLICT (caldav_config_id, external_id) DO UPDATE SET
					name = excluded.name, color = excluded.color, missing_since = NULL, updated_at = excluded.updated_at`,
				configID, rc.ExternalID, rc.Name, rc.Color, now)
			if err != nil {
				return err
			}
		}
		rows, err := tx.QueryContext(ctx, `SELECT id, external_id FROM calendars WHERE caldav_config_id = ? AND missing_since IS NULL`, configID)
		if err != nil {
			return err
		}
		var gone []int64
		for rows.Next() {
			var id int64
			var ext string
			if err := rows.Scan(&id, &ext); err != nil {
				rows.Close()
				return err
			}
			if !seen[ext] {
				gone = append(gone, id)
			}
		}
		rows.Close()
		for _, id := range gone {
			if _, err := tx.ExecContext(ctx, `UPDATE calendars SET missing_since = ?, updated_at = ? WHERE id = ?`, now, now, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM events WHERE calendar_id = ?`, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.queryCalendars(ctx, `SELECT `+calendarCols+` FROM calendars c WHERE c.caldav_config_id = ? ORDER BY c.id`, configID)
}

// SetCalendarSyncError records (or clears, with "") a per-calendar sync error.
func (s *Store) SetCalendarSyncError(ctx context.Context, id int64, msg string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE calendars SET sync_error = ? WHERE id = ?`, msg, id)
	return err
}
