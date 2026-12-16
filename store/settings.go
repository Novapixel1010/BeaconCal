package store

import "context"

// GetTimezoneSetting returns the calendar time zone chosen by an admin, or
// "" when none was chosen (the BEACONCAL_TIMEZONE default applies).
func (s *Store) GetTimezoneSetting(ctx context.Context) (string, error) {
	var tz string
	err := s.db.QueryRowContext(ctx, `SELECT timezone FROM app_settings WHERE id = 1`).Scan(&tz)
	return tz, err
}

// SetTimezoneSetting stores the calendar time zone ("" resets to the default).
func (s *Store) SetTimezoneSetting(ctx context.Context, tz string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE app_settings SET timezone = ?, updated_at = ? WHERE id = 1`, tz, s.unix())
	return err
}
