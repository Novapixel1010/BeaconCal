import { useEffect, useMemo, useState, type CSSProperties, type ReactNode } from "react";
import { errorMessage, isVisitorLocked, publicApi } from "../api/client";
import { addDays, addMonths, compareEvents, dateKey, formatEventSpan, formatTime, monthGrid, occursOn, startOfMonth, todayIn } from "../lib/dates";
import type { CalendarEvent, CalendarSummary } from "../types";
import { Modal } from "./Modal";

const WEEKDAYS = Array.from({ length: 7 }, (_, i) =>
  new Intl.DateTimeFormat(undefined, { weekday: "short" }).format(new Date(2026, 0, 4 + i)),
);
const MONTH_FMT = new Intl.DateTimeFormat(undefined, { month: "long", year: "numeric" });
const MAX_PER_DAY = 3;
const FALLBACK_COLOR = "#64748b";
const BROWSER_TZ = Intl.DateTimeFormat().resolvedOptions().timeZone;

interface Props {
  /** Changing this value re-fetches calendars and events. */
  refreshKey: number;
  /** Called when the server says the calendar is locked behind the visitor password. */
  onLocked?: () => void;
  /** Extra controls shown at the end of the toolbar (e.g. a visitor Lock button). */
  toolbarActions?: ReactNode;
}

