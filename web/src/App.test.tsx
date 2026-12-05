import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";
import { mockApi, unauthorized } from "./test/mockApi";
import type { AdminCalendar } from "./types";

const session = { authenticated: true, username: "admin", expires_at: "2030-01-01T00:00:00Z" };
const cal = (id: number, name: string, visible: boolean): AdminCalendar => ({
  id,
  external_id: `/cal/${id}/`,
  name,
  color: "#ff0000",
  is_visible_on_frontend: visible,
  enabled: true,
  status: "active",
  missing_since: null,
  sync_error: "",
  updated_at: "2026-01-01T00:00:00Z",
});

function baseRoutes(signedIn: { value: boolean }) {
  return {
    "GET /api/calendars": () => ({ body: { calendars: [{ id: 1, name: "Work", color: "#ff0000" }] } }),
    "GET /api/events": () => ({ body: { start: "", end: "", events: [], truncated: false } }),
    "GET /api/admin/session": () => (signedIn.value ? { body: session } : unauthorized),
    "POST /api/admin/login": (body: unknown) => {
      const b = body as { username: string; password: string };
      if (b.username === "admin" && b.password === "secret-password") {
        signedIn.value = true;
        return { body: session };
      }
      return { status: 401, body: { error: { code: "invalid_credentials", message: "invalid username or password" } } };
    },
    "POST /api/admin/logout": () => {
      signedIn.value = false;
      return { status: 204 };
    },
    "GET /api/admin/caldav": () => ({
      body: {
        configured: true,
        server_url: "https://dav.example.com/",
        username: "alice",
        has_password: true,
        sync_interval_seconds: 900,
        last_synced_at: null,
        last_sync_status: "never",
        last_sync_error: "",
      },
    }),
    "GET /api/admin/calendars": () => ({ body: { calendars: [cal(1, "Work", true), cal(2, "Private", false)] } }),
  };
}

afterEach(() => vi.unstubAllGlobals());

describe("Settings and admin sign-in", () => {
  it("requires sign-in before opening the admin panel", async () => {
    const signedIn = { value: false };
    mockApi(baseRoutes(signedIn));
    const user = userEvent.setup();
    render(<App />);

    const settings = await screen.findByRole("button", { name: /settings/i });
    expect(settings).toHaveClass("settings-button");
    await user.click(settings);

    const dialog = await screen.findByRole("dialog", { name: "Admin sign-in" });
    expect(screen.queryByRole("dialog", { name: "Admin Panel" })).not.toBeInTheDocument();

    // Empty fields are rejected client-side.
    await user.click(within(dialog).getByRole("button", { name: "Sign in" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(/username and a password/);

    await user.type(within(dialog).getByLabelText("Username"), "admin");
    await user.type(within(dialog).getByLabelText("Password"), "wrong");
    await user.click(within(dialog).getByRole("button", { name: "Sign in" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("invalid username or password");

    await user.clear(within(dialog).getByLabelText("Password"));
    await user.type(within(dialog).getByLabelText("Password"), "secret-password");
    await user.click(within(dialog).getByRole("button", { name: "Sign in" }));

    const panel = await screen.findByRole("dialog", { name: "Admin Panel" });
    expect(within(panel).getByRole("tab", { name: "CalDAV Settings" })).toHaveAttribute("aria-selected", "true");
    expect(within(panel).getByRole("tab", { name: "Frontend Calendars" })).toBeInTheDocument();
    expect(within(panel).getByRole("tab", { name: "API Keys" })).toBeInTheDocument();
    // The saved password is never shown; the field explains it is kept.
    const pw = await within(panel).findByLabelText(/^Password/);
    expect(pw).toHaveValue("");
    expect(pw).toHaveAttribute("placeholder", expect.stringMatching(/leave blank/));

    await user.click(within(panel).getByRole("button", { name: /sign out/i }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(signedIn.value).toBe(false);
  });

  it("opens the admin panel directly with an existing session", async () => {
    mockApi(baseRoutes({ value: true }));
    const user = userEvent.setup();
    render(<App />);
    await user.click(await screen.findByRole("button", { name: /settings \(admin signed in\)/i }));
    expect(await screen.findByRole("dialog", { name: "Admin Panel" })).toBeInTheDocument();
  });

  it("toggles frontend visibility", async () => {
    const signedIn = { value: true };
    const { calls } = mockApi({
      ...baseRoutes(signedIn),
      "PATCH /api/admin/calendars/2": () => ({ body: cal(2, "Private", true) }),
    });
    const user = userEvent.setup();
    render(<App />);
    await user.click(await screen.findByRole("button", { name: /settings/i }));
    const panel = await screen.findByRole("dialog", { name: "Admin Panel" });
    await user.click(within(panel).getByRole("tab", { name: "Frontend Calendars" }));
    const toggle = await within(panel).findByRole("checkbox", { name: "Show Private on frontend" });
    expect(toggle).not.toBeChecked();
    await user.click(toggle);
    await waitFor(() => expect(toggle).toBeChecked());
    expect(calls).toContainEqual({ method: "PATCH", path: "/api/admin/calendars/2", body: { is_visible_on_frontend: true } });
  });
});
