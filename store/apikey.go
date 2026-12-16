package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// APIKey is a scoped, read-only API key. The secret itself is never stored.
type APIKey struct {
	ID         int64
	Name       string
	KeyPrefix  string
	KeyHash    string
	RevokedAt  *time.Time
	CreatedAt  time.Time
	LastUsedAt *time.Time
	// AccessMode is AccessRead or AccessWrite.
	AccessMode  string
	CalendarIDs []int64
}

// API key access modes. Write access is key-level: it applies to every
// calendar the key is granted.
const (
	AccessRead  = "read"
	AccessWrite = "write"
)

// ValidAccessMode reports whether m is a known access mode.
func ValidAccessMode(m string) bool { return m == AccessRead || m == AccessWrite }

// CanWrite reports whether the key may create, update and delete events.
func (k *APIKey) CanWrite() bool { return k.AccessMode == AccessWrite }

// ErrUnknownCalendar is returned when an API key is granted a calendar ID that does not exist.
var ErrUnknownCalendar = errors.New("unknown calendar id")

// ErrRevoked is returned when modifying a revoked API key.
var ErrRevoked = errors.New("api key is revoked")

const apiKeyCols = `id, name, key_prefix, key_hash, revoked_at, created_at, last_used_at, access_mode`

func scanAPIKey(row interface{ Scan(...any) error }) (*APIKey, error) {
	var k APIKey
	var revoked, used sql.NullInt64
	var created int64
	err := row.Scan(&k.ID, &k.Name, &k.KeyPrefix, &k.KeyHash, &revoked, &created, &used, &k.AccessMode)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	k.RevokedAt, k.LastUsedAt = nullUnix(revoked), nullUnix(used)
	k.CreatedAt = time.Unix(created, 0).UTC()
	k.CalendarIDs = []int64{}
	return &k, nil
}

func checkCalendarIDs(ctx context.Context, tx *sql.Tx, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM calendars WHERE id IN (`+placeholders(len(ids))+`)`,
		int64Args(ids)...).Scan(&n); err != nil {
		return err
	}
	if n != len(ids) {
		return ErrUnknownCalendar
	}
	return nil
}

func setGrants(ctx context.Context, tx *sql.Tx, keyID int64, ids []int64) error {
	if err := checkCalendarIDs(ctx, tx, ids); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM api_key_calendars WHERE api_key_id = ?`, keyID); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT INTO api_key_calendars (api_key_id, calendar_id) VALUES (?, ?)`, keyID, id); err != nil {
			return err
		}
	}
	return nil
}

// CreateAPIKey stores a new key (by hash) and its calendar grants.
// calendarIDs must be de-duplicated by the caller.
func (s *Store) CreateAPIKey(ctx context.Context, name, prefix, hash, accessMode string, calendarIDs []int64) (*APIKey, error) {
	var id int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO api_keys (name, key_prefix, key_hash, access_mode, created_at) VALUES (?, ?, ?, ?, ?)`,
			name, prefix, hash, accessMode, s.unix())
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		return setGrants(ctx, tx, id, calendarIDs)
	})
	if err != nil {
		return nil, err
	}
	return s.GetAPIKey(ctx, id)
}

// GetAPIKey returns a key (revoked or not) with its granted calendar IDs.
func (s *Store) GetAPIKey(ctx context.Context, id int64) (*APIKey, error) {
	k, err := scanAPIKey(s.db.QueryRowContext(ctx, `SELECT `+apiKeyCols+` FROM api_keys WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	grants, err := s.grantsByKey(ctx, &k.ID)
	if err != nil {
		return nil, err
	}
	if ids, ok := grants[k.ID]; ok {
		k.CalendarIDs = ids
	}
	return k, nil
}

// ListAPIKeys returns all keys, newest first, with their calendar IDs.
func (s *Store) ListAPIKeys(ctx context.Context) ([]*APIKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+apiKeyCols+` FROM api_keys ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*APIKey{}
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	grants, err := s.grantsByKey(ctx, nil)
	if err != nil {
		return nil, err
	}
	for _, k := range out {
		if ids, ok := grants[k.ID]; ok {
			k.CalendarIDs = ids
		}
	}
	return out, nil
}

func (s *Store) grantsByKey(ctx context.Context, keyID *int64) (map[int64][]int64, error) {
	q := `SELECT api_key_id, calendar_id FROM api_key_calendars`
	var args []any
	if keyID != nil {
		q += ` WHERE api_key_id = ?`
		args = append(args, *keyID)
	}
	q += ` ORDER BY api_key_id, calendar_id`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int64{}
	for rows.Next() {
		var k, c int64
		if err := rows.Scan(&k, &c); err != nil {
			return nil, err
		}
		out[k] = append(out[k], c)
	}
	return out, rows.Err()
}

// APIKeyPatch updates a key's name and/or calendar grants; nil fields are kept.
type APIKeyPatch struct {
	Name        *string
	AccessMode  *string
	CalendarIDs *[]int64
}

// UpdateAPIKey applies an APIKeyPatch. Revoked keys cannot be changed.
func (s *Store) UpdateAPIKey(ctx context.Context, id int64, p APIKeyPatch) (*APIKey, error) {
	k, err := s.GetAPIKey(ctx, id)
	if err != nil {
		return nil, err
	}
	if k.RevokedAt != nil {
		return nil, ErrRevoked
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if p.Name != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE api_keys SET name = ? WHERE id = ?`, *p.Name, id); err != nil {
				return err
			}
		}
		if p.AccessMode != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE api_keys SET access_mode = ? WHERE id = ?`, *p.AccessMode, id); err != nil {
				return err
			}
		}
		if p.CalendarIDs != nil {
			return setGrants(ctx, tx, id, *p.CalendarIDs)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetAPIKey(ctx, id)
}

// RevokeAPIKey marks a key revoked. Revoking twice keeps the first timestamp.
func (s *Store) RevokeAPIKey(ctx context.Context, id int64) (*APIKey, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE api_keys SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ?`, s.unix(), id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetAPIKey(ctx, id)
}

// GetActiveAPIKeyByHash returns the unrevoked key with the given hash.
func (s *Store) GetActiveAPIKeyByHash(ctx context.Context, hash string) (*APIKey, error) {
	return scanAPIKey(s.db.QueryRowContext(ctx,
		`SELECT `+apiKeyCols+` FROM api_keys WHERE key_hash = ? AND revoked_at IS NULL`, hash))
}

// TouchAPIKey records key usage, at most once a minute to limit writes.
func (s *Store) TouchAPIKey(ctx context.Context, id int64) error {
	now := s.unix()
	_, err := s.db.ExecContext(ctx,
		`UPDATE api_keys SET last_used_at = ? WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`, now, id, now-60)
	return err
}
