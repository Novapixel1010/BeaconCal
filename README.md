# BeaconCal

BeaconCal is a bridge between your CalDAV calendar and everything else. It
connects to the CalDAV server you already use (Nextcloud, Radicale, Baïkal,
Fastmail…) and gives your services a simple, modern JSON API in place of
CalDAV and iCalendar: dashboards, bots, booking forms, home automation and
scripts. It can also publish chosen calendars as a web view, which you can
protect with a visitor password.

- **Read-only by default.** Each integration gets its own API key, limited to
  the calendars you pick.
- **Read & write when you choose.** An admin can give a key write access. It
  can then create, update and delete events on its calendars. BeaconCal writes
  those changes straight to your CalDAV server, so they appear in every
  connected calendar app (Thunderbird, eM Client, Apple Calendar, DAVx⁵…) the
  next time that app syncs.

- **Go** backend (standard library HTTP router, SQLite via `modernc.org/sqlite`, no cgo)
- **React 19 + TypeScript + Vite 8** frontend, embedded in the Go binary
- A single small Docker image (distroless, runs as non-root)

## Quick start (Docker)

```bash
cp .env.example .env
```

Set `BEACONCAL_ENCRYPTION_KEY` (e.g. `openssl rand -base64 32`) and
`BEACONCAL_ADMIN_PASSWORD` (12+ characters) in `.env`, then:

```bash
docker compose up --build -d
```

Open <http://localhost:8081>, click **Settings** (bottom-right), sign in, then:

1. **CalDAV Settings**: enter the server URL, username and password, save, and click **Test connection & sync**.
2. **Frontend Calendars**: switch on **Show on Frontend** for the calendars that should be public.
   New calendars start hidden, so nothing becomes public until you opt in.
