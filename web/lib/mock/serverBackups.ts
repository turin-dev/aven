/* Dev-only fake off-host server backups for the mock backend (NEXT_PUBLIC_AVEN_MOCK=1). */

import type { ServerBackup, ServerBackupConfig, ServerBackupConfigInput } from "../api";
import { HttpError, requireOwner, route } from "./server";

const KEY_ID = "4f1c09ab77de2310";
const at = (ms: number) => new Date(Date.now() + ms).toISOString();
const HOUR = 3600_000;
let seq = 0;

function run(ago: number, extra: Partial<ServerBackup> = {}): ServerBackup {
  const id = "sbk_mock" + seq++;
  const created = at(-ago);
  const key = "aven-server-backups/" + KEY_ID + "/" + created.slice(0, 19).replace(/[-:]/g, "") + "Z-" + id.slice(4) + ".avenbak";
  return {
    id, status: "done", trigger: "schedule", destination_id: "bdst_r2", object_key: key, object: "demo/" + key, key_mode: "passphrase", master_key_id: KEY_ID,
    sha256: "9f".repeat(32), size_bytes: 48_300_000, files: ["aven.db", "master.key", "session.key", "agent-ca.key", "agent-ca.crt", "aven.env"],
    warning: "", error: "", created_at: created, finished_at: at(-ago + 21_000), ...extra,
  };
}

let config: ServerBackupConfig = { enabled: true, cron: "0 3 * * *", retention: 14, destination_id: "bdst_r2", key_mode: "passphrase", has_passphrase: true, master_key_saved_at: null };
let runs = [run(9 * HOUR), run(33 * HOUR, { status: "failed", error: "s3: 503 SlowDown", size_bytes: 0, sha256: "" }), run(57 * HOUR)];

route("GET", "/owner/server-backups", () => {
  requireOwner();
  return {
    config, runs, data_dir: "/var/lib/aven",
    status: {
      running: runs.some((r) => r.status === "running"), last_success_at: runs.find((r) => r.status === "done")?.created_at ?? null,
      next_run_at: config.enabled ? at(15 * HOUR) : null, stale: false, stale_reason: "", restored_at: null, master_key_id: KEY_ID,
    },
  };
});
route("PUT", "/owner/server-backups/config", (_p, r) => {
  requireOwner();
  const { passphrase, master_key_saved, ...rest } = r.body as ServerBackupConfigInput;
  const keeps = config.key_mode === "passphrase" && config.has_passphrase;
  if (rest.key_mode === "passphrase" ? !passphrase && !keeps : !master_key_saved) throw new HttpError(400, "서버 백업 설정: 복구 방식을 확인하세요");
  config = { ...rest, has_passphrase: rest.key_mode === "passphrase", master_key_saved_at: rest.key_mode === "master_key" ? at(0) : null };
  return config;
});
route("POST", "/owner/server-backups", () => {
  requireOwner();
  if (runs.some((r) => r.status === "running")) throw new HttpError(409, "서버 백업이 이미 진행 중입니다");
  const b = run(0, { status: "running", trigger: "manual", key_mode: config.key_mode, size_bytes: 0, finished_at: null });
  runs = [b, ...runs];
  setTimeout(() => {
    runs = runs.map((x) => (x.id === b.id ? { ...x, status: "done", size_bytes: 48_400_000, finished_at: at(0) } : x));
  }, 3000);
  return [202, b];
});
route("DELETE", "/owner/server-backups/{id}", ([id]) => {
  requireOwner();
  runs = runs.filter((r) => r.id !== id);
  return undefined;
});
