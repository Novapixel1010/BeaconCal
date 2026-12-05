-- BeaconCal initial schema. All timestamps are Unix seconds (UTC).

CREATE TABLE admin_users (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  username      TEXT    NOT NULL UNIQUE,
  password_hash TEXT    NOT NULL,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);

CREATE TABLE admin_sessions (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  admin_user_id INTEGER NOT NULL REFERENCES admin_users(id) ON DELETE CASCADE,
  token_hash    TEXT    NOT NULL UNIQUE,
  created_at    INTEGER NOT NULL,
  expires_at    INTEGER NOT NULL
);

CREATE TABLE caldav_configs (
  id                    INTEGER PRIMARY KEY AUTOINCREMENT,
  server_url            TEXT    NOT NULL,
  username              TEXT    NOT NULL DEFAULT '',
  encrypted_password    TEXT    NOT NULL DEFAULT '',
  sync_interval_seconds INTEGER NOT NULL DEFAULT 900,
  last_synced_at        INTEGER,
  last_sync_status      TEXT    NOT NULL DEFAULT 'never',
  last_sync_error       TEXT    NOT NULL DEFAULT '',
  created_at            INTEGER NOT NULL,
  updated_at            INTEGER NOT NULL
);

CREATE TABLE calendars (
  id                     INTEGER PRIMARY KEY AUTOINCREMENT,
  caldav_config_id       INTEGER NOT NULL REFERENCES caldav_configs(id) ON DELETE CASCADE,
  external_id            TEXT    NOT NULL,
  name                   TEXT    NOT NULL,
  color                  TEXT    NOT NULL DEFAULT '',
  is_visible_on_frontend INTEGER NOT NULL DEFAULT 0,
  enabled                INTEGER NOT NULL DEFAULT 1,
  -- Set when the calendar disappeared from the CalDAV server; it is kept so
  -- API key grants survive, but it is omitted from every read API.
  missing_since          INTEGER,
  sync_error             TEXT    NOT NULL DEFAULT '',
  updated_at             INTEGER NOT NULL,
  UNIQUE (caldav_config_id, external_id)
);

CREATE TABLE events (
  id                    INTEGER PRIMARY KEY AUTOINCREMENT,
  calendar_id           INTEGER NOT NULL REFERENCES calendars(id) ON DELETE CASCADE,
  external_uid          TEXT    NOT NULL,
  title                 TEXT    NOT NULL DEFAULT '',
  description           TEXT    NOT NULL DEFAULT '',
  location              TEXT    NOT NULL DEFAULT '',
  start_at              INTEGER NOT NULL,
  end_at                INTEGER NOT NULL,
  all_day               INTEGER NOT NULL DEFAULT 0,
  timezone              TEXT    NOT NULL DEFAULT '',
  is_recurring_instance INTEGER NOT NULL DEFAULT 0,
  updated_at            INTEGER NOT NULL
);
CREATE INDEX idx_events_calendar_range ON events (calendar_id, start_at, end_at);

CREATE TABLE api_keys (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  name         TEXT    NOT NULL,
  key_prefix   TEXT    NOT NULL,
  key_hash     TEXT    NOT NULL UNIQUE,
  revoked_at   INTEGER,
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER
);

CREATE TABLE api_key_calendars (
  api_key_id  INTEGER NOT NULL REFERENCES api_keys(id) ON DELETE CASCADE,
  calendar_id INTEGER NOT NULL REFERENCES calendars(id) ON DELETE CASCADE,
  PRIMARY KEY (api_key_id, calendar_id)
);
CREATE INDEX idx_api_key_calendars_calendar ON api_key_calendars (calendar_id);
