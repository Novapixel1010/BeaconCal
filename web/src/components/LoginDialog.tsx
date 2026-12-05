import { useState, type FormEvent } from "react";
import { adminApi, errorMessage } from "../api/client";
import type { AdminSession } from "../types";
import { Modal } from "./Modal";

interface Props {
  onClose: () => void;
  onSignedIn: (session: AdminSession) => void;
  /** Shown above the form, e.g. when a session expired. */
  notice?: string;
}

/** Username + password sign-in for administrators. */
export function LoginDialog({ onClose, onSignedIn, notice }: Props) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!username.trim() || !password) {
      setError("Enter both a username and a password.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const session = await adminApi.login(username.trim(), password);
      setPassword("");
      onSignedIn(session);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title="Admin sign-in" onClose={onClose}>
      <form className="form login-form" onSubmit={submit} noValidate>
        {notice && <p className="banner">{notice}</p>}
        <label>
          Username
          <input
            name="username"
            autoComplete="username"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            required
            autoFocus
          />
        </label>
        <label>
          Password
          <input
            name="password"
            type="password"
            autoComplete="current-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            required
          />
        </label>
        {error && (
          <p className="form-error" role="alert">
            {error}
          </p>
        )}
        <div className="form-actions">
          <button type="button" className="secondary" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Signing in…" : "Sign in"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
