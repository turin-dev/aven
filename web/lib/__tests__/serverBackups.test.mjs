import assert from "node:assert/strict";
import test from "node:test";
import { restoreCommand } from "../serverBackups.ts";

const dest = { endpoint: "https://s3.example.com", region: "", bucket: "backups" };

test("the command names the object and how to pass the key", () => {
  assert.equal(
    restoreCommand({ object: "team/aven-server-backups/ab/1.avenbak", key_mode: "passphrase" }, dest),
    "sudo -E aven-server restore --s3-endpoint https://s3.example.com --s3-region us-east-1 --s3-bucket backups --object team/aven-server-backups/ab/1.avenbak --passphrase-file passphrase.txt",
  );
  assert.match(restoreCommand({ object: "a/1.avenbak", key_mode: "master_key" }, dest), /--master-key master\.key$/);
});

test("a deleted destination falls back to a downloaded file", () => {
  assert.equal(restoreCommand({ object: "a/b/1.avenbak", key_mode: "master_key" }), "sudo -E aven-server restore --file 1.avenbak --master-key master.key");
});

test("values with shell characters are quoted", () => {
  const cmd = restoreCommand({ object: "my team/it's $(x)/1.avenbak", key_mode: "passphrase" }, dest);
  assert.ok(cmd.includes("--object 'my team/it'\\''s $(x)/1.avenbak'"), cmd);
});
