import { useCallback, useEffect, useState } from "react";
import { adminApi, isUnauthorized, viewAccessApi } from "./api/client";
import { CalendarView } from "./components/CalendarView";
import { LoginDialog } from "./components/LoginDialog";
import { SettingsButton } from "./components/SettingsButton";
import { VisitorGate } from "./components/VisitorGate";
import { AdminPanel } from "./components/admin/AdminPanel";
import type { AdminSession, ViewAccessStatus } from "./types";

type View = "none" | "login" | "admin";

export function App() {
  const [session, setSession] = useState<AdminSession | null>(null);
  const [view, setView] = useState<View>("none");
  const [loginNotice, setLoginNotice] = useState<string | undefined>();
  const [refreshKey, setRefreshKey] = useState(0);
  const [access, setAccess] = useState<ViewAccessStatus | null>(null);
  const [accessError, setAccessError] = useState<string | null>(null);

  // Restore an existing admin session silently (401 simply means signed out).
  useEffect(() => {
    adminApi.session().then(setSession, (err) => {
      if (!isUnauthorized(err)) console.warn("session check failed", err);
    });
  }, []);

  const checkAccess = useCallback(() => {
    viewAccessApi.status().then(
      (s) => {
        setAccess(s);
        setAccessError(null);
      },
      () => setAccessError("Could not reach the BeaconCal server."),
    );
  }, []);

  // Re-check whenever admin state or settings change (an admin session also
  // grants access, and the visitor password may have been changed).
  useEffect(checkAccess, [checkAccess, session, refreshKey]);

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

  const lockCalendar = async () => {
    try {
      await viewAccessApi.logout();
    } finally {
      checkAccess();
    }
  };

  const onDataChanged = useCallback(() => setRefreshKey((k) => k + 1), []);

  let main;
  if (access === null) {
    main = accessError ? (
      <p className="banner banner-error page-message" role="alert">
        {accessError}
      </p>
    ) : null;
  } else if (!access.authenticated) {
    main = <VisitorGate onUnlocked={(s) => setAccess(s)} />;
  } else {
    main = (
      <CalendarView
        refreshKey={refreshKey}
        onLocked={checkAccess}
        toolbarActions={
          access.via === "visitor" ? (
            <button type="button" className="secondary" onClick={lockCalendar}>
              Lock calendar
            </button>
          ) : access.via === "admin" ? (
            <span className="badge badge-protected" title="Visitors must enter the visitor password">
              Password protected · admin preview
            </span>
          ) : null
        }
      />
    );
  }

  return (
    <>
      {main}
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