/** Read-only month view of the frontend-visible calendars. */
export function CalendarView({ refreshKey, onLocked, toolbarActions }: Props) {
  const [month, setMonth] = useState(() => startOfMonth(new Date()));
  const [calendars, setCalendars] = useState<CalendarSummary[]>([]);
  // The calendar time zone set by the admin; times are shown in it.
  const [tz, setTz] = useState<string | undefined>(undefined);
  const [events, setEvents] = useState<CalendarEvent[]>([]);
  const [hidden, setHidden] = useState<Set<number>>(new Set());
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [selected, setSelected] = useState<CalendarEvent | null>(null);
  const [dayDetail, setDayDetail] = useState<Date | null>(null);

  const days = useMemo(() => monthGrid(month), [month]);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    // One extra day on each side covers any difference between the viewer's
    // zone (used to build the range) and the calendar zone.
    const start = addDays(days[0]!, -1);
    const end = addDays(days[days.length - 1]!, 2);
    Promise.all([publicApi.calendars(), publicApi.events(start, end)])
      .then(([cals, evs]) => {
        if (cancelled) return;
        setCalendars(cals.calendars);
        setTz(cals.timezone || undefined);
        setEvents(evs.events);
        setError(null);
      })
      .catch((err) => {
        if (cancelled) return;
        if (isVisitorLocked(err) && onLocked) onLocked();
        else setError(errorMessage(err));
      })
      .finally(() => !cancelled && setLoading(false));
    return () => {
      cancelled = true;
    };
    // onLocked is a stable callback from App.
  }, [days, refreshKey]);

  const colorOf = useMemo(() => {
    const m = new Map(calendars.map((c) => [c.id, c.color || FALLBACK_COLOR]));
    return (id: number) => m.get(id) ?? FALLBACK_COLOR;
  }, [calendars]);
  const nameOf = useMemo(() => new Map(calendars.map((c) => [c.id, c.name])), [calendars]);

  const visibleEvents = useMemo(
    () => events.filter((e) => !hidden.has(e.calendar_id)).sort(compareEvents),
    [events, hidden],
  );
  const byDay = useMemo(() => {
    const m = new Map<string, CalendarEvent[]>();
    for (const d of days) m.set(dateKey(d), visibleEvents.filter((e) => occursOn(e, d, tz)));
    return m;
  }, [days, visibleEvents, tz]);

  const todayKey = dateKey(todayIn(tz));
  const toggleCalendar = (id: number) =>
    setHidden((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });

  const renderEvent = (ev: CalendarEvent) => (
    <li key={`${ev.id}`}>
      <button
        type="button"
        className={`event-chip${ev.all_day ? " all-day" : ""}`}
        style={{ "--event-color": colorOf(ev.calendar_id) } as CSSProperties}
        onClick={() => setSelected(ev)}
        title={ev.title}
      >
        {!ev.all_day && <span className="event-time">{formatTime(ev.start, tz)}</span>}
        <span className="event-title">{ev.title}</span>
      </button>
    </li>
  );

  return (
    <main className="calendar">
      <header className="calendar-toolbar">
        <div className="brand">
          <img src="/favicon.svg" alt="" width={28} height={28} />
          <span>BeaconCal</span>
        </div>
        <div className="month-nav">
          <button type="button" onClick={() => setMonth((m) => addMonths(m, -1))} aria-label="Previous month">
            ‹
          </button>
          <button type="button" onClick={() => setMonth(startOfMonth(todayIn(tz)))}>
            Today
          </button>
          <button type="button" onClick={() => setMonth((m) => addMonths(m, 1))} aria-label="Next month">
            ›
          </button>
          <h1 aria-live="polite">{MONTH_FMT.format(month)}</h1>
          {tz && tz !== BROWSER_TZ && (
            <span className="tz-note muted small" title="Times are shown in the calendar's time zone">
              Times in {tz.replaceAll("_", " ")}
            </span>
          )}
        </div>
        {calendars.length > 0 && (
          <ul className="legend" aria-label="Calendars">
            {calendars.map((c) => (
              <li key={c.id}>
                <label>
                  <input type="checkbox" checked={!hidden.has(c.id)} onChange={() => toggleCalendar(c.id)} />
                  <span className="swatch" style={{ background: c.color || FALLBACK_COLOR }} />
                  {c.name}
                </label>
              </li>
            ))}
          </ul>
        )}
        {toolbarActions && <div className="toolbar-actions">{toolbarActions}</div>}
      </header>

      {error && (
        <p className="banner banner-error" role="alert">
          Could not load the calendar: {error}
        </p>
      )}
      {!loading && !error && calendars.length === 0 && (
        <p className="banner">No calendars are published yet. An administrator can choose calendars to show in Settings.</p>
      )}

      <div className={`month-grid${loading ? " is-loading" : ""}`} role="grid" aria-busy={loading}>
        <div className="weekday-row" role="row">
          {WEEKDAYS.map((w) => (
            <div key={w} className="weekday" role="columnheader">
              {w}
            </div>
          ))}
        </div>
        {Array.from({ length: 6 }, (_, week) => (
          <div className="week-row" role="row" key={week}>
            {days.slice(week * 7, week * 7 + 7).map((d) => {
              const k = dateKey(d);
              const list = byDay.get(k) ?? [];
              const outside = d.getMonth() !== month.getMonth();
              return (
                <div
                  key={k}
                  role="gridcell"
                  className={`day${outside ? " outside" : ""}${k === todayKey ? " today" : ""}`}
                  aria-label={d.toDateString()}
                >
                  <span className="day-number">{d.getDate()}</span>
                  <ul className="day-events">{list.slice(0, MAX_PER_DAY).map(renderEvent)}</ul>
                  {list.length > MAX_PER_DAY && (
                    <button type="button" className="more-link" onClick={() => setDayDetail(d)}>
                      +{list.length - MAX_PER_DAY} more
                    </button>
                  )}
                </div>
              );
            })}
          </div>
        ))}
      </div>

      {dayDetail && (
        <Modal title={dayDetail.toDateString()} onClose={() => setDayDetail(null)}>
          <ul className="day-events day-events-full">{(byDay.get(dateKey(dayDetail)) ?? []).map(renderEvent)}</ul>
        </Modal>
      )}

      {selected && (
        <Modal title={selected.title} onClose={() => setSelected(null)}>
          <dl className="event-details">
            <dt>When</dt>
            <dd>
              {formatEventSpan(selected, tz)}
              {!selected.all_day && tz && <span className="muted small"> ({tz.replaceAll("_", " ")})</span>}
            </dd>
            <dt>Calendar</dt>
            <dd>
              <span className="swatch" style={{ background: colorOf(selected.calendar_id) }} />
              {nameOf.get(selected.calendar_id) ?? "Unknown"}
            </dd>
            {selected.location && (
              <>
                <dt>Where</dt>
                <dd>{selected.location}</dd>
              </>
            )}
            {selected.description && (
              <>
                <dt>Details</dt>
                <dd className="event-description">{selected.description}</dd>
              </>
            )}
            {selected.is_recurring_instance && (
              <>
                <dt>Repeats</dt>
                <dd>Part of a recurring series</dd>
              </>
            )}
          </dl>
        </Modal>
      )}
    </main>
  );
}
