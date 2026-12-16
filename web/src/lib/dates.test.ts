import { describe, expect, it } from "vitest";
import type { CalendarEvent } from "../types";
import { compareEvents, formatTime, monthGrid, occursOn, zonedDateKey } from "./dates";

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

  it("places timed events by the calendar time zone, not the viewer's", () => {
    // 2026-03-11 03:30 UTC is still March 10 in Chicago (UTC-5 after DST starts on Mar 8).
    const ev = { ...base, start: "2026-03-11T03:30:00Z", end: "2026-03-11T04:30:00Z" };
    expect(zonedDateKey(new Date(ev.start), "America/Chicago")).toBe("2026-03-10");
    expect(occursOn(ev, new Date(2026, 2, 10), "America/Chicago")).toBe(true);
    expect(occursOn(ev, new Date(2026, 2, 11), "America/Chicago")).toBe(false);
    expect(occursOn(ev, new Date(2026, 2, 11), "Asia/Tokyo")).toBe(true);
    expect(formatTime(ev.start, "America/Chicago")).toMatch(/10:30/);
    expect(formatTime(ev.start, "Asia/Tokyo")).toMatch(/12:30/);
  });

  it("does not spill an event ending at midnight into the next day", () => {
    const ev = { ...base, start: "2026-03-10T22:00:00Z", end: "2026-03-11T00:00:00Z" };
    expect(occursOn(ev, new Date(2026, 2, 10), "UTC")).toBe(true);
    expect(occursOn(ev, new Date(2026, 2, 11), "UTC")).toBe(false);
  });

  it("sorts by instant even when offsets differ", () => {
    const a = { ...base, title: "a", start: "2026-03-10T09:00:00-05:00", end: "2026-03-10T10:00:00-05:00" }; // 14:00Z
    const b = { ...base, title: "b", start: "2026-03-10T13:00:00Z", end: "2026-03-10T14:00:00Z" };
    expect([a, b].sort(compareEvents).map((e) => e.title)).toEqual(["b", "a"]);
  });
});
