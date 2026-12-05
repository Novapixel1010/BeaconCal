import { vi } from "vitest";

type Handler = (body: unknown, url: URL) => { status?: number; body?: unknown };

/** Installs a fetch mock routing "METHOD /path" keys to handlers. */
export function mockApi(routes: Record<string, Handler>) {
  const calls: { method: string; path: string; body: unknown }[] = [];
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), "http://localhost");
    const method = (init?.method ?? "GET").toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, path: url.pathname, body });
    const handler = routes[`${method} ${url.pathname}`];
    const res = handler ? handler(body, url) : { status: 404, body: { error: { code: "not_found", message: "not found" } } };
    const status = res.status ?? 200;
    return new Response(status === 204 ? null : JSON.stringify(res.body ?? {}), {
      status,
      headers: { "Content-Type": "application/json" },
    });
  });
  vi.stubGlobal("fetch", fetchMock);
  return { calls, fetchMock };
}

export const unauthorized = { status: 401, body: { error: { code: "unauthenticated", message: "admin sign-in required" } } };
