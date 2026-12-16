-- Instance-wide settings (single row).
CREATE TABLE app_settings (
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  -- IANA time zone for the calendar ('' = use BEACONCAL_TIMEZONE).
  timezone   TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL
);
INSERT INTO app_settings (id, updated_at) VALUES (1, CAST(strftime('%s', 'now') AS INTEGER));
