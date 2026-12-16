import type { ApiKeyAccessMode, CalendarStatus, SyncStatus } from "../../types";

const LABELS: Record<string, string> = {
  never: "Never synced",
  ok: "OK",
  warning: "Warning",
  error: "Error",
  active: "Active",
  disabled: "Disabled",
  missing: "Missing on server",
  revoked: "Revoked",
  hidden: "API only",
  read: "Read-Only",
  write: "Read-Write",
};

export function StatusBadge({ status }: { status: SyncStatus | CalendarStatus | "revoked" | "hidden" | ApiKeyAccessMode }) {
  return <span className={`badge badge-${status}`}>{LABELS[status] ?? status}</span>;
}
