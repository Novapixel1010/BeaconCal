import { useState, type FormEvent } from "react";
import { errorMessage, viewAccessApi } from "../api/client";
import type { ViewAccessStatus } from "../types";
import { PasswordInput } from "./PasswordInput";

interface Props {
  onUnlocked: (status: ViewAccessStatus) => void;
}

/** Shown instead of the calendar when a visitor password is required. */
export function VisitorGate({ onUnlocked }: Props) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!password) {
      setError("Enter the visitor password.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const status = await viewAccessApi.login(password);
      setPassword("");
      onUnlocked(status);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <main className="visitor-gate">
      <form className="visitor-card form" onSubmit={submit} noValidate aria-labelledby="visitor-gate-title">
        <div className="brand">
          <img src="/favicon.svg" alt="" width={32} height={32} />
          <span>BeaconCal</span>
        </div>
        <h1 id="visitor-gate-title">Visitor Access</h1>
        <p className="muted">This calendar is private. Enter the visitor password to view it.</p>
        <label>
          Visitor password
          <PasswordInput
            name="visitor-password"
            autoComplete="current-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            autoFocus
          />
        </label>
        {error && (
          <p className="form-error" role="alert">
            {error}
          </p>
        )}
        <button type="submit" className="primary" disabled={busy}>
          {busy ? "Unlocking…" : "Unlock Calendar"}
        </button>
      </form>
    </main>
  );
}
