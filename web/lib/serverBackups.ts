import type { BackupDestination, ServerBackup } from "./api";

/** Quotes a shell word when it has anything beyond the characters that never need quoting. */
function sh(v: string) {
  return /^[A-Za-z0-9_@%+=:,./-]+$/.test(v) ? v : "'" + v.replaceAll("'", "'\\''") + "'";
}

/** The command that restores this backup on a new server. Secrets are never part of it: they come from files and the environment. */
export function restoreCommand(b: Pick<ServerBackup, "object" | "key_mode">, d?: Pick<BackupDestination, "endpoint" | "region" | "bucket">): string {
  const from = d
    ? ["--s3-endpoint", d.endpoint ?? "", "--s3-region", d.region || "us-east-1", "--s3-bucket", d.bucket ?? "", "--object", b.object]
    : ["--file", b.object.split("/").pop() ?? ""];
  const key = b.key_mode === "passphrase" ? ["--passphrase-file", "passphrase.txt"] : ["--master-key", "master.key"];
  return ["sudo", "-E", "aven-server", "restore", ...from, ...key].map(sh).join(" ");
}
