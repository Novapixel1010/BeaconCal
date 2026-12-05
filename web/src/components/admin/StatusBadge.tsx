import type { CalendarStatus, SyncStatus } from "../../types";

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
};

export function StatusBadge({ status }: { status: SyncStatus | CalendarStatus | "revoked" | "hidden" }) {
  return <span className={`badge badge-${status}`}>{LABELS[status] ?? status}</span>;
}
