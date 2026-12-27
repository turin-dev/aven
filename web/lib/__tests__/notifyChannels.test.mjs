import assert from "node:assert/strict";
import fs from "node:fs";
import test from "node:test";
import { BACKUP_FAILED_EVENTS, DEFAULT_CHANNEL_EVENTS, presetOn, togglePreset, validBotToken, validChatId, validTopicId } from "../notifyChannels.ts";

const goFile = new URL("../../../internal/api/notifications.go", import.meta.url);

test("default channel events match the server", { skip: !fs.existsSync(goFile) }, () => {
  const m = fs.readFileSync(goFile, "utf8").match(/defaultChannelEvents = \[\]string\{([^}]*)\}/);
  assert.ok(m);
  assert.deepEqual(DEFAULT_CHANNEL_EVENTS, [...m[1].matchAll(/"([^"]+)"/g)].map((x) => x[1]));
});

test("the backup preset subscribes to the events that are really emitted", () => {
  const on = togglePreset(["deploy.failed"], BACKUP_FAILED_EVENTS);
  assert.deepEqual(on, ["deploy.failed", "volume.backup.failed", "dbbackup.failed"]);
  assert.equal(presetOn(on, BACKUP_FAILED_EVENTS), true);
  assert.deepEqual(togglePreset(on, BACKUP_FAILED_EVENTS), ["deploy.failed"]);
  // half selected: completes the preset without duplicates
  assert.deepEqual(togglePreset(["dbbackup.failed"], BACKUP_FAILED_EVENTS), ["dbbackup.failed", "volume.backup.failed"]);
});

test("a channel saved with the old backup.failed name shows as on and can be turned off", () => {
  assert.equal(presetOn(["backup.failed"], BACKUP_FAILED_EVENTS), true);
  assert.deepEqual(togglePreset(["backup.failed", "cron.failed"], BACKUP_FAILED_EVENTS), ["cron.failed"]);
});

test("telegram fields", () => {
  assert.equal(validBotToken("123456789:AAExampleExampleExampleExample_12345"), true);
  for (const s of ["", "123456789", "123:short", "123456789:AAExampleExample/../ExampleExample"]) assert.equal(validBotToken(s), false, s);
  for (const s of ["42", "-1001234567890", "@ops_alerts"]) assert.equal(validChatId(s), true, s);
  for (const s of ["", "0", "@x", "ops", "1 2"]) assert.equal(validChatId(s), false, s);
  assert.equal(validTopicId("7"), true);
  for (const s of ["0", "-1", "1.5", "9999999999"]) assert.equal(validTopicId(s), false, s);
});
