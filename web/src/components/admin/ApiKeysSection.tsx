import { useEffect, useState, type FormEvent } from "react";
import { adminApi, errorMessage } from "../../api/client";
import { formatDateTime } from "../../lib/dates";
import type { AdminCalendar, ApiKey } from "../../types";
import type { AdminContext } from "./AdminPanel";
import { StatusBadge } from "./StatusBadge";

/** Multi-select checkbox list of calendars an API key may read. */
function CalendarPicker({
  calendars,
  selected,
  onChange,
  legend,
}: {
  calendars: AdminCalendar[];
  selected: Set<number>;
  onChange: (next: Set<number>) => void;
  legend: string;
}) {
  if (calendars.length === 0) {
    return <p className="empty">No calendars have been synced yet.</p>;
  }
  return (
    <fieldset className="calendar-picker">
      <legend>{legend}</legend>
      {calendars.map((c) => (
        <label key={c.id} className="checkbox-row">
          <input
            type="checkbox"
            checked={selected.has(c.id)}
            onChange={(e) => {
              const next = new Set(selected);
              if (e.target.checked) next.add(c.id);
              else next.delete(c.id);
              onChange(next);
            }}
          />
          <span className="swatch" style={{ background: c.color || "#64748b" }} />
          <span>{c.name}</span>
          {!c.is_visible_on_frontend && c.status === "active" && <StatusBadge status="hidden" />}
          {c.status !== "active" && <StatusBadge status={c.status} />}
        </label>
      ))}
    </fieldset>
  );
}

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopied(false);
    }
  };
  return (
    <button type="button" className="secondary" onClick={copy}>
      {copied ? "Copied!" : "Copy"}
    </button>
  );
}

function KeyReveal({ apiKey, secret, onDismiss }: { apiKey: ApiKey; secret: string; onDismiss: () => void }) {
  const example = `curl -H "Authorization: Bearer ${secret}" ${window.location.origin}/api/v1/events`;
  return (
    <div className="banner banner-warning key-reveal" role="alert">
      <p>
        <strong>Copy the key for “{apiKey.name}” now.</strong> For security it is stored only as a hash and{" "}
        <strong>cannot be shown again</strong>. If you lose it, create a new key and revoke this one.
      </p>
      <div className="key-row">
        <input readOnly value={secret} aria-label="New API key" onFocus={(e) => e.target.select()} className="mono" />
        <CopyButton text={secret} />
      </div>
      <details>
        <summary>Example request</summary>
        <pre className="mono">{example}</pre>
      </details>
      <button type="button" className="primary" onClick={onDismiss}>
        I have saved the key
      </button>
    </div>
  );
}

