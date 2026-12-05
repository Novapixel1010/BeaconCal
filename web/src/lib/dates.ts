import type { CalendarEvent } from "../types";

/** Local YYYY-MM-DD for a date. */
export function dateKey(d: Date): string {
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
}

export function startOfMonth(d: Date): Date {
  return new Date(d.getFullYear(), d.getMonth(), 1);
}

export function addMonths(d: Date, n: number): Date {
  return new Date(d.getFullYear(), d.getMonth() + n, 1);
}

export function addDays(d: Date, n: number): Date {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);
}

/** The 42 days (6 weeks, Sunday first) displayed for the month containing `month`. */
export function monthGrid(month: Date): Date[] {
  const first = startOfMonth(month);
  const start = addDays(first, -first.getDay());
  return Array.from({ length: 42 }, (_, i) => addDays(start, i));
}

/** Whether an event occurs (at least partly) on the given local day. */
export function occursOn(ev: CalendarEvent, day: Date): boolean {
  if (ev.all_day && ev.start_date && ev.end_date) {
    // All-day events are calendar dates, independent of time zone.
    const k = dateKey(day);
    return ev.start_date <= k && k < ev.end_date;
  }
  const dayStart = day.getTime();
  const dayEnd = addDays(day, 1).getTime();
  const s = Date.parse(ev.start);
  const e = Date.parse(ev.end);
  if (s === e) return s >= dayStart && s < dayEnd;
  return s < dayEnd && e > dayStart;
}

const timeFmt = new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit" });
const dateTimeFmt = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });
const dateFmt = new Intl.DateTimeFormat(undefined, { dateStyle: "medium" });

export function formatTime(iso: string): string {
  return timeFmt.format(new Date(iso));
}

export function formatDateTime(iso: string | null | undefined): string {
  if (!iso) return "—";
  return dateTimeFmt.format(new Date(iso));
}

/** Human-readable span of an event. */
export function formatEventSpan(ev: CalendarEvent): string {
  if (ev.all_day && ev.start_date && ev.end_date) {
    const [sy, sm, sd] = ev.start_date.split("-").map(Number) as [number, number, number];
    const [ey, em, ed] = ev.end_date.split("-").map(Number) as [number, number, number];
    const start = new Date(sy, sm - 1, sd);
    const lastDay = new Date(ey, em - 1, ed - 1);
    if (lastDay <= start) return `${dateFmt.format(start)} (all day)`;
    return `${dateFmt.format(start)} – ${dateFmt.format(lastDay)} (all day)`;
  }
  const s = new Date(ev.start);
  const e = new Date(ev.end);
  if (s.getTime() === e.getTime()) return dateTimeFmt.format(s);
  if (dateKey(s) === dateKey(e)) return `${dateTimeFmt.format(s)} – ${timeFmt.format(e)}`;
  return `${dateTimeFmt.format(s)} – ${dateTimeFmt.format(e)}`;
}

/** Sort comparator: all-day first, then by start time, then title. */
export function compareEvents(a: CalendarEvent, b: CalendarEvent): number {
  if (a.all_day !== b.all_day) return a.all_day ? -1 : 1;
  return a.start.localeCompare(b.start) || a.title.localeCompare(b.title);
}
