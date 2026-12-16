import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { mockApi } from "../../test/mockApi";
import type { AdminContext } from "./AdminPanel";
import { TimezoneSection } from "./TimezoneSection";

function ctx(): AdminContext {
  return { calendars: [], setCalendars: vi.fn(), reloadCalendars: vi.fn(async () => {}), run: (fn) => fn(), onDataChanged: vi.fn() };
}

describe("TimezoneSection", () => {
  it("shows the current zone and saves a new one", async () => {
    const { calls } = mockApi({
      "GET /api/admin/timezone": () => ({ body: { timezone: "", effective: "UTC", default: "UTC" } }),
      "PUT /api/admin/timezone": (body) => {
        const tz = (body as { timezone: string }).timezone;
        return { body: { timezone: tz, effective: tz || "UTC", default: "UTC" } };
      },
    });
    const c = ctx();
    const user = userEvent.setup();
    render(<TimezoneSection ctx={c} />);
    expect(await screen.findByRole("status")).toHaveTextContent("Current time zone: UTC (server default)");
    const save = screen.getByRole("button", { name: "Save time zone" });
    expect(save).toBeDisabled();

    await user.selectOptions(screen.getByLabelText(/Calendar time zone/), "America/Chicago");
    await user.click(save);
    expect(calls).toContainEqual({ method: "PUT", path: "/api/admin/timezone", body: { timezone: "America/Chicago" } });
    expect(await screen.findByText("Time zone saved. Events now use America/Chicago.")).toBeInTheDocument();
    expect(c.onDataChanged).toHaveBeenCalled();
  });
});
