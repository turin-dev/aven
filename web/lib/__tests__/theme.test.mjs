import assert from "node:assert/strict";
import { test } from "node:test";
import { runInNewContext } from "node:vm";
import { appearanceKey, claimLegacyMode, clearLegacyMode, THEME_INIT_SCRIPT } from "../theme.ts";

function storage(entries = []) {
  const items = new Map(entries);
  return {
    getItem: (key) => items.get(key) ?? null,
    setItem: (key, value) => items.set(key, value),
    removeItem: (key) => items.delete(key),
  };
}

function firstPaint({ path = "/account/", navigation = "reload", systemDark = false, legacy = null, account = null } = {}) {
  const root = { dataset: {}, style: {}, classList: { add() {}, remove() {} } };
  const local = storage([[appearanceKey("first"), JSON.stringify({ theme: "railway", mode: "system" })]]);
  if (legacy) local.setItem("theme", legacy);
  runInNewContext(THEME_INIT_SCRIPT, {
    localStorage: local,
    sessionStorage: storage([["aven.appearance-account", account]]),
    location: { pathname: path },
    performance: { getEntriesByType: () => [{ type: navigation }] },
    document: { documentElement: root, querySelector: () => null },
    window: { matchMedia: () => ({ matches: systemDark }) },
  });
  return [root.dataset.theme, root.dataset.mode, root.style.colorScheme];
}

test("the first paint restores the verified account on reload and resolves its system mode", () => {
  assert.deepEqual(firstPaint({ account: "first" }), ["railway", "system", "light"]);
  assert.deepEqual(firstPaint({ account: "first", systemDark: true }), ["railway", "system", "dark"]);
  assert.deepEqual(firstPaint({ account: "second" }), ["classic", "dark", "dark"]);
});

test("login, invite and a new navigation do not borrow the last account's theme", () => {
  for (const path of ["/login/", "/invite/", "/oauth/consent/"]) {
    assert.deepEqual(firstPaint({ path, account: "first" }), ["classic", "dark", "dark"]);
  }
  assert.deepEqual(firstPaint({ navigation: "navigate", account: "first" }), ["classic", "dark", "dark"]);
  assert.deepEqual(firstPaint({ legacy: "light" }), ["classic", "light", "light"]);
});

test("a failed legacy import is retried only for the original account", (t) => {
  const prior = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  Object.defineProperty(globalThis, "localStorage", { configurable: true, value: storage([["theme", "system"]]) });
  t.after(() => prior ? Object.defineProperty(globalThis, "localStorage", prior) : delete globalThis.localStorage);

  assert.equal(claimLegacyMode("first"), "system");
  assert.equal(claimLegacyMode("second"), null);
  assert.equal(claimLegacyMode("first"), "system");
  clearLegacyMode("first");
  assert.equal(claimLegacyMode("first"), null);
});
