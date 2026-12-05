package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Sync status values stored in caldav_configs.last_sync_status.
const (
	SyncStatusNever   = "never"
	SyncStatusOK      = "ok"
	SyncStatusWarning = "warning"
	SyncStatusError   = "error"
)

// CalDAVConfig is a CalDAV server connection. BeaconCal currently manages a
// single configuration; the table allows more for future use.
type CalDAVConfig struct {
	ID                  int64
	ServerURL           string
	Username            string
	EncryptedPassword   string
	SyncIntervalSeconds int
	LastSyncedAt        *time.Time
	LastSyncStatus      string
	LastSyncError       string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

const caldavCols = `id, server_url, username, encrypted_password, sync_interval_seconds,
	last_synced_at, last_sync_status, last_sync_error, created_at, updated_at`

func scanCalDAV(row interface{ Scan(...any) error }) (*CalDAVConfig, error) {
	var c CalDAVConfig
	var synced sql.NullInt64
	var created, updated int64
	err := row.Scan(&c.ID, &c.ServerURL, &c.Username, &c.EncryptedPassword, &c.SyncIntervalSeconds,
		&synced, &c.LastSyncStatus, &c.LastSyncError, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c.LastSyncedAt = nullUnix(synced)
	c.CreatedAt, c.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return &c, nil
}

// GetCalDAVConfig returns the active (first) CalDAV configuration.
func (s *Store) GetCalDAVConfig(ctx context.Context) (*CalDAVConfig, error) {
	return scanCalDAV(s.db.QueryRowContext(ctx, `SELECT `+caldavCols+` FROM caldav_configs ORDER BY id LIMIT 1`))
}

// CalDAVConfigUpdate describes a change to the CalDAV configuration.
// A nil EncryptedPassword keeps the stored password.
type CalDAVConfigUpdate struct {
	ServerURL           string
	Username            string
	EncryptedPassword   *string
	SyncIntervalSeconds int
}

// SaveCalDAVConfig creates or updates the active CalDAV configuration.
func (s *Store) SaveCalDAVConfig(ctx context.Context, u CalDAVConfigUpdate) (*CalDAVConfig, error) {
	now := s.unix()
	existing, err := s.GetCalDAVConfig(ctx)
	switch {
	case errors.Is(err, ErrNotFound):
		pw := ""
		if u.EncryptedPassword != nil {
			pw = *u.EncryptedPassword
		}
		_, err = s.db.ExecContext(ctx, `
			INSERT INTO caldav_configs (server_url, username, encrypted_password, sync_interval_seconds, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)`, u.ServerURL, u.Username, pw, u.SyncIntervalSeconds, now, now)
	case err != nil:
		return nil, err
	default:
		pw := existing.EncryptedPassword
		if u.EncryptedPassword != nil {
			pw = *u.EncryptedPassword
		}
		_, err = s.db.ExecContext(ctx, `
			UPDATE caldav_configs SET server_url = ?, username = ?, encrypted_password = ?,
				sync_interval_seconds = ?, updated_at = ? WHERE id = ?`,
			u.ServerURL, u.Username, pw, u.SyncIntervalSeconds, now, existing.ID)
	}
	if err != nil {
		return nil, err
	}
	return s.GetCalDAVConfig(ctx)
}

// RecordSyncResult stores the outcome of a sync pass.
func (s *Store) RecordSyncResult(ctx context.Context, configID int64, at time.Time, status, errMsg string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE caldav_configs SET last_synced_at = ?, last_sync_status = ?, last_sync_error = ? WHERE id = ?`,
		at.Unix(), status, errMsg, configID)
	return err
}
