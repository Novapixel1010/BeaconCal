import { describe, expect, it } from "vitest";
import type { CalendarEvent } from "../types";
import { monthGrid, occursOn } from "./dates";

const base: CalendarEvent = {
  id: 1, calendar_id: 1, uid: "u", title: "t", description: "", location: "",
  start: "", end: "", all_day: false, timezone: "UTC", is_recurring_instance: false,
};

describe("dates", () => {
  it("builds a 6-week grid starting on Sunday", () => {
    const g = monthGrid(new Date(2026, 1, 15));
    expect(g).toHaveLength(42);
    expect(g[0]!.getDay()).toBe(0);
    expect(g.some((d) => d.getMonth() === 1 && d.getDate() === 1)).toBe(true);
  });

  it("places all-day events by calendar date (end exclusive)", () => {
    const ev = { ...base, all_day: true, start_date: "2026-03-10", end_date: "2026-03-12" };
    expect(occursOn(ev, new Date(2026, 2, 9))).toBe(false);
    expect(occursOn(ev, new Date(2026, 2, 10))).toBe(true);
    expect(occursOn(ev, new Date(2026, 2, 11))).toBe(true);
    expect(occursOn(ev, new Date(2026, 2, 12))).toBe(false);
  });

  it("places timed events on every local day they overlap", () => {
    const s = new Date(2026, 2, 10, 22, 0);
    const e = new Date(2026, 2, 11, 1, 0);
    const ev = { ...base, start: s.toISOString(), end: e.toISOString() };
    expect(occursOn(ev, new Date(2026, 2, 10))).toBe(true);
    expect(occursOn(ev, new Date(2026, 2, 11))).toBe(true);
    expect(occursOn(ev, new Date(2026, 2, 12))).toBe(false);
  });
});
