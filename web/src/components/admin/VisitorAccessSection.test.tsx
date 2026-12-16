import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { mockApi } from "../../test/mockApi";
import type { AdminContext } from "./AdminPanel";
import { VisitorAccessSection } from "./VisitorAccessSection";

function ctx(): AdminContext {
  return { calendars: [], setCalendars: vi.fn(), reloadCalendars: vi.fn(async () => {}), run: (fn) => fn(), onDataChanged: vi.fn() };
}

const open = { enabled: false, password_set: false, password_length: 0, updated_at: "2026-12-01T00:00:00Z" };

afterEach(() => vi.unstubAllGlobals());

describe("VisitorAccessSection", () => {
  it("validates 8–12 characters and enables protection", async () => {
    const { calls } = mockApi({
      "GET /api/admin/view-access": () => ({ body: open }),
      "PUT /api/admin/view-access": (body) => {
        const b = body as { enabled: boolean; password: string };
        return { body: { enabled: b.enabled, password_set: true, password_length: [...b.password].length, updated_at: open.updated_at } };
      },
    });
    const user = userEvent.setup();
    const c = ctx();
    render(<VisitorAccessSection ctx={c} />);
    expect(await screen.findByText("Open view")).toBeInTheDocument();

    const save = screen.getByRole("button", { name: "Save visitor access" });
    await user.click(screen.getByRole("checkbox", { name: "Require Visitor Password" }));
    // Cannot enable without a password.
    expect(save).toBeDisabled();
    expect(screen.getByText("Set a password to turn on protection.")).toBeInTheDocument();

    const input = screen.getByLabelText(/^Visitor password/);
    expect(input).toHaveAttribute("type", "password");
    await user.type(input, "1234567");
    expect(screen.getByText("7 / 12")).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("between 8 and 12 characters");
    expect(save).toBeDisabled();

    await user.type(input, "8");
    expect(screen.getByText("8 / 12")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(save).toBeEnabled();

    await user.type(input, "9012");
    expect(screen.getByText("12 / 12")).toBeInTheDocument();
    expect(save).toBeEnabled();
    await user.type(input, "3");
    expect(screen.getByText("13 / 12")).toBeInTheDocument();
    expect(save).toBeDisabled();
    await user.type(input, "{Backspace}");

    // Multi-byte characters count as one character each.
    await user.clear(input);
    await user.type(input, "ññññ♞♞♞♞");
    expect(screen.getByText("8 / 12")).toBeInTheDocument();

    await user.click(save);
    await waitFor(() => expect(calls).toContainEqual({ method: "PUT", path: "/api/admin/view-access", body: { enabled: true, password: "ññññ♞♞♞♞" } }));
    expect(await screen.findByText(/\(8-char password set\)/)).toBeInTheDocument();
    // The password field is cleared after saving and never pre-filled.
    expect(screen.getByLabelText(/^New visitor password/)).toHaveValue("");
    expect(c.onDataChanged).toHaveBeenCalled();
  });

  it("turns protection off without re-entering the password", async () => {
    const protectedState = { enabled: true, password_set: true, password_length: 10, updated_at: open.updated_at };
    const { calls } = mockApi({
      "GET /api/admin/view-access": () => ({ body: protectedState }),
      "PUT /api/admin/view-access": () => ({ body: { ...protectedState, enabled: false } }),
    });
    const user = userEvent.setup();
    render(<VisitorAccessSection ctx={ctx()} />);
    expect(await screen.findByText(/\(10-char password set\)/)).toBeInTheDocument();
    await user.click(screen.getByRole("checkbox", { name: "Require Visitor Password" }));
    await user.click(screen.getByRole("button", { name: "Save visitor access" }));
    await waitFor(() => expect(calls).toContainEqual({ method: "PUT", path: "/api/admin/view-access", body: { enabled: false } }));
    expect(await screen.findByText("Open view")).toBeInTheDocument();
  });
});
