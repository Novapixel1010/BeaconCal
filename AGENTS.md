# AGENTS.md: working on BeaconCal

This file is the hand-off for anyone, human or AI agent, who adds to BeaconCal
later. It covers what the project is, how it is put together, the decisions
behind it, and how to check a change. The user-facing documentation is
`README.md`. Keep both files up to date when behaviour changes.

## What BeaconCal is

BeaconCal is a bridge between a CalDAV calendar (Nextcloud, Radicale, Baïkal,
Fastmail…) and other services. It syncs calendars from one CalDAV account into
SQLite and offers:

- a **web calendar** (month view) showing the calendars an admin publishes,
  optionally behind a shared **visitor password**;
- an **external JSON API** (`/api/v1`) for integrations, using **API keys**
  scoped to chosen calendars. Keys are **read-only by default**. A key with
  write access can create, update and delete single events, which BeaconCal
  writes back to CalDAV;
- an **admin panel**, opened from the Settings button at the bottom right,
  for CalDAV settings, calendar visibility, the calendar time zone, the
  visitor password and API keys.

## Stack

- **Backend:** Go 1.26, standard library `net/http` (method patterns on
  `ServeMux`), SQLite through `modernc.org/sqlite` (pure Go, no cgo),
  `emersion/go-webdav` + `go-ical` for CalDAV, `teambition/rrule-go` for
  recurrence, `golang.org/x/crypto/bcrypt`.
- **Frontend:** React 19, TypeScript 7 (`tsc -p .`), Vite 8, Vitest 5 + jsdom +
  Testing Library. Plain CSS with variables in `web/src/styles.css`, and no UI
  library.
- **Packaging:** a multi-stage `Dockerfile` (node, then golang, then distroless
  nonroot). The built SPA is embedded into the Go binary. `beaconcal
  healthcheck` is the container health check, because the runtime image has no
  shell or curl.

## Layout

```
bin/beaconcal/main.go       entrypoint, `healthcheck` subcommand, embeds time/tzdata
internal/profile/           env config (BEACONCAL_*), validated at startup
internal/secret/            Keyring (AES-GCM + HMAC from BEACONCAL_ENCRYPTION_KEY),
                            bcrypt, API key/token generation, visitor session tokens
store/                      all SQL. One file per area (admin, caldav, calendar,
                            event, apikey, view_access, settings)
store/migration/sqlite/     NNNN_name.sql, embedded and applied in order at startup
plugin/caldav/              CalDAV client: discovery, fetch, recurrence expansion
                            (expand.go), iCalendar building (build.go), ETag-guarded
                            object writes (write.go)
plugin/caldav/caldavtest/   in-memory CalDAV server for tests (writable, can
                            simulate read-only, redirects, dropped writes, delays)
server/server.go            wires store + syncer + routers, request logging
server/syncer/              periodic/on-demand sync (syncer.go), event write-back
                            (write.go), per-calendar locks, calendar time zone
server/router/api/          HTTP handlers: api.go (routes + JSON helpers), auth.go
                            (admin sessions, CSRF, login limiter), admin.go,
                            read.go (public + /api/v1 reads, v1 dispatcher),
                            write.go (/api/v1 event writes), view_access.go,
                            timezone.go, dto.go (response shapes)
server/router/frontend/     serves the embedded SPA (dist/ is a build output)
server/*_test.go            end-to-end HTTP tests against caldavtest
web/src/                    React app: App.tsx, api/client.ts, types.ts,
                            lib/dates.ts (time zone aware), components/,
                            components/admin/ (one *Section.tsx per admin tab)
```

## Commands

```bash
make test            # go vet + go test, then frontend typecheck + vitest
go test -race ./...  # takes ~3 min (server tests); run before committing Go changes
cd web && npm ci && npm run typecheck && npm test && npm run build
make build           # build the SPA, copy it into server/router/frontend/dist, build ./beaconcal
docker compose up --build -d   # needs .env (copy .env.example)
```

To run it locally without Docker, run `make web`, then:

```bash
BEACONCAL_ENCRYPTION_KEY=$(openssl rand -base64 32) BEACONCAL_ADMIN_PASSWORD=correct-horse-battery go run ./bin/beaconcal
```

