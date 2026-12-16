package store

import (
	"context"
	"database/sql"
	"time"
)

// ViewAccess holds the visitor password settings for the public calendar.
type ViewAccess struct {
	Enabled      bool
	PasswordHash string // empty when no password has been set
	// PasswordLength is the number of characters (runes), 0 when unset.
	PasswordLength int
	Version        int64
	UpdatedAt      time.Time
}

// GetViewAccess returns the visitor access settings.
func (s *Store) GetViewAccess(ctx context.Context) (*ViewAccess, error) {
	var v ViewAccess
	var hash sql.NullString
	var length sql.NullInt64
	var updated int64
	err := s.db.QueryRowContext(ctx, `SELECT visitor_password_enabled, visitor_password_hash, visitor_password_length,
			visitor_password_version, updated_at FROM calendar_view_access WHERE id = 1`).
		Scan(&v.Enabled, &hash, &length, &v.Version, &updated)
	if err != nil {
		return nil, err
	}
	v.PasswordHash = hash.String
	v.PasswordLength = int(length.Int64)
	v.UpdatedAt = time.Unix(updated, 0).UTC()
	return &v, nil
}

// ViewAccessUpdate changes visitor access. A non-nil NewPasswordHash replaces
// the password; ClearPassword removes it.
type ViewAccessUpdate struct {
	Enabled           bool
	NewPasswordHash   *string
	NewPasswordLength int
	ClearPassword     bool
}

// SaveViewAccess applies u. The version is incremented when the password
// changes or is cleared, or when protection is turned off, so that existing
// visitor sessions stop working.
func (s *Store) SaveViewAccess(ctx context.Context, u ViewAccessUpdate) (*ViewAccess, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var enabled bool
		var hash sql.NullString
		var length sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT visitor_password_enabled, visitor_password_hash, visitor_password_length
				FROM calendar_view_access WHERE id = 1`).Scan(&enabled, &hash, &length); err != nil {
			return err
		}
		bump := false
		switch {
		case u.NewPasswordHash != nil:
			hash = sql.NullString{String: *u.NewPasswordHash, Valid: true}
			length = sql.NullInt64{Int64: int64(u.NewPasswordLength), Valid: true}
			bump = true
		case u.ClearPassword && hash.Valid:
			hash, length = sql.NullString{}, sql.NullInt64{}
			bump = true
		}
		if enabled && !u.Enabled {
			bump = true
		}
		inc := 0
		if bump {
			inc = 1
		}
		_, err := tx.ExecContext(ctx, `UPDATE calendar_view_access SET visitor_password_enabled = ?, visitor_password_hash = ?,
				visitor_password_length = ?, visitor_password_version = visitor_password_version + ?, updated_at = ? WHERE id = 1`,
			u.Enabled, hash, length, inc, s.unix())
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.GetViewAccess(ctx)
}
