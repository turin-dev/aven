import assert from "node:assert/strict";
import { test } from "node:test";
import {
  afterConfigSave,
  configError,
  configPatch,
  customEntry,
  editConfig,
  fileValue,
  flagEnabled,
  flagValue,
} from "../../components/panel/settings/serverConfigDraft.ts";
import { knownFields } from "../../components/panel/settings/serverConfigFields.ts";

const stored = (key, value) => ({ ...customEntry(key), set: true, value });

test("only explicit edits enter the patch, including empty strings and removals", () => {
  const host = stored("AVEN_SMTP_HOST", "mail.example.com");
  const legacy = stored("LOCAL_OPTION", "old");
  const secret = { ...stored("AVEN_ADMIN_PASSWORD", "must-stay-hidden"), secret: true };
  assert.equal(fileValue(secret), null);
  assert.equal(fileValue({ ...host, value: undefined }), "");
  assert.equal(customEntry("CUSTOM_TOKEN").secret, true);
  let edits = editConfig(new Map(), host, "");
  edits = editConfig(edits, legacy, null);
  edits = editConfig(edits, customEntry("NEW_OPTION"), "");
  assert.deepEqual(configPatch(edits), { set: { AVEN_SMTP_HOST: "", NEW_OPTION: "" }, unset: ["LOCAL_OPTION"] });
  edits = editConfig(edits, host, "mail.example.com");
  assert.equal(edits.has(host.name), false);
  assert.ok(configError(secret, null));
  assert.ok(configError(secret, ""));
  assert.ok(configError({ ...legacy, fixed: true }, "new"));
});

test("presence flags preserve the file's spelling and turn off by unsetting the key", () => {
  for (const key of ["AVEN_DEBUG", "AVEN_INSECURE_COOKIE", "AVEN_ALLOW_FILE_REPO"]) {
    const mode = knownFields.get(key).field.flag;
    for (const value of ["false", "off", "0"]) {
      const entry = stored(key, value);
      assert.equal(flagEnabled(mode, fileValue(entry)), true);
      const edits = editConfig(new Map(), entry, flagValue(entry, mode, false));
      assert.deepEqual(configPatch(edits), { set: {}, unset: [key] });
      assert.equal(editConfig(edits, entry, flagValue(entry, mode, true)).size, 0);
    }
    assert.equal(flagEnabled(mode, ""), false);
    assert.equal(flagValue(stored(key, ""), mode, false), "");
    assert.equal(flagValue(customEntry(key), mode, true), "1");
  }
  const mode = knownFields.get("AVEN_NOTIFY_ALLOW_PRIVATE").field.flag;
  assert.equal(flagEnabled(mode, "true"), false);
  assert.equal(flagEnabled(mode, "1"), true);
});

test("a late save acknowledges only its snapshot, even after typing back the previous value", () => {
  const url = stored("AVEN_PUBLIC_URL", "https://old.example.com");
  const secret = { ...customEntry("CUSTOM_SECRET"), set: true };
  const sent = new Map([
    [url.name, "https://new.example.com"],
    [secret.name, "explicit-replacement"],
  ]);
  let current = editConfig(sent, url, url.value, sent);
  current = editConfig(current, customEntry("OTHER"), "late edit", sent);
  const remaining = afterConfigSave(current, sent);
  assert.deepEqual(configPatch(remaining), { set: { AVEN_PUBLIC_URL: url.value, OTHER: "late edit" }, unset: [] });
  assert.equal(afterConfigSave(sent, sent).size, 0);
});

test("initial fields and bounded choices match the server configuration", () => {
  assert.deepEqual(
    [...knownFields].filter(([, spec]) => spec.category.id === "general").map(([key]) => key),
    ["AVEN_PUBLIC_URL", "AVEN_BASE_DOMAIN", "AVEN_SELF_UPDATE_INTERVAL"],
  );
  const options = (key) => knownFields.get(key).field.choices.map(([value]) => value);
  assert.deepEqual(options("AVEN_TLS"), ["auto", "internal", "off"]);
  assert.deepEqual(options("AVEN_MESH"), ["auto", "on", "off"]);
  assert.deepEqual(options("AVEN_INGRESS_MODE"), ["direct", "cloudflare_tunnel"]);
  assert.deepEqual(options("AVEN_SMTP_TLS"), ["starttls", "tls", "none"]);
  const interval = customEntry("AVEN_SELF_UPDATE_INTERVAL");
  for (const value of [null, "", "OFF", "60s", "+1m", ".5h", "2h30m", "59999ms1000µs", "9223372036854775807ns"])
    assert.equal(configError(interval, value), null, String(value));
  for (const value of ["59s", "offf", "1d", "6h?", "99999999999h", "9223372036854775808ns"]) assert.ok(configError(interval, value), value);
  for (const value of [" space", "trailing ", "two\nlines", "a\\b", "a\0b", "'quoted'"]) assert.ok(configError(customEntry("CUSTOM"), value));
});
