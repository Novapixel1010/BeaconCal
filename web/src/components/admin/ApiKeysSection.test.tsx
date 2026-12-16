import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { mockApi } from "../../test/mockApi";
import type { AdminCalendar, ApiKey } from "../../types";
import type { AdminContext } from "./AdminPanel";
import { ApiKeysSection } from "./ApiKeysSection";

const calendars: AdminCalendar[] = [
  { id: 1, external_id: "/a/", name: "Work", color: "#f00", is_visible_on_frontend: true, enabled: true, status: "active", missing_since: null, sync_error: "", updated_at: "" },
  { id: 2, external_id: "/b/", name: "Private", color: "#0f0", is_visible_on_frontend: false, enabled: true, status: "active", missing_since: null, sync_error: "", updated_at: "" },
  { id: 3, external_id: "/c/", name: "Old", color: "", is_visible_on_frontend: false, enabled: true, status: "missing", missing_since: "2026-01-01T00:00:00Z", sync_error: "", updated_at: "" },
];

const existing: ApiKey = {
  id: 7,
  name: "Kiosk",
  key_prefix: "bcal_ro_AbCd1234",
  status: "active",
  access_mode: "read",
  created_at: "2026-01-01T00:00:00Z",
  last_used_at: null,
  revoked_at: null,
  calendar_ids: [2, 3],
  calendars: [
    { id: 2, name: "Private", color: "#0f0", status: "active", is_visible_on_frontend: false },
    { id: 3, name: "Old", color: "", status: "missing", is_visible_on_frontend: false },
  ],
};

function ctx(): AdminContext {
  return {
    calendars,
    setCalendars: vi.fn(),
    reloadCalendars: vi.fn(async () => {}),
    run: (fn) => fn(),
    onDataChanged: vi.fn(),
  };
}

afterEach(() => vi.unstubAllGlobals());

