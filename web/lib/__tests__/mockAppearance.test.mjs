import assert from "node:assert/strict";
import test from "node:test";
import { createMockAppearances, parseMockAppearance } from "../mock/appearance.ts";

const legacy = { theme: "classic", mode: "light" };
const explicit = { theme: "railway", mode: "dark" };

function sharedStorage() {
  const entries = new Map();
  return {
    getItem: (key) => entries.get(key) ?? null,
    setItem: (key, value) => entries.set(key, value),
  };
}

test("mock appearance survives reloads and each tab reads the current account's choice", () => {
  const storage = sharedStorage();
  const openTab = () => createMockAppearances(() => storage);
  const first = openTab();
  const second = openTab();
  assert.equal(second.get("alice"), undefined);
  assert.deepEqual(first.set("alice", legacy, true), legacy);
  assert.deepEqual(second.get("alice"), legacy);
  assert.equal(second.get("bob"), undefined);
  second.set("bob", legacy);
  second.set("alice", explicit);
  assert.deepEqual(first.get("alice"), explicit);
  assert.deepEqual(openTab().set("alice", legacy, true), explicit);
  assert.deepEqual(openTab().get("bob"), legacy);
});

test("an explicit mock choice wins even if another tab writes during initialization", () => {
  const storage = sharedStorage();
  const other = createMockAppearances(() => storage);
  const importer = createMockAppearances(() => ({
    ...storage,
    setItem(key, value) {
      other.set("alice", explicit);
      storage.setItem(key, value);
    },
  }));
  assert.deepEqual(importer.set("alice", legacy, true), explicit);
  assert.deepEqual(other.get("alice"), explicit);
});

test("mock appearance falls back to account-scoped memory when storage is unavailable", () => {
  const page = createMockAppearances(() => { throw new Error("storage disabled"); });
  page.set("alice", explicit);
  assert.deepEqual(page.set("alice", legacy, true), explicit);
  assert.equal(page.get("bob"), undefined);
  assert.equal(parseMockAppearance({ theme: "railway", mode: "auto" }), undefined);
  assert.equal(parseMockAppearance({ theme: "other", mode: "dark" }), undefined);
});
