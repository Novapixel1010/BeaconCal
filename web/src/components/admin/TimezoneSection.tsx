import { useEffect, useMemo, useState, type FormEvent } from "react";
import { adminApi, errorMessage } from "../../api/client";
import type { TimezoneSetting } from "../../types";
import type { AdminContext } from "./AdminPanel";

const BROWSER_TZ = Intl.DateTimeFormat().resolvedOptions().timeZone;

function allTimezones(): string[] {
  try {
    const zones = Intl.supportedValuesOf("timeZone");
    return zones.includes("UTC") ? zones : ["UTC", ...zones];
  } catch {
    return ["UTC", BROWSER_TZ];
  }
}

/** Current time in a zone, e.g. "3:04 PM", or "" for an unknown zone. */
function nowIn(tz: string): string {
  try {
    return new Intl.DateTimeFormat(undefined, { timeZone: tz, hour: "numeric", minute: "2-digit", timeZoneName: "short" }).format(new Date());
  } catch {
    return "";
  }
}

export function TimezoneSection({ ctx }: { ctx: AdminContext }) {
  const [setting, setSetting] = useState<TimezoneSetting | null>(null);
  const [value, setValue] = useState("");
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState<{ kind: "ok" | "error"; text: string } | null>(null);
  const zones = useMemo(allTimezones, []);

  const apply = (s: TimezoneSetting) => {
    setSetting(s);
    setValue(s.timezone);
  };

  useEffect(() => {
    ctx.run(adminApi.getTimezone).then(apply, (err) => setMessage({ kind: "error", text: errorMessage(err) }));
  }, []);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setMessage(null);
    try {
      const s = await ctx.run(() => adminApi.saveTimezone(value));
      apply(s);
      setMessage({ kind: "ok", text: `Time zone saved. Events now use ${s.effective.replaceAll("_", " ")}.` });
      ctx.onDataChanged();
    } catch (err) {
      setMessage({ kind: "error", text: errorMessage(err) });
    } finally {
      setSaving(false);
    }
  };

  if (!setting) {
    return <div className="section">{message ? <p className="form-error">{message.text}</p> : <p className="muted">Loading…</p>}</div>;
  }

  const preview = value || setting.default;
  const dirty = value !== setting.timezone;

  return (
    <div className="section">
      <p className="section-intro">
        The calendar time zone applies to all events. It is used to:
      </p>
      <ul className="tz-effects">
        <li>show event times on the web calendar, for every visitor, whatever time zone their device is in;</li>
        <li>store events created through the API when the request names no <code>timezone</code>, so calendar apps show them in this zone;</li>
        <li>interpret events whose times have no time zone ("floating" times) when syncing from CalDAV.</li>
      </ul>
      <p className="hint">
        Events that already have a time zone keep it: they stay at the same moment and are just shown in this zone. All-day events are not
        affected.
      </p>

      <div className="sync-status" role="status">
        <span className="muted">Current time zone:</span> <strong>{setting.effective.replaceAll("_", " ")}</strong>
        {setting.timezone === "" && <span className="muted"> (server default)</span>}
      </div>

      <form className="form" onSubmit={submit}>
        <label>
          Calendar time zone
          <select value={value} onChange={(e) => setValue(e.target.value)}>
            <option value="">Server default ({setting.default.replaceAll("_", " ")})</option>
            {zones.map((z) => (
              <option key={z} value={z}>
                {z.replaceAll("_", " ")}
              </option>
            ))}
          </select>
          <span className="hint">
            Now in {preview.replaceAll("_", " ")}: {nowIn(preview)}. The server default comes from <code>BEACONCAL_TIMEZONE</code>.
          </span>
        </label>
        <div className="form-actions">
          {BROWSER_TZ && value !== BROWSER_TZ && (
            <button type="button" className="secondary" onClick={() => setValue(BROWSER_TZ)}>
              Use my time zone ({BROWSER_TZ.replaceAll("_", " ")})
            </button>
          )}
          <button type="submit" className="primary" disabled={!dirty || saving}>
            {saving ? "Saving…" : "Save time zone"}
          </button>
        </div>
      </form>

      {message && (
        <p className={message.kind === "ok" ? "form-success" : "form-error"} role={message.kind === "ok" ? "status" : "alert"}>
          {message.text}
        </p>
      )}
    </div>
  );
}
