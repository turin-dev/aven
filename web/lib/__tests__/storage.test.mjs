import assert from "node:assert/strict";
import { test } from "node:test";
import { rememberedSelection, rememberSelection } from "../workspaceSelection.ts";

function memoryStorage() {
  const entries = new Map();
  return {
    getItem: (key) => entries.get(key) ?? null,
    setItem: (key, value) => entries.set(key, value),
    removeItem: (key) => entries.delete(key),
  };
}

test("workspace and project selection read, write and clear only their Aven keys", (t) => {
  const localStorage = memoryStorage();
  globalThis.window = { localStorage };
  t.after(() => { delete globalThis.window; });

  for (const key of ["workspace", "project"]) {
    localStorage.setItem(`keel.${key}.v1`, "obsolete");
    assert.equal(rememberedSelection(key), null);
    assert.equal(localStorage.getItem(`aven.${key}.v1`), null);
    rememberSelection(key, "current");
    assert.equal(rememberedSelection(key), "current");
    assert.equal(localStorage.getItem(`aven.${key}.v1`), "current");
    rememberSelection(key, null);
    assert.equal(rememberedSelection(key), null);
    assert.equal(localStorage.getItem(`keel.${key}.v1`), "obsolete");
  }
});

test("staged edits load from the Aven session key", async (t) => {
  const edits = JSON.stringify({ "svc:env": { vars: { MODE: "draft" }, settings: {} } });
  t.after(() => { delete globalThis.window; });
  for (const key of ["keel.staged.v1", "aven.staged.v1"]) {
    const sessionStorage = memoryStorage();
    sessionStorage.setItem(key, edits);
    globalThis.window = { sessionStorage };
    // Each new page loads the module and its session state once.
    const { clearStaged } = await import(`../staged.ts?${key}`);
    clearStaged("svc", "env");
    if (key === "aven.staged.v1") {
      assert.equal(sessionStorage.getItem(key), "{}");
    } else {
      assert.equal(sessionStorage.getItem(key), edits);
      assert.equal(sessionStorage.getItem("aven.staged.v1"), null);
    }
  }
});
