/* Keyboard model for hand-built radio groups and tab lists: one tab stop, and the arrow keys, Home and End move the selection. */

import type { KeyboardEvent } from "react";

/** Index the key moves to from `index` among `count` items, or -1 when the key does not move the selection. */
export function rovingIndex(key: string, index: number, count: number, horizontalOnly = false): number {
  if (count <= 0) return -1;
  if (key === "Home") return 0;
  if (key === "End") return count - 1;
  if (key === "ArrowRight" || (key === "ArrowDown" && !horizontalOnly)) return (index + 1) % count;
  if (key === "ArrowLeft" || (key === "ArrowUp" && !horizontalOnly)) return (Math.max(index, 0) - 1 + count) % count;
  return -1;
}

/** `onKeyDown` for the group element. Moves focus to the next enabled item and clicks it, so the item's own onClick selects it. */
export function rovingKeyDown(role: "radio" | "tab") {
  return (e: KeyboardEvent<HTMLElement>) => {
    if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    const items = Array.from(e.currentTarget.querySelectorAll<HTMLElement>(`[role="${role}"]:not(:disabled)`));
    const from = items.indexOf(e.target as HTMLElement);
    if (from < 0) return;
    const to = rovingIndex(e.key, from, items.length, role === "tab");
    if (to < 0) return;
    e.preventDefault();
    // A second click on the current item would clear a selection that can be toggled off.
    if (to === from) return;
    items[to]?.focus();
    items[to]?.click();
  };
}

export const onRadioKeyDown = rovingKeyDown("radio");
export const onTabKeyDown = rovingKeyDown("tab");
