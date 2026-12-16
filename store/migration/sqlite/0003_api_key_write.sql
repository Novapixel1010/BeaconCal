-- Optional write access on API keys. Key-level: a 'write' key may create,
-- update and delete events in every calendar it is granted (api_key_calendars).
-- Existing keys stay read-only.
ALTER TABLE api_keys ADD COLUMN access_mode TEXT NOT NULL DEFAULT 'read' CHECK (access_mode IN ('read', 'write'));

-- Where each event came from on the CalDAV server, for write-back, and a
-- per-occurrence key so event IDs survive re-syncs.
ALTER TABLE events ADD COLUMN object_path TEXT NOT NULL DEFAULT '';
ALTER TABLE events ADD COLUMN etag TEXT NOT NULL DEFAULT '';
ALTER TABLE events ADD COLUMN instance_key TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_events_calendar_uid ON events (calendar_id, external_uid);
