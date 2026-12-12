import type { UseQueryResult } from "@tanstack/react-query";
import type { DbBackupConfig } from "./api";

/** A failed refresh can leave an old destination in the cache. Only a successful read supplies settings for new backups. */
export function dbBackupSchedule(query: UseQueryResult<DbBackupConfig>) {
  if (!query.isSuccess) return null;
  const { enabled, cron, retention, destination_id } = query.data;
  // A disabled schedule still has a cron on the server. The schedule form represents it with an empty field.
  return { cron: enabled ? cron : "", keep: retention, dest: destination_id };
}
