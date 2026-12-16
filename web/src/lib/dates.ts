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

/**
 * Time zone handling: the month grid is made of plain calendar dates (local
 * Date objects whose Y/M/D are the label). Timed events are instants, mapped
 * onto those dates in the calendar time zone `tz` (an IANA name; undefined
 * means the viewer's own zone).
 */
const keyFormatters = new Map<string, Intl.DateTimeFormat>();

/** YYYY-MM-DD of an instant in time zone tz. */
export function zonedDateKey(instant: Date, tz?: string): string {
  if (!tz) return dateKey(instant);
  let f = keyFormatters.get(tz);
  if (!f) {
    f = new Intl.DateTimeFormat("en-US", { timeZone: tz, year: "numeric", month: "2-digit", day: "2-digit" });
    keyFormatters.set(tz, f);
  }
  const parts = Object.fromEntries(f.formatToParts(instant).map((p) => [p.type, p.value]));
  return `${parts.year}-${parts.month}-${parts.day}`;
}

/** Today's date in time zone tz, as a local calendar Date. */
export function todayIn(tz?: string): Date {
  const [y, m, d] = zonedDateKey(new Date(), tz).split("-").map(Number) as [number, number, number];
  return new Date(y, m - 1, d);
}

/** Whether an event occurs (at least partly) on the given calendar day, in time zone tz. */
export function occursOn(ev: CalendarEvent, day: Date, tz?: string): boolean {
  const k = dateKey(day);
  if (ev.all_day && ev.start_date && ev.end_date) {
    // All-day events are calendar dates, independent of time zone.
    return ev.start_date <= k && k < ev.end_date;
  }
  const s = Date.parse(ev.start);
  const e = Date.parse(ev.end);
  const first = zonedDateKey(new Date(s), tz);
  // The end is exclusive: an event ending at midnight does not touch the next day.
  const last = e > s ? zonedDateKey(new Date(e - 1), tz) : first;
  return first <= k && k <= last;
}

const formatters = new Map<string, Intl.DateTimeFormat>();
function fmt(kind: "time" | "dateTime" | "date", tz?: string): Intl.DateTimeFormat {
  const id = `${kind}|${tz ?? ""}`;
  let f = formatters.get(id);
  if (!f) {
    const opts: Intl.DateTimeFormatOptions =
      kind === "time" ? { hour: "numeric", minute: "2-digit" } : kind === "dateTime" ? { dateStyle: "medium", timeStyle: "short" } : { dateStyle: "medium" };
    f = new Intl.DateTimeFormat(undefined, tz ? { ...opts, timeZone: tz } : opts);
    formatters.set(id, f);
  }
  return f;
}

export function formatTime(iso: string, tz?: string): string {
  return fmt("time", tz).format(new Date(iso));
}

/** Formats a timestamp in the viewer's own zone (admin panel metadata). */
export function formatDateTime(iso: string | null | undefined): string {
  if (!iso) return "—";
  return fmt("dateTime").format(new Date(iso));
}

/** Human-readable span of an event, with times in time zone tz. */
export function formatEventSpan(ev: CalendarEvent, tz?: string): string {
  if (ev.all_day && ev.start_date && ev.end_date) {
    const [sy, sm, sd] = ev.start_date.split("-").map(Number) as [number, number, number];
    const [ey, em, ed] = ev.end_date.split("-").map(Number) as [number, number, number];
    const start = new Date(sy, sm - 1, sd);
    const lastDay = new Date(ey, em - 1, ed - 1);
    if (lastDay <= start) return `${fmt("date").format(start)} (all day)`;
    return `${fmt("date").format(start)} – ${fmt("date").format(lastDay)} (all day)`;
  }
  const s = new Date(ev.start);
  const e = new Date(ev.end);
  if (s.getTime() === e.getTime()) return fmt("dateTime", tz).format(s);
  if (zonedDateKey(s, tz) === zonedDateKey(e, tz)) return `${fmt("dateTime", tz).format(s)} – ${fmt("time", tz).format(e)}`;
  return `${fmt("dateTime", tz).format(s)} – ${fmt("dateTime", tz).format(e)}`;
}

/** Sort comparator: all-day first, then by start time, then title. */
export function compareEvents(a: CalendarEvent, b: CalendarEvent): number {
  if (a.all_day !== b.all_day) return a.all_day ? -1 : 1;
  // Compare instants: start strings may carry different UTC offsets.
  return Date.parse(a.start) - Date.parse(b.start) || a.title.localeCompare(b.title);
}
