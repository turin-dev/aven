import assert from "node:assert/strict";
import { test } from "node:test";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { dbBackupSchedule } from "../dbBackupSchedule.ts";

test("database backup settings become usable only after a successful read or retry", async () => {
  const s3 = { enabled: true, cron: "0 3 * * *", retention: 12, destination_id: "s3-archive" };
  let response = null;
  const query = new QueryObserver(new QueryClient(), {
    queryKey: ["db-backup-config", "db", "env"],
    retry: false,
    queryFn: () => {
      if (!response) throw new Error("settings unavailable");
      return response;
    },
  });

  assert.equal(dbBackupSchedule(query.getCurrentResult()), null);
  assert.equal(dbBackupSchedule(await query.refetch()), null);

  response = s3;
  assert.deepEqual(dbBackupSchedule(await query.refetch()), { cron: s3.cron, keep: 12, dest: "s3-archive" });

  response = null;
  const failedRefresh = await query.refetch();
  assert.deepEqual(failedRefresh.data, s3);
  assert.equal(dbBackupSchedule(failedRefresh), null);

  response = { ...s3, enabled: false, destination_id: "" };
  assert.deepEqual(dbBackupSchedule(await query.refetch()), { cron: "", keep: 12, dest: "" });
});
