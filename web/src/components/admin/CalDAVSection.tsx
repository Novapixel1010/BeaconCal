import { useEffect, useState, type FormEvent } from "react";
import { adminApi, errorMessage } from "../../api/client";
import { formatDateTime } from "../../lib/dates";
import type { CalDAVConfig, SyncResult } from "../../types";
import type { AdminContext } from "./AdminPanel";
import { StatusBadge } from "./StatusBadge";

const INTERVALS = [
  { seconds: 300, label: "Every 5 minutes" },
  { seconds: 900, label: "Every 15 minutes" },
  { seconds: 1800, label: "Every 30 minutes" },
  { seconds: 3600, label: "Every hour" },
  { seconds: 21600, label: "Every 6 hours" },
  { seconds: 86400, label: "Daily" },
];

export function CalDAVSection({ ctx }: { ctx: AdminContext }) {
  const [config, setConfig] = useState<CalDAVConfig | null>(null);
  const [serverUrl, setServerUrl] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [syncInterval, setSyncInterval] = useState(900);
  const [saving, setSaving] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [message, setMessage] = useState<{ kind: "ok" | "error"; text: string } | null>(null);
  const [lastResult, setLastResult] = useState<SyncResult | null>(null);

  const applyConfig = (c: CalDAVConfig) => {
    setConfig(c);
    setServerUrl(c.server_url);
    setUsername(c.username);
    setSyncInterval(c.sync_interval_seconds || 900);
  };

  useEffect(() => {
    ctx.run(adminApi.getCalDAV).then(applyConfig, (err) => setMessage({ kind: "error", text: errorMessage(err) }));
  }, []);

  const save = async (e: FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setMessage(null);
    try {
      const saved = await ctx.run(() =>
        adminApi.saveCalDAV({
          server_url: serverUrl.trim(),
          username: username.trim(),
          ...(password ? { password } : {}),
          sync_interval_seconds: syncInterval,
        }),
      );
      applyConfig(saved);
      setPassword("");
      setMessage({ kind: "ok", text: "Settings saved. Use “Test connection & sync” to verify them." });
    } catch (err) {
      setMessage({ kind: "error", text: errorMessage(err) });
    } finally {
      setSaving(false);
    }
  };

  const testSync = async () => {
    setSyncing(true);
    setMessage(null);
    setLastResult(null);
    try {
      const res = await ctx.run(adminApi.testSync);
      applyConfig(res.config);
      ctx.setCalendars(res.calendars);
      setLastResult(res.result);
      ctx.onDataChanged();
    } catch (err) {
      setMessage({ kind: "error", text: errorMessage(err) });
    } finally {
      setSyncing(false);
    }
  };

  const dirty =
    config !== null &&
    (serverUrl.trim() !== config.server_url || username.trim() !== config.username || password !== "" || syncInterval !== config.sync_interval_seconds);

  return (
    <div className="section">
      <p className="section-intro">
        Connect BeaconCal to a CalDAV server. BeaconCal reads your calendars from it, and writes events back only for API keys you have
        given Read &amp; Write access. The password is encrypted at rest and is never shown again.
      </p>

      {config && (
        <div className="sync-status">
          <div>
            <span className="muted">Last sync:</span> {config.last_synced_at ? formatDateTime(config.last_synced_at) : "Never"}{" "}
            <StatusBadge status={config.last_sync_status} />
          </div>
          {config.last_sync_error && (
            <p className="form-error" role="alert">
              {config.last_sync_error}
            </p>
          )}
        </div>
      )}

      <form className="form" onSubmit={save}>
        <label>
          Server URL
          <input
            type="url"
            required
            placeholder="https://caldav.example.com/dav/"
            value={serverUrl}
            onChange={(e) => setServerUrl(e.target.value)}
          />
          <span className="hint">Server root, principal URL, or calendar home URL.</span>
        </label>
        <label>
          Username
          <input autoComplete="off" value={username} onChange={(e) => setUsername(e.target.value)} />
        </label>
        <label>
          Password
          <input
            type="password"
            autoComplete="new-password"
            value={password}
            placeholder={config?.has_password ? "•••••••• (leave blank to keep the saved password)" : ""}
            onChange={(e) => setPassword(e.target.value)}
          />
          <span className="hint">App-specific passwords are recommended (iCloud, Fastmail, Google require them).</span>
        </label>
        <label>
          Sync interval
          <select value={syncInterval} onChange={(e) => setSyncInterval(Number(e.target.value))}>
            {INTERVALS.some((i) => i.seconds === syncInterval) ? null : <option value={syncInterval}>Every {Math.round(syncInterval / 60)} minutes</option>}
            {INTERVALS.map((i) => (
              <option key={i.seconds} value={i.seconds}>
                {i.label}
              </option>
            ))}
          </select>
        </label>
        <div className="form-actions">
          <button type="submit" className="primary" disabled={saving || (!dirty && config?.configured)}>
            {saving ? "Saving…" : "Save settings"}
          </button>
          <button type="button" className="secondary" onClick={testSync} disabled={syncing || !config?.configured || dirty}>
            {syncing ? "Syncing…" : "Test connection & sync"}
          </button>
        </div>
        {dirty && config?.configured && <p className="hint">Save your changes before testing.</p>}
      </form>

      {message && (
        <p className={message.kind === "error" ? "form-error" : "form-success"} role={message.kind === "error" ? "alert" : "status"}>
          {message.text}
        </p>
      )}

      {lastResult && (
        <div className={`banner banner-${lastResult.status === "ok" ? "success" : lastResult.status === "warning" ? "warning" : "error"}`} role="status">
          <strong>{lastResult.status === "ok" ? "Connected." : lastResult.status === "warning" ? "Partially synced." : "Sync failed."}</strong>{" "}
          {lastResult.message}
          {lastResult.status !== "error" && (
            <span>
              {" "}
              Found {lastResult.calendars_found} calendar{lastResult.calendars_found === 1 ? "" : "s"}.
            </span>
          )}
          {lastResult.calendar_errors.length > 0 && (
            <ul>
              {lastResult.calendar_errors.map((e) => (
                <li key={e.calendar_id}>
                  <strong>{e.name}:</strong> {e.message}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </div>
  );
}
