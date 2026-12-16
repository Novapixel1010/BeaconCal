import { useCallback, useEffect, useState, type Dispatch, type SetStateAction } from "react";
import { adminApi, errorMessage, isUnauthorized } from "../../api/client";
import type { AdminCalendar, AdminSession } from "../../types";
import { Modal } from "../Modal";
import { ApiKeysSection } from "./ApiKeysSection";
import { CalDAVSection } from "./CalDAVSection";
import { CalendarsSection } from "./CalendarsSection";
import { TimezoneSection } from "./TimezoneSection";
import { VisitorAccessSection } from "./VisitorAccessSection";

type Tab = "caldav" | "calendars" | "timezone" | "visitor-access" | "api-keys";

const TABS: { id: Tab; label: string }[] = [
  { id: "caldav", label: "CalDAV Settings" },
  { id: "calendars", label: "Frontend Calendars" },
  { id: "timezone", label: "Time Zone" },
  { id: "visitor-access", label: "Visitor Access" },
  { id: "api-keys", label: "API Keys" },
];

export interface AdminContext {
  /** Calendars known to BeaconCal (shared by the calendar and API key sections). */
  calendars: AdminCalendar[];
  setCalendars: Dispatch<SetStateAction<AdminCalendar[]>>;
  reloadCalendars: () => Promise<void>;
  /** Wraps an admin API call: an expired session signs the admin out. */
  run: <T>(fn: () => Promise<T>) => Promise<T>;
  /** Notifies the public calendar view that published data may have changed. */
  onDataChanged: () => void;
}

interface Props {
  session: AdminSession;
  onClose: () => void;
  onSignOut: () => void;
  onSessionExpired: () => void;
  onDataChanged: () => void;
}

export function AdminPanel({ session, onClose, onSignOut, onSessionExpired, onDataChanged }: Props) {
  const [tab, setTab] = useState<Tab>("caldav");
  const [calendars, setCalendars] = useState<AdminCalendar[]>([]);
  const [loadError, setLoadError] = useState<string | null>(null);

  const run = useCallback(
    async <T,>(fn: () => Promise<T>): Promise<T> => {
      try {
        return await fn();
      } catch (err) {
        if (isUnauthorized(err)) onSessionExpired();
        throw err;
      }
    },
    [onSessionExpired],
  );

  const reloadCalendars = useCallback(async () => {
    try {
      setCalendars(await run(adminApi.calendars));
      setLoadError(null);
    } catch (err) {
      setLoadError(errorMessage(err));
    }
  }, [run]);

  useEffect(() => {
    void reloadCalendars();
  }, [reloadCalendars]);

  const ctx: AdminContext = { calendars, setCalendars, reloadCalendars, run, onDataChanged };

  return (
    <Modal
      title="Admin Panel"
      variant="sheet"
      onClose={onClose}
      headerActions={
        <>
          <span className="muted small">Signed in as {session.username}</span>
          <button type="button" className="secondary" onClick={onSignOut}>
            Lock &amp; sign out
          </button>
        </>
      }
    >
      <div className="admin">
        <nav className="admin-tabs" role="tablist" aria-label="Admin sections">
          {TABS.map((t) => (
            <button
              key={t.id}
              type="button"
              role="tab"
              id={`tab-${t.id}`}
              aria-selected={tab === t.id}
              aria-controls={`panel-${t.id}`}
              className={tab === t.id ? "active" : ""}
              onClick={() => setTab(t.id)}
            >
              {t.label}
            </button>
          ))}
        </nav>
        <section className="admin-content" role="tabpanel" id={`panel-${tab}`} aria-labelledby={`tab-${tab}`}>
          {loadError && (
            <p className="banner banner-error" role="alert">
              {loadError}
            </p>
          )}
          {tab === "caldav" && <CalDAVSection ctx={ctx} />}
          {tab === "calendars" && <CalendarsSection ctx={ctx} />}
          {tab === "timezone" && <TimezoneSection ctx={ctx} />}
          {tab === "visitor-access" && <VisitorAccessSection ctx={ctx} />}
          {tab === "api-keys" && <ApiKeysSection ctx={ctx} />}
        </section>
      </div>
    </Modal>
  );
}
