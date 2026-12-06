# BeaconCal

A view-only calendar with an API. BeaconCal syncs calendars from a CalDAV
server, publishes the ones you choose on a read-only web calendar, and serves
any calendar, including ones hidden from the web view, to integrations through
scoped, read-only API keys.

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
3. **Visitor Access** (optional): require an 8–12 character password to view the calendar, e.g. for a chess club or family schedule.
4. **API Keys**: create a key, choose which calendars it may read, and copy the key. It is shown only once.

## Configuration

All configuration is via environment variables.

| Variable | Default | Description |
| --- | --- | --- |
| `BEACONCAL_ENCRYPTION_KEY` | **required** | 32 bytes, base64 or hex. Encrypts the CalDAV password (AES-256-GCM) and keys the API key hashes (HMAC-SHA256). The server refuses to start if it is missing or invalid. Changing it invalidates existing API keys and the saved CalDAV password. |
| `BEACONCAL_ADMIN_USERNAME` / `BEACONCAL_ADMIN_PASSWORD` | – | Create the first admin account when none exists. Ignored afterwards. The password must be 12+ characters. |
| `BEACONCAL_ADDR` | `:8081` | Listen address. |
| `BEACONCAL_DATA_DIR` | `./data` (`/var/opt/beaconcal` in Docker) | Directory for the SQLite database. |
| `BEACONCAL_DB_PATH` | `$DATA_DIR/beaconcal.db` | Database file. |
| `BEACONCAL_TIMEZONE` | `UTC` | IANA zone used for "floating" iCalendar times and unknown `TZID`s. |
| `BEACONCAL_SESSION_TTL` | `168h` | Admin session lifetime. |
| `BEACONCAL_CALDAV_TIMEOUT` | `30s` | Per-request CalDAV timeout. |
| `BEACONCAL_SYNC_PAST_DAYS` / `BEACONCAL_SYNC_FUTURE_DAYS` | `90` / `365` | Window of events synced and recurring-event expansion. |
| `BEACONCAL_LOG_LEVEL` | `info` | `debug` logs every request (paths only, never headers or query strings). |

Put BeaconCal behind a TLS-terminating reverse proxy in production. The session
cookie gets the `Secure` flag when the request arrives over HTTPS or with
`X-Forwarded-Proto: https`.

## API

All responses are JSON. Errors look like `{"error": {"code": "...", "message": "..."}}`.

### External read-only API (`/api/v1`)

Authenticate with `Authorization: Bearer <key>` or `X-API-Key: <key>`.

```bash
curl -H "Authorization: Bearer bcal_ro_..." "https://cal.example.com/api/v1/calendars"
```

```bash
curl -H "Authorization: Bearer bcal_ro_..." "https://cal.example.com/api/v1/events?start=2026-01-01&end=2026-02-01&calendar_id=3"
```

| Endpoint | Description |
| --- | --- |
| `GET /api/v1/calendars` | Calendars granted to this key. Frontend visibility does not matter. Disabled calendars, and calendars removed from the CalDAV server, are left out. |
| `GET /api/v1/events` | Events from the key's calendars. Query: `start`, `end` (RFC 3339 or `YYYY-MM-DD`, at most 366 days apart; defaults to today plus 31 days), `calendar_id` (repeatable or comma-separated), `limit` (1–5000, default 2000; `truncated: true` when more matched). |

- `401`: the key is missing, malformed, unknown or revoked.
- `403`: `calendar_id` names a calendar this key cannot read.
- `405`: any `POST`, `PUT`, `PATCH` or `DELETE`. The API is strictly read-only.
- CORS is open (`*`). Keys travel in headers, never cookies.

Event fields: `id`, `calendar_id`, `uid`, `title`, `description`, `location`,
`start`, `end` (RFC 3339 UTC, end exclusive), `all_day`, `start_date` and
`end_date` (calendar dates for all-day events), `timezone`, and
`is_recurring_instance`. Recurring events are expanded into individual
occurrences, honouring `RRULE`, `RDATE`, `EXDATE`, `RECURRENCE-ID` overrides and
cancellations.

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
| `GET` / `POST /api/admin/api-keys` | List keys with their granted calendars, or create a key (`{"name","calendar_ids"}`). The plaintext `key` appears **only** in the creation response. |
| `GET` / `PUT /api/admin/view-access` | Read the visitor password settings (`enabled`, `password_set`, `password_length`; never the password or hash), or update them with `{"enabled", "password"?, "clear_password"?}`. Leave `password` out to keep the current one. You can't turn protection on until a password has been set. |
| `GET` / `PATCH` / `DELETE /api/admin/api-keys/{id}` | Inspect a key's calendars, change its name or `calendar_ids` (the key stays the same), or revoke it. |

## Security notes

- Admin passwords use bcrypt (cost 12). Failed logins are throttled: five per
  IP and username, or twenty per IP, within 15 minutes, then `429`. Unknown
  usernames still run a bcrypt comparison, so response timing does not reveal
  which accounts exist.
- Admin sessions are random 256-bit tokens. Only their HMAC is stored.
  State-changing admin requests must come from the same origin.
- API keys (`bcal_ro_` plus 256 random bits) are stored only as an
  HMAC-SHA256 hash plus a short display prefix.
- The CalDAV password is encrypted with AES-256-GCM, using a key derived (HKDF)
  from `BEACONCAL_ENCRYPTION_KEY`.
- BeaconCal never writes to the CalDAV server.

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
plugin/caldav/          read-only CalDAV client, recurrence expansion, test server
server/syncer/          periodic + on-demand sync
server/router/api/      admin, public and /api/v1 handlers
server/router/frontend/ embedded SPA
web/                    React + TypeScript + Vite frontend
```

## Limitations

- One CalDAV account per instance. The schema allows more.
- Events are synced within a rolling window (see `BEACONCAL_SYNC_*_DAYS`).
- One admin role. More admins can only be added directly in the database for now.
