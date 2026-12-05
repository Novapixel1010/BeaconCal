import { useCallback, useEffect, useState } from "react";
import { adminApi, isUnauthorized } from "./api/client";
import { CalendarView } from "./components/CalendarView";
import { LoginDialog } from "./components/LoginDialog";
import { SettingsButton } from "./components/SettingsButton";
import { AdminPanel } from "./components/admin/AdminPanel";
import type { AdminSession } from "./types";

type View = "none" | "login" | "admin";

export function App() {
  const [session, setSession] = useState<AdminSession | null>(null);
  const [view, setView] = useState<View>("none");
  const [loginNotice, setLoginNotice] = useState<string | undefined>();
  const [refreshKey, setRefreshKey] = useState(0);

  // Restore an existing admin session silently (401 simply means signed out).
  useEffect(() => {
    adminApi.session().then(setSession, (err) => {
      if (!isUnauthorized(err)) console.warn("session check failed", err);
    });
  }, []);

  const openSettings = async () => {
    if (session) {
      // Re-validate so an expired session goes straight to sign-in.
      try {
        setSession(await adminApi.session());
        setView("admin");
        return;
      } catch {
        setSession(null);
      }
    }
    setLoginNotice(undefined);
    setView("login");
  };

  const onSessionExpired = useCallback(() => {
    setSession(null);
    setLoginNotice("Your admin session has expired. Please sign in again.");
    setView("login");
  }, []);

  const signOut = async () => {
    try {
      await adminApi.logout();
    } finally {
      setSession(null);
      setView("none");
    }
  };

  const onDataChanged = useCallback(() => setRefreshKey((k) => k + 1), []);

  return (
    <>
      <CalendarView refreshKey={refreshKey} />
      <SettingsButton onClick={openSettings} signedIn={session !== null} />
      {view === "login" && (
        <LoginDialog
          notice={loginNotice}
          onClose={() => setView("none")}
          onSignedIn={(s) => {
            setSession(s);
            setView("admin");
          }}
        />
      )}
      {view === "admin" && session && (
        <AdminPanel
          session={session}
          onClose={() => setView("none")}
          onSignOut={signOut}
          onSessionExpired={onSessionExpired}
          onDataChanged={onDataChanged}
        />
      )}
    </>
  );
}