The app is then at http://localhost:8081. For frontend work, run `make
dev-backend` and `make dev-web` (Vite proxies `/api` to :8081).

As a CalDAV server for manual testing, you can serve `caldavtest` on a fixed
port. Write a small `//go:build ignore` main that calls `caldavtest.New(user,
pass)`, adds calendars and ICS data, then calls `http.ListenAndServe` with
`s.Config.Handler`.

## How things work (and why)

### Data model
- Tables: `admin_users`, `admin_sessions`, `caldav_configs`, `calendars`,
  `events`, `api_keys`, `api_key_calendars`, `calendar_view_access` (single
  row), `app_settings` (single row: the calendar time zone),
  `schema_migrations`.
- **Migrations:** add `store/migration/sqlite/NNNN_description.sql` with the
  next number. Never edit a migration that has shipped. Each file runs in a
  transaction and is recorded in `schema_migrations`. Use `ALTER TABLE … ADD
  COLUMN … DEFAULT` so existing rows stay valid.
- **Events** are expanded occurrences, so a recurring series becomes many
  rows. They are matched across syncs by `(calendar_id, external_uid,
  instance_key)`, so **event IDs are stable** (`instance_key` is `""` for
  single events). Each row also stores `object_path` and `etag` of its CalDAV
  object.

### Sync
- `syncer.Run` runs on an interval, and `SyncNow` or `Trigger` run it on
  demand. It discovers calendars, marks the missing ones, then fetches and
  expands every enabled calendar inside a rolling window
  (`BEACONCAL_SYNC_PAST_DAYS` / `BEACONCAL_SYNC_FUTURE_DAYS`, see `Window()`).
- CalDAV errors are classified into `caldav.Error{Kind, Message}` with messages
  an admin can act on (auth, timeout, DNS, TLS…). Keep messages specific.

### Auth and secrets
- **Admin:** a bcrypt password and a random session token, of which only its
  HMAC is stored. The `beaconcal_session` cookie is HttpOnly, SameSite=Strict
  and has Path `/api`, so an admin can also preview a password-protected
  calendar. State-changing admin requests must pass `sameOrigin`, and logins
  are throttled.
- **Visitor password** (8–12 Unicode characters): stored as bcrypt. The
  `beaconcal_visitor` cookie holds a stateless signed token
  `v<version>.<exp>.<mac>`. Raising the version (on password change or removal,
  or turning protection off) ends every visitor session. It only gates
  `/api/calendars` and `/api/events`, never `/api/v1`.
- **API keys:** `bcal_` plus 256 random bits, stored as an HMAC with a display
  prefix. Legacy `bcal_ro_` keys are still valid; the prefix carries no
  meaning. Keys are sent as `Authorization: Bearer` or `X-API-Key`, never as
  cookies, which is why CORS is `*` on `/api/v1`.
- The CalDAV password is encrypted with AES-256-GCM. **Never return secrets
  from any API** (only `has_password`, `password_set`…). Never log headers or
  query strings.

### API key permissions and writes
- `api_keys.access_mode` is `read` (the default) or `write`, and covers **all**
  of the key's granted calendars. There are no per-calendar permissions.
  Calendars that are disabled or missing on the server are not readable or
  writable, even when granted.
- In `/api/v1`, checks run in this order: unsupported method or path gets
  `405`; then authentication (`401`); then a read-only key gets `403
  read_only_key`; then a missing event gets `404`; then a calendar the key was
  not granted gets `403 forbidden` (for both the event's calendar and a
  destination calendar when moving); then invalid input gets `400`; then a
  recurring event gets `409`.
- **Write-back (`server/syncer/write.go`), with CalDAV as the source of truth:**
  1. Take the per-calendar lock (`lockCalendars`), which sync shares.
  2. Re-read the object with its ETag, keeping properties BeaconCal does not
     manage.
  3. Write with `PUT` using `If-Match` (or `If-None-Match: *` when creating).
  4. **Read the object back** (`VerifyObject`) to confirm it was stored.
  5. Only then update the local rows.
  If any step fails, nothing changes locally, and the API returns `409`,
  `502` or `504` with a clear message.
- Writes **do not follow redirects**: Go would turn a `PUT` into a `GET`
  and drop the event without any error. A redirect is reported as `502`
  naming the target address.
- Only single, non-recurring events can be written. Writes cover title,
  description, location, start, end, all_day and timezone.

### Time zone
- There is one calendar time zone: `app_settings.timezone`, or
  `BEACONCAL_TIMEZONE` when that is empty. Read it with
  `syncer.Location(ctx)`. It is used for:
  - floating iCalendar times;
  - API writes that send no `timezone` (sending `"UTC"` opts out);
  - API responses: `start`/`end` use RFC 3339 with the calendar zone's offset,
    and all-day events are midnight in that zone;
  - `YYYY-MM-DD` query parameters;
  - the web calendar, which shows times in that zone for every visitor.
- In stored rows, `start_at`/`end_at` are UTC instants. All-day events are
  stored as midnight UTC of their date, and `start_date`/`end_date` in the API
  come from that. Convert to the calendar zone only at the edges: the DTOs in
  `dto.go` and the frontend `lib/dates.ts`.
- Frontend: never compare `start` strings, because offsets differ; use
  `Date.parse`. The month grid uses plain local `Date`s as calendar-date
  labels, and events are mapped onto them with `zonedDateKey(instant, tz)`.

## Conventions

- **Errors:** always JSON `{"error":{"code","message"}}`, written with
  `writeError`. Messages should say what to do next.
- **Request bodies:** decode with `decodeJSON`, which requires
  `application/json`, rejects unknown fields and limits the size.
- **New admin endpoints** go on the `admin` mux in `api.go`, where
  authentication and `Cache-Control: no-store` come from the wrapper. **New
  `/api/v1` endpoints** must be added to the routes in `v1Handler`, and to
  `v1Allow` if they use methods other than `GET`.
- **Response shapes** live in `dto.go`. Additive changes are fine. Changing a
  field's meaning or format affects integrations, so call it out in the README.
- **Frontend:**
  - Add an admin tab by creating `components/admin/XSection.tsx`, then
    registering it in `TABS` and the switch in `AdminPanel.tsx`.
  - API calls go in `api/client.ts`, and types in `types.ts`, matching the Go
    DTOs.
  - Run admin calls through `ctx.run(...)`, which handles an expired session,
    and call `ctx.onDataChanged()` after a change that affects the public
    calendar.
  - Reuse the existing CSS classes (`section`, `section-intro`, `form`, `hint`,
    `banner banner-warning`, `badge badge-*`, `sync-status`, `form-success`,
    `form-error`).
- **Tests:**
  - Backend behaviour is tested end to end in `server/*_test.go`, using
    `newEnv`, `setupWrite`, `e.do(...)`, `expect(...)`, `e.newKey(mode,
    ids...)` and `e.dav` (caldavtest).
  - Pure logic gets unit tests next to it (`plugin/caldav/*_test.go`,
    `internal/*`).
  - Frontend components use Vitest with `test/mockApi.ts`, which records calls.
  - Every new rule should have a test for both the allowed and the refused
    case.
- **Docs:** update `README.md` (user-facing: API, config, security notes,
  limitations) and this file (architecture and conventions) in the same
  change.
- Keep `.env.example` and the configuration table in the README in step with
  `internal/profile`.

## Before you commit

1. `gofmt -l .` prints nothing, and `go vet ./...` and `go test -race ./...`
   pass.
2. `cd web && npm run typecheck && npm test && npm run build` pass.
3. For UI changes, run the app and look at it. The Playwright route works well:
   drive the admin panel against a caldavtest server and take screenshots.
4. Never commit `.env`, `data/`, the `beaconcal` binary or
   `server/router/frontend/dist/*` (all gitignored).

## Known limitations and ideas for later

- One CalDAV account per instance; the schema has room for more.
- One admin role. Adding admins currently means editing the database.
- API writes cannot edit recurring events or their occurrences, attendees or
  alarms.
- The admin UI has no event editor; writes happen only through `/api/v1`.
- Only events inside the sync window are stored, readable or writable.
