import { useEffect, useId, useState, type FormEvent } from "react";
import { adminApi, errorMessage } from "../../api/client";
import { formatDateTime } from "../../lib/dates";
import { charCount, isValidVisitorPassword, VISITOR_PASSWORD_MAX, VISITOR_PASSWORD_MIN } from "../../lib/visitorPassword";
import type { AdminViewAccess } from "../../types";
import { PasswordInput } from "../PasswordInput";
import type { AdminContext } from "./AdminPanel";

export function VisitorAccessSection({ ctx }: { ctx: AdminContext }) {
  const [settings, setSettings] = useState<AdminViewAccess | null>(null);
  const [enabled, setEnabled] = useState(false);
  const [password, setPassword] = useState("");
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState<{ kind: "ok" | "error"; text: string } | null>(null);
  const hintId = useId();

  const apply = (s: AdminViewAccess) => {
    setSettings(s);
    setEnabled(s.enabled);
    setPassword("");
  };

  useEffect(() => {
    ctx.run(adminApi.getViewAccess).then(apply, (err) => setMessage({ kind: "error", text: errorMessage(err) }));
  }, []);

  const count = charCount(password);
  const passwordError =
    password !== "" && !isValidVisitorPassword(password)
      ? `Visitor password must be between ${VISITOR_PASSWORD_MIN} and ${VISITOR_PASSWORD_MAX} characters.`
      : null;
  const needsPassword = enabled && !settings?.password_set && password === "";
  const dirty = settings !== null && (enabled !== settings.enabled || password !== "");
  const canSave = dirty && !passwordError && !needsPassword && !saving;

  const save = async (update: Parameters<typeof adminApi.saveViewAccess>[0], okText: string) => {
    setSaving(true);
    setMessage(null);
    try {
      apply(await ctx.run(() => adminApi.saveViewAccess(update)));
      setMessage({ kind: "ok", text: okText });
      ctx.onDataChanged();
    } catch (err) {
      setMessage({ kind: "error", text: errorMessage(err) });
    } finally {
      setSaving(false);
    }
  };

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!canSave) return;
    const changingPassword = password !== "";
    let okText = "Visitor access saved.";
    if (!enabled) okText = "Visitor password turned off. The calendar is open to everyone.";
    else if (changingPassword) okText = "Visitor password saved. Visitors who unlocked the calendar before must enter the new password.";
    else if (!settings?.enabled) okText = "Visitor password turned on.";
    void save({ enabled, ...(changingPassword ? { password } : {}) }, okText);
  };

  const removePassword = () => {
    if (!window.confirm("Remove the saved visitor password? You will need to set a new one to turn protection back on.")) return;
    void save({ enabled: false, clear_password: true }, "Visitor password removed.");
  };

  if (!settings) {
    return <div className="section">{message ? <p className="form-error">{message.text}</p> : <p className="muted">Loading…</p>}</div>;
  }

  return (
    <div className="section">
      <p className="section-intro">
        Optionally require a shared password to view the calendar, for example for a chess club or a family schedule. This only affects the
        public calendar: signed-in admins can always preview it, and API keys are not affected.
      </p>

      <div className="sync-status" role="status">
        <span className="muted">Current status:</span>{" "}
        {settings.enabled ? (
          <>
            <span className="badge badge-protected">Protected</span> ({settings.password_length}-char password set)
          </>
        ) : (
          <>
            <span className="badge badge-open">Public</span> Open view
            {settings.password_set && <span className="muted"> · a password is saved but not in use</span>}
          </>
        )}
        <div className="muted small">Last changed: {formatDateTime(settings.updated_at)}</div>
      </div>

      <form className="form" onSubmit={submit} noValidate>
        <label className="checkbox-row toggle-row">
          <span className="switch">
            <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} aria-label="Require Visitor Password" />
            <span aria-hidden="true" />
          </span>
          <span>Require Visitor Password</span>
        </label>

        <label>
          {settings.password_set ? "New visitor password" : "Visitor password"}
          <PasswordInput
            name="visitor-password"
            autoComplete="new-password"
            value={password}
            placeholder={settings.password_set ? "Leave blank to keep the current password" : ""}
            onChange={(e) => setPassword(e.target.value)}
            aria-describedby={hintId}
            aria-invalid={passwordError !== null}
          />
          <span className="hint counter-row" id={hintId}>
            <span>8–12 characters (for private groups like a chess club or family)</span>
            <span className={`counter${passwordError ? " counter-error" : ""}`} aria-live="polite">
              {count} / {VISITOR_PASSWORD_MAX}
            </span>
          </span>
        </label>
        {passwordError && (
          <p className="form-error" role="alert">
            {passwordError}
          </p>
        )}
        {needsPassword && <p className="hint">Set a password to turn on protection.</p>}

        <div className="form-actions">
          {!settings.enabled && !enabled && settings.password_set && (
            <button type="button" className="danger" onClick={removePassword} disabled={saving}>
              Remove saved password
            </button>
          )}
          <button type="submit" className="primary" disabled={!canSave}>
            {saving ? "Saving…" : "Save visitor access"}
          </button>
        </div>
      </form>

      {message && (
        <p className={message.kind === "error" ? "form-error" : "form-success"} role={message.kind === "error" ? "alert" : "status"}>
          {message.text}
        </p>
      )}
    </div>
  );
}
