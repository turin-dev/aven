"use client";

import { useEffect, useState } from "react";
import { usePathname, useSearchParams } from "next/navigation";
import { listScope, replaceListParams } from "./listNavigation";

/** A synchronous text field with a URL-backed applied filter. Server searches
 * debounce requests. A restored URL or another project, environment or workspace
 * always takes precedence over pending edits. */
export function useListSearch(delay = 0) {
  const params = useSearchParams();
  const scope = listScope(usePathname() ?? "", params);
  const query = params.get("q") ?? "";
  const [draft, setDraft] = useState({ scope, source: query, text: query });
  const current = draft.scope === scope && draft.source === query;
  if (!current) setDraft({ scope, source: query, text: query });
  const text = current ? draft.text : query;

  useEffect(() => {
    if (!delay || text === query) return;
    // The address can change before React renders the new list. Compare live
    // URLs here because usePathname leaves out the base path.
    const origin = listScope(location.pathname, new URLSearchParams(location.search));
    const timer = setTimeout(() => {
      const live = new URLSearchParams(location.search);
      if (listScope(location.pathname, live) === origin && (live.get("q") ?? "") === query) {
        replaceListParams({ q: text });
      }
    }, delay);
    return () => clearTimeout(timer);
  }, [text, query, scope, delay]);

  function change(value: string) {
    setDraft({ scope, source: query, text: value });
    if (!delay || !value) replaceListParams({ q: value });
  }
  return { text, query, change, apply: () => replaceListParams({ q: text }) };
}
