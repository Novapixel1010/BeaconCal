import { useState } from "react";
import { adminApi, errorMessage } from "../../api/client";
import type { AdminCalendar } from "../../types";
import type { AdminContext } from "./AdminPanel";
import { StatusBadge } from "./StatusBadge";

export function CalendarsSection({ ctx }: { ctx: AdminContext }) {
  const [pending, setPending] = useState<Set<number>>(new Set());
  const [error, setError] = useState<string | null>(null);

  const update = async (cal: AdminCalendar, patch: { is_visible_on_frontend?: boolean; enabled?: boolean }) => {
    const replace = (next: AdminCalendar) => ctx.setCalendars((list) => list.map((c) => (c.id === next.id ? next : c)));
    // Optimistic update; rolled back if the server rejects the change.
    replace({ ...cal, ...patch });
    setPending((p) => new Set(p).add(cal.id));
    setError(null);
    try {
      replace(await ctx.run(() => adminApi.updateCalendar(cal.id, patch)));
      ctx.onDataChanged();
    } catch (err) {
      replace(cal);
      setError(`Could not update “${cal.name}”: ${errorMessage(err)}`);
    } finally {
      setPending((p) => {
        const n = new Set(p);
        n.delete(cal.id);
        return n;
      });
    }
  };

  return (
    <div className="section">
      <p className="section-intro">
        Choose which calendars appear on the public calendar. Hidden calendars can still be shared with specific integrations through{" "}
        <strong>API keys</strong>. Disabled calendars are not synced and are not served anywhere.
      </p>
      {error && (
        <p className="form-error" role="alert">
          {error}
        </p>
      )}
      {ctx.calendars.length === 0 ? (
        <p className="empty">No calendars yet. Configure CalDAV and run “Test connection &amp; sync” to discover calendars.</p>
      ) : (
        <table className="table">
          <thead>
            <tr>
              <th scope="col">Calendar</th>
              <th scope="col">Status</th>
              <th scope="col">Show on frontend</th>
              <th scope="col">Enabled</th>
            </tr>
          </thead>
          <tbody>
            {ctx.calendars.map((c) => (
              <tr key={c.id} className={c.status !== "active" ? "row-muted" : ""}>
                <td>
                  <span className="swatch" style={{ background: c.color || "#64748b" }} />
                  {c.name}
                  {c.sync_error && <div className="form-error small">{c.sync_error}</div>}
                </td>
                <td>
                  <StatusBadge status={c.status} />
                </td>
                <td>
                  <label className="switch">
                    <input
                      type="checkbox"
                      checked={c.is_visible_on_frontend}
                      disabled={pending.has(c.id)}
                      onChange={(e) => update(c, { is_visible_on_frontend: e.target.checked })}
                      aria-label={`Show ${c.name} on frontend`}
                    />
                    <span aria-hidden="true" />
                  </label>
                </td>
                <td>
                  <label className="switch">
                    <input
                      type="checkbox"
                      checked={c.enabled}
                      disabled={pending.has(c.id)}
                      onChange={(e) => update(c, { enabled: e.target.checked })}
                      aria-label={`Enable ${c.name}`}
                    />
                    <span aria-hidden="true" />
                  </label>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