function KeyCard({ apiKey, ctx, onChanged }: { apiKey: ApiKey; ctx: AdminContext; onChanged: (k: ApiKey) => void }) {
  const [editing, setEditing] = useState(false);
  const [selection, setSelection] = useState<Set<number>>(new Set(apiKey.calendar_ids));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const revoked = apiKey.status === "revoked";

  const saveScope = async () => {
    setBusy(true);
    setError(null);
    try {
      onChanged(await ctx.run(() => adminApi.updateApiKey(apiKey.id, { calendar_ids: [...selection] })));
      setEditing(false);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  const revoke = async () => {
    if (!window.confirm(`Revoke “${apiKey.name}”? Integrations using it will immediately lose access. This cannot be undone.`)) return;
    setBusy(true);
    setError(null);
    try {
      onChanged(await ctx.run(() => adminApi.revokeApiKey(apiKey.id)));
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <li className={`key-card${revoked ? " revoked" : ""}`} aria-label={`API key ${apiKey.name}`}>
      <div className="key-card-header">
        <div>
          <h4>{apiKey.name}</h4>
          <code className="mono muted">{apiKey.key_prefix}…</code> <StatusBadge status={revoked ? "revoked" : "active"} />
        </div>
        {!revoked && !editing && (
          <div className="key-card-actions">
            <button
              type="button"
              className="secondary"
              onClick={() => {
                setSelection(new Set(apiKey.calendar_ids));
                setEditing(true);
              }}
            >
              Edit access
            </button>
            <button type="button" className="danger" onClick={revoke} disabled={busy}>
              Revoke
            </button>
          </div>
        )}
      </div>
      <dl className="key-meta">
        <div>
          <dt>Created</dt>
          <dd>{formatDateTime(apiKey.created_at)}</dd>
        </div>
        <div>
          <dt>Last used</dt>
          <dd>{apiKey.last_used_at ? formatDateTime(apiKey.last_used_at) : "Never"}</dd>
        </div>
        {apiKey.revoked_at && (
          <div>
            <dt>Revoked</dt>
            <dd>{formatDateTime(apiKey.revoked_at)}</dd>
          </div>
        )}
      </dl>
      {editing ? (
        <div className="key-edit">
          <CalendarPicker calendars={ctx.calendars} selected={selection} onChange={setSelection} legend="Calendars this key can read" />
          <div className="form-actions">
            <button type="button" className="secondary" onClick={() => setEditing(false)} disabled={busy}>
              Cancel
            </button>
            <button type="button" className="primary" onClick={saveScope} disabled={busy}>
              {busy ? "Saving…" : "Save access"}
            </button>
          </div>
        </div>
      ) : (
        <div className="key-calendars">
          <span className="muted small">Can read:</span>
          {apiKey.calendars.length === 0 ? (
            <span className="muted small"> no calendars</span>
          ) : (
            <ul className="chips">
              {apiKey.calendars.map((c) => (
                <li key={c.id} className={`chip${c.status !== "active" ? " chip-muted" : ""}`} title={c.status !== "active" ? "Not served: " + c.status : undefined}>
                  <span className="swatch" style={{ background: c.color || "#64748b" }} />
                  {c.name}
                  {c.status !== "active" ? <StatusBadge status={c.status} /> : !c.is_visible_on_frontend && <StatusBadge status="hidden" />}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
      {error && (
        <p className="form-error" role="alert">
          {error}
        </p>
      )}
    </li>
  );
}

export function ApiKeysSection({ ctx }: { ctx: AdminContext }) {
  const [keys, setKeys] = useState<ApiKey[] | null>(null);
  const [name, setName] = useState("");
  const [selection, setSelection] = useState<Set<number>>(new Set());
  const [creating, setCreating] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [revealed, setRevealed] = useState<{ apiKey: ApiKey; secret: string } | null>(null);

  useEffect(() => {
    ctx.run(adminApi.apiKeys).then(setKeys, (err) => setError(errorMessage(err)));
    // Calendar statuses shown on keys may have changed since the panel opened.
    void ctx.reloadCalendars();
  }, []);

  const create = async (e: FormEvent) => {
    e.preventDefault();
    if (!name.trim()) {
      setError("Give the key a name so you can recognise it later.");
      return;
    }
    setCreating(true);
    setError(null);
    try {
      const res = await ctx.run(() => adminApi.createApiKey(name.trim(), [...selection]));
      setRevealed({ apiKey: res.api_key, secret: res.key });
      setKeys((prev) => [res.api_key, ...(prev ?? [])]);
      setName("");
      setSelection(new Set());
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setCreating(false);
    }
  };

  const replaceKey = (k: ApiKey) => setKeys((prev) => (prev ?? []).map((x) => (x.id === k.id ? k : x)));

  return (
    <div className="section">
      <p className="section-intro">
        API keys give read-only access to <code>/api/v1/calendars</code> and <code>/api/v1/events</code> for the calendars you choose, including
        calendars hidden from the frontend.
      </p>

      {revealed && <KeyReveal apiKey={revealed.apiKey} secret={revealed.secret} onDismiss={() => setRevealed(null)} />}

      <form className="form create-key" onSubmit={create}>
        <h3>Create a read-only key</h3>
        <label>
          Name
          <input value={name} maxLength={100} placeholder="e.g. Office dashboard" onChange={(e) => setName(e.target.value)} />
        </label>
        <CalendarPicker calendars={ctx.calendars} selected={selection} onChange={setSelection} legend="Grant read access to" />
        {selection.size === 0 && ctx.calendars.length > 0 && <p className="hint">A key without calendars can authenticate but returns no data.</p>}
        <div className="form-actions">
          <button type="submit" className="primary" disabled={creating}>
            {creating ? "Creating…" : "Create key"}
          </button>
        </div>
      </form>

      {error && (
        <p className="form-error" role="alert">
          {error}
        </p>
      )}

      <h3>Existing keys</h3>
      {keys === null ? (
        <p className="muted">Loading…</p>
      ) : keys.length === 0 ? (
        <p className="empty">No API keys yet.</p>
      ) : (
        <ul className="key-list">
          {keys.map((k) => (
            <KeyCard key={k.id} apiKey={k} ctx={ctx} onChanged={replaceKey} />
          ))}
        </ul>
      )}
    </div>
  );
}
