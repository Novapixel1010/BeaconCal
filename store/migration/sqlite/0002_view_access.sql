-- Optional visitor password gating the public calendar view (single row).
CREATE TABLE calendar_view_access (
  id                       INTEGER PRIMARY KEY CHECK (id = 1),
  visitor_password_enabled INTEGER NOT NULL DEFAULT 0,
  -- bcrypt hash of the 8-12 character visitor password; never returned by any API.
  visitor_password_hash    TEXT,
  visitor_password_length  INTEGER,
  -- Bumped whenever the password changes or protection is disabled, which
  -- invalidates every visitor session issued for an older version.
  visitor_password_version INTEGER NOT NULL DEFAULT 1,
  updated_at               INTEGER NOT NULL
);
INSERT INTO calendar_view_access (id, updated_at) VALUES (1, CAST(strftime('%s', 'now') AS INTEGER));
