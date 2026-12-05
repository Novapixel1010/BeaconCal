package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// AdminUser is an administrator account.
type AdminUser struct {
	ID           int64
	Username     string
	PasswordHash string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// CountAdminUsers returns the number of admin accounts.
func (s *Store) CountAdminUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_users`).Scan(&n)
	return n, err
}

// CreateAdminUser inserts an admin account.
func (s *Store) CreateAdminUser(ctx context.Context, username, passwordHash string) (*AdminUser, error) {
	now := s.unix()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO admin_users (username, password_hash, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		username, passwordHash, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	t := time.Unix(now, 0).UTC()
	return &AdminUser{ID: id, Username: username, PasswordHash: passwordHash, CreatedAt: t, UpdatedAt: t}, nil
}

// GetAdminUserByUsername looks up an admin by username.
func (s *Store) GetAdminUserByUsername(ctx context.Context, username string) (*AdminUser, error) {
	var u AdminUser
	var created, updated int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, created_at, updated_at FROM admin_users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.CreatedAt, u.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return &u, nil
}

// AdminSession is an authenticated admin session. Only the token hash is stored.
type AdminSession struct {
	ID        int64
	AdminUser AdminUser
	ExpiresAt time.Time
}

// CreateAdminSession stores a session for the given token hash.
func (s *Store) CreateAdminSession(ctx context.Context, adminUserID int64, tokenHash string, ttl time.Duration) (time.Time, error) {
	now := s.now()
	expires := now.Add(ttl)
	// Opportunistically drop expired sessions.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE expires_at <= ?`, now.Unix()); err != nil {
		return time.Time{}, err
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO admin_sessions (admin_user_id, token_hash, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		adminUserID, tokenHash, now.Unix(), expires.Unix())
	return expires.UTC().Truncate(time.Second), err
}

// GetAdminSession returns the unexpired session with the given token hash.
func (s *Store) GetAdminSession(ctx context.Context, tokenHash string) (*AdminSession, error) {
	var sess AdminSession
	var expires int64
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.expires_at, u.id, u.username
		FROM admin_sessions s JOIN admin_users u ON u.id = s.admin_user_id
		WHERE s.token_hash = ? AND s.expires_at > ?`, tokenHash, s.unix()).
		Scan(&sess.ID, &expires, &sess.AdminUser.ID, &sess.AdminUser.Username)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sess.ExpiresAt = time.Unix(expires, 0).UTC()
	return &sess, nil
}

// DeleteAdminSession invalidates a session.
func (s *Store) DeleteAdminSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE token_hash = ?`, tokenHash)
	return err
}
