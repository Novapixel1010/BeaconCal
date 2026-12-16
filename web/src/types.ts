// Types mirroring BeaconCal's JSON API (see server/router/api/dto.go).

export interface CalendarSummary {
  id: number;
  name: string;
  color: string;
}

export interface CalendarEvent {
  id: number;
  calendar_id: number;
  uid: string;
  title: string;
  description: string;
  location: string;
  /** RFC 3339 UTC timestamp. */
  start: string;
  /** RFC 3339 UTC timestamp (exclusive). */
  end: string;
  all_day: boolean;
  /** YYYY-MM-DD, only for all-day events. */
  start_date?: string;
  /** YYYY-MM-DD (exclusive), only for all-day events. */
  end_date?: string;
  timezone: string;
  is_recurring_instance: boolean;
}

export interface EventsResponse {
  start: string;
  end: string;
  events: CalendarEvent[];
  truncated: boolean;
}

export interface AdminSession {
  authenticated: boolean;
  username: string;
  expires_at: string;
}

export type SyncStatus = "never" | "ok" | "warning" | "error";

export interface CalDAVConfig {
  configured: boolean;
  server_url: string;
  username: string;
  has_password: boolean;
  sync_interval_seconds: number;
  last_synced_at: string | null;
  last_sync_status: SyncStatus;
  last_sync_error: string;
}

export interface CalDAVConfigUpdate {
  server_url: string;
  username: string;
  /** Omit or leave empty to keep the stored password. */
  password?: string;
  sync_interval_seconds: number;
}

export type CalendarStatus = "active" | "disabled" | "missing";

export interface AdminCalendar {
  id: number;
  external_id: string;
  name: string;
  color: string;
  is_visible_on_frontend: boolean;
  enabled: boolean;
  status: CalendarStatus;
  missing_since: string | null;
  sync_error: string;
  updated_at: string;
}

export interface CalendarError {
  calendar_id: number;
  name: string;
  message: string;
}

export interface SyncResult {
  status: Exclude<SyncStatus, "never">;
  message: string;
  calendars_found: number;
  events_synced: number;
  calendar_errors: CalendarError[];
  finished_at: string;
}

export interface TestSyncResponse {
  result: SyncResult;
  config: CalDAVConfig;
  calendars: AdminCalendar[];
}

export interface ApiKeyCalendar {
  id: number;
  name: string;
  color: string;
  status: CalendarStatus;
  is_visible_on_frontend: boolean;
}

/** "read": list calendars and read events. "write": also create, update and delete events. */
export type ApiKeyAccessMode = "read" | "write";

export interface ApiKey {
  id: number;
  name: string;
  key_prefix: string;
  status: "active" | "revoked";
  access_mode: ApiKeyAccessMode;
  created_at: string;
  last_used_at: string | null;
  revoked_at: string | null;
  calendar_ids: number[];
  calendars: ApiKeyCalendar[];
}

export interface CreateApiKeyResponse {
  api_key: ApiKey;
  /** Plaintext key, returned only once. */
  key: string;
}

/** Public view gate status from GET /api/view-access/status. */
export interface ViewAccessStatus {
  password_required: boolean;
  /** Whether this browser may view the calendar right now. */
  authenticated: boolean;
  /** How access is granted: open, visitor session, admin preview, or "" when locked. */
  via: "open" | "visitor" | "admin" | "";
}

/** Visitor password settings as seen by admins (never includes the password or hash). */
export interface AdminViewAccess {
  enabled: boolean;
  password_set: boolean;
  password_length: number;
  updated_at: string;
}

export interface ViewAccessUpdate {
  enabled: boolean;
  /** Omit to keep the current password. */
  password?: string;
  clear_password?: boolean;
}

/** Calendar time zone setting from GET /api/admin/timezone. */
export interface TimezoneSetting {
  /** Zone chosen by an admin, or "" to use the server default. */
  timezone: string;
  /** Zone in use. */
  effective: string;
  /** Server default (BEACONCAL_TIMEZONE). */
  default: string;
}
