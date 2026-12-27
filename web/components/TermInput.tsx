"use client";

import { useRef, type Ref } from "react";
import { t } from "@/lib/i18n";

/**
 * The focus target of the custom terminals. Keys with a fixed meaning (letters, Enter, arrows, Ctrl+…)
 * are turned into bytes by the terminal's keydown handler, which cancels them; what reaches this
 * textarea is text a keydown can't describe: Korean and other IME compositions, phone keyboards,
 * dictation, autocorrect. Without it those were silently dropped. It is sticky inside the scrolling
 * screen so typing never scrolls the screen to bring it into view.
 */
export function TermInput({ ref, label, enabled, onData }: { ref: Ref<HTMLTextAreaElement>; label: string; enabled: boolean; onData: (s: string) => void }) {
  const composing = useRef(false);
  const flush = (el: HTMLTextAreaElement) => {
    const v = el.value;
    el.value = "";
    if (enabled && v) onData(v.replace(/\r?\n/g, "\r"));
  };
  return (
    <textarea
      ref={ref}
      aria-label={label}
      aria-roledescription={t("터미널")}
      autoCapitalize="off"
      autoComplete="off"
      autoCorrect="off"
      spellCheck={false}
      rows={1}
      className="sticky left-0 top-0 -mb-px block size-px resize-none overflow-hidden border-0 bg-transparent p-0 opacity-0 outline-none"
      onCompositionStart={() => {
        composing.current = true;
      }}
      onCompositionEnd={(e) => {
        composing.current = false;
        flush(e.currentTarget);
      }}
      onInput={(e) => {
        const ne = e.nativeEvent as InputEvent;
        if (composing.current || ne.isComposing) return;
        if (ne.inputType === "deleteContentBackward") {
          e.currentTarget.value = "";
          if (enabled) onData("\x7f");
          return;
        }
        flush(e.currentTarget);
      }}
    />
  );
}

/** True while an IME is composing: the keydown belongs to the composition, not to the shell. */
export function imeKey(e: { keyCode: number; nativeEvent: KeyboardEvent }): boolean {
  return e.nativeEvent.isComposing || e.keyCode === 229;
}
