import type { CanvasService, Deployment } from "./api";

// The canvas menu and tab strip need these decisions without downloading the
// deployment and database tools before a service has been opened.
export function canRollback(d: Deployment, currentId: string | null) {
  return !!d.image && d.id !== currentId && (d.status === "live" || d.status === "removed");
}

const DUMP_KINDS = ["postgres", "mysql", "mariadb", "redis", "mongo"];
export const hasDumps = (svc: CanvasService | undefined) =>
  svc?.source_type === "database" && !!svc.database_kind && DUMP_KINDS.includes(svc.database_kind);