3. **Time Zone**: choose the calendar time zone, for example `America/Chicago`. It applies to all events (see [Time zone](#time-zone)).
4. **Visitor Access** (optional): require an 8–12 character password to view the calendar, e.g. for a chess club or family schedule.
5. **API Keys**: create a key, choose **Read Only** (the default) or **Read & Write**, choose its calendars, and copy the key. It is shown only once.
   Write access needs no other setup. Changes go straight to the CalDAV server with the account configured in step 1, so that account must be allowed to write to those calendars.

## Configuration

All configuration is via environment variables.

| Variable | Default | Description |
| --- | --- | --- |
| `BEACONCAL_ENCRYPTION_KEY` | **required** | 32 bytes, base64 or hex. Encrypts the CalDAV password (AES-256-GCM) and keys the API key hashes (HMAC-SHA256). The server refuses to start if it is missing or invalid. Changing it invalidates existing API keys and the saved CalDAV password. |
| `BEACONCAL_ADMIN_USERNAME` / `BEACONCAL_ADMIN_PASSWORD` | – | Create the first admin account when none exists. Ignored afterwards. The password must be 12+ characters. |
| `BEACONCAL_ADDR` | `:8081` | Listen address. |
| `BEACONCAL_DATA_DIR` | `./data` (`/var/opt/beaconcal` in Docker) | Directory for the SQLite database. |
| `BEACONCAL_DB_PATH` | `$DATA_DIR/beaconcal.db` | Database file. |
| `BEACONCAL_TIMEZONE` | `UTC` | Default calendar time zone (IANA name). The **Time Zone** tab in the admin panel overrides it. |
| `BEACONCAL_SESSION_TTL` | `168h` | Admin session lifetime. |
| `BEACONCAL_CALDAV_TIMEOUT` | `30s` | Per-request CalDAV timeout. |
| `BEACONCAL_SYNC_PAST_DAYS` / `BEACONCAL_SYNC_FUTURE_DAYS` | `90` / `365` | Window of events synced and recurring-event expansion. |
| `BEACONCAL_LOG_LEVEL` | `info` | `debug` logs every request (paths only, never headers or query strings). |

Put BeaconCal behind a TLS-terminating reverse proxy in production. The session
cookie gets the `Secure` flag when the request arrives over HTTPS or with
`X-Forwarded-Proto: https`.

## API

All responses are JSON. Errors look like `{"error": {"code": "...", "message": "..."}}`.

### External API (`/api/v1`)

Authenticate with `Authorization: Bearer <key>` or `X-API-Key: <key>`.

```bash
curl -H "Authorization: Bearer bcal_..." "https://cal.example.com/api/v1/calendars"
```

```bash
curl -H "Authorization: Bearer bcal_..." "https://cal.example.com/api/v1/events?start=2026-01-01&end=2026-02-01&calendar_id=3"
```

**Access model.** Each key has an `access_mode` that covers every calendar
granted to it:

- `read` (the default, and the mode of every key created before write access
  existed): it can list calendars and read events.
- `write`: it can also create, update and delete events on its granted
  calendars.

There are no per-calendar permissions. A key that needs write access to one
calendar and read access to another should be split into two keys. Admins can
switch a key's mode at any time without changing its secret.

| Endpoint | Description |
| --- | --- |
| `GET /api/v1/calendars` | Calendars granted to this key, plus the calendar `timezone`. Frontend visibility does not matter. Disabled calendars, and calendars removed from the CalDAV server, are left out. |
| `GET /api/v1/events` | Events from the key's calendars. Query: `start`, `end` (RFC 3339 or `YYYY-MM-DD`, at most 366 days apart; defaults to today plus 31 days), `calendar_id` (repeatable or comma-separated), `limit` (1–5000, default 2000; `truncated: true` when more matched). |
| `GET /api/v1/events/{id}` | One event: `{"event": {...}}`. |
| `POST /api/v1/events` | **Write keys only.** Create an event. Returns `201` with `{"event": {...}}` and a `Location` header. |
| `PUT /api/v1/events/{id}` | **Write keys only.** Replace an event. `calendar_id`, `title`, `start` and `end` are required, and fields you leave out are cleared. Changing `calendar_id` moves the event. |
| `PATCH /api/v1/events/{id}` | **Write keys only.** Change only the fields you send. Moving `start` alone keeps the duration. |
| `DELETE /api/v1/events/{id}` | **Write keys only.** Delete an event. Returns `204`. |

Write request body:

```json
{
  "calendar_id": 3,
  "title": "Team sync",
  "description": "optional",
  "location": "optional",
  "all_day": false,
  "start": "2026-05-01T10:00:00+02:00",
  "end": "2026-05-01T11:00:00+02:00",
  "timezone": "Europe/Berlin"
}
```

- **Timed events:** `start` and `end` are RFC 3339 timestamps, and `end` must
  not be before `start`. `timezone` is an optional IANA zone. The event is
  stored in that zone, with a `TZID` and a matching `VTIMEZONE`. If you omit
  it (or send `""`), the event uses the calendar time zone. Send `"UTC"` to
  store it in UTC. `PATCH` keeps an event's existing zone unless you send a
  new one.
- **All-day events** (`"all_day": true`): `start` and `end` are `YYYY-MM-DD`
  dates, and `end` is exclusive. If you leave out `end`, it defaults to the day
  after `start`. `timezone` must be omitted. On `PATCH`, switching `all_day`
  requires `start` (and `end`, when switching to a timed event).
- `title` is required (at most 500 characters).
- Events must overlap BeaconCal's sync window (`BEACONCAL_SYNC_PAST_DAYS` /
  `BEACONCAL_SYNC_FUTURE_DAYS`).
- Only single, non-recurring events can be written. Recurring series and their
  occurrences return `409 recurring_event`; edit those in a calendar app.

Errors:

- `400`: invalid body or fields. The message names the problem.
- `401`: the key is missing, malformed, unknown or revoked.
- `403 read_only_key`: a write with a read-only key.
- `403 forbidden`: the request names a calendar, or an event in a calendar,
  that this key was not granted. This includes moving an event into such a
  calendar, and calendars that are disabled or missing on the server.
- `404`: the event does not exist (checked before the calendar grant).
- `405`: writes to anything other than the endpoints above, such as
  `POST /api/v1/calendars`.
- `409`: a recurring event, or a conflicting change on the CalDAV server.
- `502` / `504`: the CalDAV server refused the change (for example, a read-only
  share) or did not answer. The error message gives the details, and nothing
  changes in BeaconCal.
- CORS is open (`*`). Keys travel in headers, never cookies.

#### How writes reach CalDAV

The CalDAV server stays the source of truth:

1. BeaconCal takes a per-calendar lock, which background syncs share, so a
   sync can never overwrite a write that is in progress.
2. For updates and deletes, it downloads the event's current object with its
   ETag. A change made in another app since the last sync is therefore never
   overwritten blindly. Properties BeaconCal does not manage (alarms,
   attendees, categories…) are kept, and `SEQUENCE` is increased.
3. It writes with `If-Match: <etag>`, or with `If-None-Match: *` when creating.
   A `412` from the server becomes `409 conflict`.
4. It reads the event back from the server to confirm it was really stored.
   Only then does BeaconCal update its local copy, from the server's version. If the server refuses, nothing
   changes locally. Moving an event between calendars creates the new object,
   then deletes the old one, and rolls back the create if the delete fails.

Event `id`s stay the same across syncs and when an event moves between
calendars.

Other calendar apps (eM Client, Thunderbird, phones…) pick up the change the
next time they sync with the CalDAV server. Most sync every few minutes, and
you can usually force a sync by hand.

**Troubleshooting writes.** Every write is logged, e.g.
`event created on CalDAV server calendar=Work path=/…/abc.ics`, so you can see
where it went. BeaconCal returns `502` when:

- the server redirects the write (the error names the target address). Set
  that address as the server URL, because BeaconCal does not follow redirects
  for writes.
- the server reports success but the event cannot be read back (often a proxy
  in front of the CalDAV server, or an account with read-only access).

Event fields: `id`, `calendar_id`, `uid`, `title`, `description`, `location`,
`start`, `end` (RFC 3339 in the calendar time zone, with its UTC offset, e.g.
`2026-12-12T08:00:00-06:00`; end exclusive), `all_day`, `start_date` and
`end_date` (calendar dates for all-day events, whose `start`/`end` are midnight
in the calendar time zone), `timezone` (the event's own zone), and
`is_recurring_instance`. Events responses also carry a top-level `timezone`:
the calendar time zone the times are given in. Recurring events are expanded into individual
occurrences, honouring `RRULE`, `RDATE`, `EXDATE`, `RECURRENCE-ID` overrides and
cancellations.

### Time zone

One calendar time zone applies to all events. Set it in **Settings → Time
Zone** (`GET` / `PUT /api/admin/timezone` with `{"timezone": "America/Chicago"}`;
send `""` to fall back to `BEACONCAL_TIMEZONE`). It is used to:

- **Show times on the web calendar.** Every visitor sees the calendar zone,
  whatever zone their device is in, and the toolbar says which zone that is
  when it differs from theirs.
- **Store events written through the API without a `timezone`.** Calendar apps
  such as eM Client then show them in this zone instead of UTC.
- **Interpret "floating" times** (times without a zone) and unknown `TZID`s
  during sync. Changing the zone starts a sync, so these are recomputed.
- **Give API times in the calendar zone.** Event `start`/`end` (and the events
  response's `start`/`end` range) are RFC 3339 timestamps with the calendar
  zone's offset, for example `2026-12-12T08:00:00-06:00` rather than
  `2026-12-12T14:00:00Z`. It is the same instant, so any RFC 3339 parser reads
  it correctly. Compare times as instants, not as strings.

Events that already have a time zone keep it. They happen at the same moment,
and are only shown in the calendar zone. All-day events are dates and are not
affected.

`GET /api/calendars`, `GET /api/v1/calendars` and the events responses include
the calendar `timezone`. Each event still reports its own `timezone`. Query
parameters accept any offset (or `Z`). A `YYYY-MM-DD` date means midnight in
the calendar time zone, and so does the default start ("today").

### Public frontend API

`GET /api/calendars` and `GET /api/events` (same query parameters) return only
calendars that are **enabled and shown on the frontend**. Asking for any other
`calendar_id` returns `404`.

### Visitor password

When an admin turns on **Require Visitor Password**, `/api/calendars` and
`/api/events` return `401` (`code: visitor_password_required`) unless the
request has a visitor session or a signed-in admin session. The web app then
shows a **Visitor Access** prompt. It is off by default.

| Endpoint | Description |
| --- | --- |
| `GET /api/view-access/status` | `{"password_required", "authenticated", "via"}`, where `via` is `open`, `visitor`, `admin` or `""` (locked). |
| `POST /api/view-access/login` | `{"password"}`. Sets an HttpOnly visitor cookie. A wrong password gets `401 Incorrect visitor password.`, and after five wrong tries from the same IP within 15 minutes, `429`. |
| `POST /api/view-access/logout` | Clears the visitor cookie ("Lock calendar"). |

- The password must be 8–12 characters, counted as Unicode characters. It is stored only as a bcrypt hash.
- Visitor sessions are signed tokens tied to a password version. The version goes up whenever the password is changed or removed, or protection is turned off, which ends every existing visitor session.
- The visitor password is independent of admin sign-in and has no effect on `/api/v1`: API keys keep working, and a visitor session grants no API access.

### Admin API (`/api/admin`)

`POST /api/admin/login` (`{"username","password"}`) sets an HttpOnly,
`SameSite=Strict` session cookie scoped to `/api`. That scope also lets a
signed-in admin preview a password-protected calendar. Every other `/api/admin/*` request without a
valid session gets `401`.

| Endpoint | Description |
| --- | --- |
| `POST /api/admin/logout`, `GET /api/admin/session` | End or inspect the session. |
| `GET` / `PUT /api/admin/caldav` | Read or save the CalDAV settings. The password is never returned (`has_password` only). Omit `password` to keep the saved one. |
| `POST /api/admin/caldav/test-sync` | Discover calendars and sync now. Returns a result with an actionable message (auth failure, timeout, DNS, TLS, no calendars…). |
| `GET /api/admin/calendars`, `PATCH /api/admin/calendars` (bulk) and `PATCH /api/admin/calendars/{id}` | List calendars, or set `is_visible_on_frontend` and `enabled`. |
| `GET` / `POST /api/admin/api-keys` | List keys with their granted calendars and `access_mode`, or create a key (`{"name", "calendar_ids", "access_mode"?}`, where `access_mode` is `"read"` (the default) or `"write"`). The plaintext `key` appears **only** in the creation response. |
| `GET` / `PUT /api/admin/timezone` | Read the calendar time zone (`timezone` is the chosen zone or `""`, `effective` is the zone in use, `default` is `BEACONCAL_TIMEZONE`), or set it with `{"timezone"}`. An invalid IANA name gets `400`. |
| `GET` / `PUT /api/admin/view-access` | Read the visitor password settings (`enabled`, `password_set`, `password_length`; never the password or hash), or update them with `{"enabled", "password"?, "clear_password"?}`. Leave `password` out to keep the current one. You can't turn protection on until a password has been set. |
| `GET` / `PATCH` / `DELETE /api/admin/api-keys/{id}` | Inspect a key, change its `name`, `calendar_ids` or `access_mode` (the secret stays the same), or revoke it. |

## Security notes

- Admin passwords use bcrypt (cost 12). Failed logins are throttled: five per
  IP and username, or twenty per IP, within 15 minutes, then `429`. Unknown
  usernames still run a bcrypt comparison, so response timing does not reveal
  which accounts exist.
- Admin sessions are random 256-bit tokens. Only their HMAC is stored.
  State-changing admin requests must come from the same origin.
- API keys (`bcal_` plus 256 random bits) are stored only as an
  HMAC-SHA256 hash plus a short display prefix. Keys created by earlier
  versions start with `bcal_ro_` and keep working. The prefix says nothing
  about permissions: a key's `access_mode` is stored on the server.
- The CalDAV password is encrypted with AES-256-GCM, using a key derived (HKDF)
  from `BEACONCAL_ENCRYPTION_KEY`.
- BeaconCal writes to the CalDAV server only for `/api/v1` requests made with
  a write key. Visitors, visitor-password sessions and admin sessions cannot
  write events. Use a CalDAV account with read-only access if you never want
  writes.

## Calendar lifecycle

- **Discovered**: the calendar is enabled and hidden from the frontend.
- **Disabled** by an admin: it is not synced, and is hidden from every API. Its
  API key grants are kept.
- **Removed on the server**: it is marked *missing* and its events are dropped.
  It is hidden from every API but keeps its grants, and the admin panel shows it
  as "Missing on server". If it reappears, it is restored automatically.
- **Empty listing** from the server: reported as a warning. Nothing is marked
  missing, because this usually means a wrong URL rather than every calendar
  being deleted.

## Development

Requirements: Go 1.26+ and Node 22.12+.

Run the API on `:8081`:

```bash
BEACONCAL_ENCRYPTION_KEY=$(openssl rand -base64 32) BEACONCAL_ADMIN_USERNAME=admin BEACONCAL_ADMIN_PASSWORD=change-me-please make dev-backend
```

In a second terminal, run Vite on `:5173`, which proxies `/api` to the backend:

```bash
make dev-web
```

Run the Go tests (including end-to-end tests against an in-memory CalDAV server) and the frontend typecheck and tests:

```bash
make test
```

Build a single binary with the frontend embedded:

```bash
make build
```

### Layout

The layout is modelled on [usememos/memos](https://github.com/usememos/memos).

```
bin/beaconcal/          entrypoint (also `beaconcal healthcheck` for Docker)
internal/profile/       env configuration
internal/secret/        AES-GCM, bcrypt, API key / token generation and hashing
store/                  SQLite store + embedded migrations (store/migration/sqlite)
plugin/caldav/          CalDAV client (sync + ETag-guarded writes), recurrence expansion, test server
server/syncer/          periodic + on-demand sync, event write-back (per-calendar locks)
server/router/api/      admin, public and /api/v1 handlers
server/router/frontend/ embedded SPA
web/                    React + TypeScript + Vite frontend
```

## Limitations

- One CalDAV account per instance. The schema allows more.
- Events are synced within a rolling window (see `BEACONCAL_SYNC_*_DAYS`).
- One admin role. More admins can only be added directly in the database for now.
- API writes cover single events only. Recurring series and occurrences are
  read-only through the API, and so are fields other than title, description,
  location, start, end and time zone (attendees, alarms and the like are kept
  as they are).
- The admin web UI does not edit events; writes happen through `/api/v1` with a
  write key.