describe("ApiKeysSection", () => {
  it("shows which calendars each key can read, including status", async () => {
    mockApi({ "GET /api/admin/api-keys": () => ({ body: { api_keys: [existing] } }) });
    render(<ApiKeysSection ctx={ctx()} />);
    const card = await screen.findByRole("listitem", { name: "API key Kiosk" });
    expect(within(card).getByText("bcal_ro_AbCd1234…")).toBeInTheDocument();
    expect(within(card).getByText("Private")).toBeInTheDocument();
    expect(within(card).getByText("API only")).toBeInTheDocument();
    expect(within(card).getByText("Missing on server")).toBeInTheDocument();
    expect(within(card).getByText("Read-Only")).toBeInTheDocument();
    expect(within(card).getByText("Can read:")).toBeInTheDocument();
  });

  it("shows a Read-Write badge for write keys", async () => {
    mockApi({ "GET /api/admin/api-keys": () => ({ body: { api_keys: [{ ...existing, access_mode: "write" }] } }) });
    render(<ApiKeysSection ctx={ctx()} />);
    const card = await screen.findByRole("listitem", { name: "API key Kiosk" });
    expect(within(card).getByText("Read-Write")).toBeInTheDocument();
    expect(within(card).getByText("Can read & write:")).toBeInTheDocument();
  });

  it("creates a key scoped to selected calendars and reveals it once", async () => {
    const secret = "bcal_" + "x".repeat(43);
    const { calls } = mockApi({
      "GET /api/admin/api-keys": () => ({ body: { api_keys: [] } }),
      "POST /api/admin/api-keys": (body) => ({
        status: 201,
        body: {
          key: secret,
          api_key: { ...existing, id: 8, name: (body as { name: string }).name, calendar_ids: [2], calendars: [existing.calendars[0]] },
        },
      }),
    });
    const user = userEvent.setup();
    render(<ApiKeysSection ctx={ctx()} />);
    await screen.findByText("No API keys yet.");

    await user.type(screen.getByLabelText("Name"), "Dashboard");
    const picker = screen.getByRole("group", { name: "Grant read access to" });
    await user.click(within(picker).getByRole("checkbox", { name: /Private/ }));
    await user.click(screen.getByRole("button", { name: "Create key" }));

    // Read only is preselected, with no write warning.
    expect(screen.getByRole("radio", { name: /Read Only \(Default\)/ })).toBeChecked();
    expect(screen.queryByText(/create, modify, and delete events/)).not.toBeInTheDocument();
    expect(calls).toContainEqual({ method: "POST", path: "/api/admin/api-keys", body: { name: "Dashboard", calendar_ids: [2], access_mode: "read" } });
    const reveal = await screen.findByLabelText("New API key");
    expect(reveal).toHaveValue(secret);
    expect(screen.getByText(/cannot be shown again/)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "I have saved the key" }));
    expect(screen.queryByLabelText("New API key")).not.toBeInTheDocument();
    expect(screen.queryByDisplayValue(secret)).not.toBeInTheDocument();
    expect(await screen.findByRole("listitem", { name: "API key Dashboard" })).toBeInTheDocument();
  });

  it("creates a write key after showing a warning", async () => {
    const secret = "bcal_" + "y".repeat(43);
    const { calls } = mockApi({
      "GET /api/admin/api-keys": () => ({ body: { api_keys: [] } }),
      "POST /api/admin/api-keys": () => ({
        status: 201,
        body: { key: secret, api_key: { ...existing, id: 9, name: "Bot", access_mode: "write", calendar_ids: [1], calendars: [] } },
      }),
    });
    const user = userEvent.setup();
    render(<ApiKeysSection ctx={ctx()} />);
    await screen.findByText("No API keys yet.");

    await user.type(screen.getByLabelText("Name"), "Bot");
    await user.click(screen.getByRole("radio", { name: /Read & Write/ }));
    expect(screen.getByRole("note")).toHaveTextContent(/create, modify, and delete events on the selected calendars/);
    // Calendar checkboxes stay visible.
    const picker = screen.getByRole("group", { name: "Grant read & write access to" });
    await user.click(within(picker).getByRole("checkbox", { name: /Work/ }));
    await user.click(screen.getByRole("button", { name: "Create key" }));

    expect(calls).toContainEqual({ method: "POST", path: "/api/admin/api-keys", body: { name: "Bot", calendar_ids: [1], access_mode: "write" } });
    await screen.findByLabelText("New API key");
    expect(screen.getByText(/curl -X POST/)).toBeInTheDocument();
    // The form resets to read only.
    expect(screen.getByRole("radio", { name: /Read Only \(Default\)/ })).toBeChecked();
  });

  it("toggles write permission on an existing key", async () => {
    const { calls } = mockApi({
      "GET /api/admin/api-keys": () => ({ body: { api_keys: [existing] } }),
      "PATCH /api/admin/api-keys/7": (body) => ({ body: { ...existing, access_mode: (body as { access_mode: "read" | "write" }).access_mode } }),
    });
    const user = userEvent.setup();
    render(<ApiKeysSection ctx={ctx()} />);
    const card = await screen.findByRole("listitem", { name: "API key Kiosk" });
    await user.click(within(card).getByRole("button", { name: "Edit access" }));
    expect(within(card).getByRole("radio", { name: /Read Only/ })).toBeChecked();
    await user.click(within(card).getByRole("radio", { name: /Read & Write/ }));
    expect(within(card).getByRole("note")).toBeInTheDocument();
    await user.click(within(card).getByRole("button", { name: "Save access" }));
    const patch = calls.find((c) => c.method === "PATCH");
    expect(patch?.body).toEqual({ calendar_ids: [2, 3], access_mode: "write" });
    expect(await within(card).findByText("Read-Write")).toBeInTheDocument();
  });

  it("updates a key's calendar scope without regenerating it", async () => {
    const { calls } = mockApi({
      "GET /api/admin/api-keys": () => ({ body: { api_keys: [existing] } }),
      "PATCH /api/admin/api-keys/7": (body) => ({ body: { ...existing, calendar_ids: (body as { calendar_ids: number[] }).calendar_ids } }),
    });
    const user = userEvent.setup();
    render(<ApiKeysSection ctx={ctx()} />);
    const card = await screen.findByRole("listitem", { name: "API key Kiosk" });
    await user.click(within(card).getByRole("button", { name: "Edit access" }));
    await user.click(within(card).getByRole("checkbox", { name: /Work/ }));
    await user.click(within(card).getByRole("checkbox", { name: /Old/ }));
    await user.click(within(card).getByRole("button", { name: "Save access" }));
    const patch = calls.find((c) => c.method === "PATCH");
    expect((patch?.body as { calendar_ids: number[] }).calendar_ids.sort()).toEqual([1, 2]);
  });
});
