"use client";

import { useEffect, useState } from "react";
import { useSearchParams } from "next/navigation";
import { replaceListParams } from "./listNavigation";

/** A synchronous text field with a URL-backed applied filter. Server searches
 * debounce requests. A restored URL always takes precedence over pending edits. */
export function useListSearch(delay = 0) {
  const query = useSearchParams().get("q") ?? "";
  const [draft, setDraft] = useState({ source: query, text: query });
  if (draft.source !== query) setDraft({ source: query, text: query });
  const text = draft.source === query ? draft.text : query;

  useEffect(() => {
    if (!delay || text === query) return;
    const origin = location.pathname;
    const timer = setTimeout(() => {
      if (location.pathname === origin && (new URLSearchParams(location.search).get("q") ?? "") === query) {
        replaceListParams({ q: text });
      }
    }, delay);
    return () => clearTimeout(timer);
  }, [text, query, delay]);

  function change(value: string) {
    setDraft({ source: query, text: value });
    if (!delay || !value) replaceListParams({ q: value });
  }
  return { text, query, change, apply: () => replaceListParams({ q: text }) };
}
