import type {
  AdminCalendar,
  AdminSession,
  ApiKey,
  ApiKeyAccessMode,
  CalDAVConfig,
  CalDAVConfigUpdate,
  CalendarSummary,
  CreateApiKeyResponse,
  EventsResponse,
  TestSyncResponse,
  ViewAccessStatus,
  ViewAccessUpdate,
  AdminViewAccess,
  TimezoneSetting,
} from "../types";

/** An error response from the BeaconCal API. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

export function isUnauthorized(err: unknown): boolean {
  return err instanceof ApiError && err.status === 401;
}

export function errorMessage(err: unknown): string {
  if (err instanceof Error) return err.message;
  return String(err);
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const init: RequestInit = { method, credentials: "same-origin", headers: {} };
  if (body !== undefined) {
    init.body = JSON.stringify(body);
    (init.headers as Record<string, string>)["Content-Type"] = "application/json";
  }
  let res: Response;
  try {
    res = await fetch(path, init);
  } catch {
    throw new ApiError(0, "network", "Could not reach the BeaconCal server.");
  }
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  let data: unknown = undefined;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = undefined;
    }
  }
  if (!res.ok) {
    const e = (data as { error?: { code?: string; message?: string } } | undefined)?.error;
    throw new ApiError(res.status, e?.code ?? "http_error", e?.message ?? `Request failed (HTTP ${res.status})`);
  }
  return data as T;
}

/** Whether err means the calendar is locked behind the visitor password. */
export function isVisitorLocked(err: unknown): boolean {
  return err instanceof ApiError && err.status === 401 && err.code === "visitor_password_required";
}

// ---- Visitor access (frontend calendar password) ----

export const viewAccessApi = {
  status: () => request<ViewAccessStatus>("GET", "/api/view-access/status"),
  login: (password: string) => request<ViewAccessStatus>("POST", "/api/view-access/login", { password }),
  logout: () => request<void>("POST", "/api/view-access/logout"),
};

// ---- Public frontend API ----

export const publicApi = {
  /** Published calendars and the calendar time zone (IANA name) to show times in. */
  calendars: () => request<{ calendars: CalendarSummary[]; timezone?: string }>("GET", "/api/calendars"),
  events: (start: Date, end: Date) =>
    request<EventsResponse>(
      "GET",
      `/api/events?start=${encodeURIComponent(start.toISOString())}&end=${encodeURIComponent(end.toISOString())}&limit=5000`,
    ),
};

// ---- Admin API ----

export const adminApi = {
  login: (username: string, password: string) =>
    request<AdminSession>("POST", "/api/admin/login", { username, password }),
  logout: () => request<void>("POST", "/api/admin/logout"),
  session: () => request<AdminSession>("GET", "/api/admin/session"),

  getCalDAV: () => request<CalDAVConfig>("GET", "/api/admin/caldav"),
  saveCalDAV: (cfg: CalDAVConfigUpdate) => request<CalDAVConfig>("PUT", "/api/admin/caldav", cfg),
  testSync: () => request<TestSyncResponse>("POST", "/api/admin/caldav/test-sync"),

  calendars: () => request<{ calendars: AdminCalendar[] }>("GET", "/api/admin/calendars").then((r) => r.calendars),
  updateCalendar: (id: number, patch: { is_visible_on_frontend?: boolean; enabled?: boolean }) =>
    request<AdminCalendar>("PATCH", `/api/admin/calendars/${id}`, patch),

  apiKeys: () => request<{ api_keys: ApiKey[] }>("GET", "/api/admin/api-keys").then((r) => r.api_keys),
  apiKey: (id: number) => request<ApiKey>("GET", `/api/admin/api-keys/${id}`),
  createApiKey: (name: string, calendarIds: number[], accessMode: ApiKeyAccessMode = "read") =>
    request<CreateApiKeyResponse>("POST", "/api/admin/api-keys", { name, calendar_ids: calendarIds, access_mode: accessMode }),
  updateApiKey: (id: number, patch: { name?: string; calendar_ids?: number[]; access_mode?: ApiKeyAccessMode }) =>
    request<ApiKey>("PATCH", `/api/admin/api-keys/${id}`, patch),
  revokeApiKey: (id: number) => request<ApiKey>("DELETE", `/api/admin/api-keys/${id}`),

  getTimezone: () => request<TimezoneSetting>("GET", "/api/admin/timezone"),
  saveTimezone: (timezone: string) => request<TimezoneSetting>("PUT", "/api/admin/timezone", { timezone }),
  getViewAccess: () => request<AdminViewAccess>("GET", "/api/admin/view-access"),
  saveViewAccess: (update: ViewAccessUpdate) => request<AdminViewAccess>("PUT", "/api/admin/view-access", update),
};
