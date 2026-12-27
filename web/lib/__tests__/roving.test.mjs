import assert from "node:assert/strict";
import { test } from "node:test";
import { onRadioKeyDown, onTabKeyDown, rovingIndex } from "../roving.ts";

test("arrows wrap around, Home and End jump, other keys do nothing", () => {
  assert.equal(rovingIndex("ArrowRight", 2, 3), 0);
  assert.equal(rovingIndex("ArrowDown", 0, 3), 1);
  assert.equal(rovingIndex("ArrowLeft", 0, 3), 2);
  assert.equal(rovingIndex("ArrowUp", 2, 3), 1);
  assert.equal(rovingIndex("Home", 2, 3), 0);
  assert.equal(rovingIndex("End", 0, 3), 2);
  assert.equal(rovingIndex("Enter", 0, 3), -1);
  assert.equal(rovingIndex("ArrowRight", 0, 0), -1);
});

test("horizontal tab lists leave the vertical arrows to scrolling", () => {
  assert.equal(rovingIndex("ArrowDown", 0, 3, true), -1);
  assert.equal(rovingIndex("ArrowUp", 0, 3, true), -1);
  assert.equal(rovingIndex("ArrowRight", 0, 3, true), 1);
});

function press(handler, key, from, count, mods = {}) {
  const log = [];
  const items = Array.from({ length: count }, (_, i) => ({ focus: () => log.push(`focus ${i}`), click: () => log.push(`click ${i}`) }));
  handler({ key, target: items[from], currentTarget: { querySelectorAll: () => items }, preventDefault: () => log.push("prevent"), ...mods });
  return log;
}

test("moving focuses and selects the next item", () => {
  assert.deepEqual(press(onRadioKeyDown, "ArrowRight", 0, 2), ["prevent", "focus 1", "click 1"]);
  assert.deepEqual(press(onTabKeyDown, "ArrowLeft", 0, 3), ["prevent", "focus 2", "click 2"]);
});

test("the current item is not clicked again and shortcuts with modifiers pass through", () => {
  assert.deepEqual(press(onRadioKeyDown, "Home", 0, 2), ["prevent"]);
  assert.deepEqual(press(onRadioKeyDown, "ArrowRight", 0, 2, { altKey: true }), []);
});
