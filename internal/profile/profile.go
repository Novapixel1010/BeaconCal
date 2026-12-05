// Package profile holds BeaconCal's runtime configuration, loaded from the
// environment at startup.
package profile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/novapixel1010/beaconcal/internal/secret"
)

// Profile is the runtime configuration of a BeaconCal instance.
type Profile struct {
	// Addr is the address the HTTP server listens on, e.g. ":8081".
	Addr string
	// DataDir holds the SQLite database.
	DataDir string
	// DSN is the SQLite database path. Defaults to DataDir/beaconcal.db.
	DSN string
	// EncryptionKey is the raw 32-byte key used for AES-256-GCM encryption of
	// CalDAV passwords and (via a derived sub-key) API key hashing.
	EncryptionKey []byte

	// AdminUsername and AdminPassword bootstrap the first admin account when
	// no admin exists yet. They are ignored once an admin exists.
	AdminUsername string
	AdminPassword string

	// SessionTTL is how long an admin session stays valid.
	SessionTTL time.Duration
	// DefaultTimezone is used for floating (zone-less) iCalendar times.
	DefaultTimezone *time.Location
	// SyncPastDays and SyncFutureDays bound the window of events fetched and
	// expanded from CalDAV.
	SyncPastDays   int
	SyncFutureDays int
	// CalDAVTimeout bounds each CalDAV HTTP request.
	CalDAVTimeout time.Duration
}

// FromEnv builds a Profile from BEACONCAL_* environment variables. It fails
// fast with a descriptive error when required values are missing or invalid.
func FromEnv() (*Profile, error) {
	return fromLookup(os.LookupEnv)
}

func fromLookup(lookup func(string) (string, bool)) (*Profile, error) {
	get := func(name, def string) string {
		if v, ok := lookup(name); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}

	p := &Profile{
		Addr:          get("BEACONCAL_ADDR", ":8081"),
		DataDir:       get("BEACONCAL_DATA_DIR", "./data"),
		AdminUsername: get("BEACONCAL_ADMIN_USERNAME", ""),
	}
	// Passwords are not trimmed: whitespace may be intentional.
	if v, ok := lookup("BEACONCAL_ADMIN_PASSWORD"); ok {
		p.AdminPassword = v
	}
	p.DSN = get("BEACONCAL_DB_PATH", filepath.Join(p.DataDir, "beaconcal.db"))

	rawKey := get("BEACONCAL_ENCRYPTION_KEY", "")
	if rawKey == "" {
		return nil, errors.New("BEACONCAL_ENCRYPTION_KEY is required: generate one with `openssl rand -base64 32`")
	}
	key, err := secret.ParseKey(rawKey)
	if err != nil {
		return nil, fmt.Errorf("BEACONCAL_ENCRYPTION_KEY is invalid: %w", err)
	}
	p.EncryptionKey = key

	if p.SessionTTL, err = parseDuration(get("BEACONCAL_SESSION_TTL", "168h"), "BEACONCAL_SESSION_TTL"); err != nil {
		return nil, err
	}
	if p.CalDAVTimeout, err = parseDuration(get("BEACONCAL_CALDAV_TIMEOUT", "30s"), "BEACONCAL_CALDAV_TIMEOUT"); err != nil {
		return nil, err
	}
	tz := get("BEACONCAL_TIMEZONE", "UTC")
	if p.DefaultTimezone, err = time.LoadLocation(tz); err != nil {
		return nil, fmt.Errorf("BEACONCAL_TIMEZONE %q is not a valid IANA time zone: %w", tz, err)
	}
	if p.SyncPastDays, err = parseInt(get("BEACONCAL_SYNC_PAST_DAYS", "90"), "BEACONCAL_SYNC_PAST_DAYS", 1, 3650); err != nil {
		return nil, err
	}
	if p.SyncFutureDays, err = parseInt(get("BEACONCAL_SYNC_FUTURE_DAYS", "365"), "BEACONCAL_SYNC_FUTURE_DAYS", 1, 3650); err != nil {
		return nil, err
	}
	if (p.AdminUsername == "") != (p.AdminPassword == "") {
		return nil, errors.New("BEACONCAL_ADMIN_USERNAME and BEACONCAL_ADMIN_PASSWORD must be set together")
	}
	return p, nil
}

func parseDuration(v, name string) (time.Duration, error) {
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s %q is not a valid positive duration (e.g. 30s, 12h)", name, v)
	}
	return d, nil
}

func parseInt(v, name string, lo, hi int) (int, error) {
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("%s %q must be an integer between %d and %d", name, v, lo, hi)
	}
	return n, nil
}
