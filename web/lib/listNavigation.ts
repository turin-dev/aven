/** UI filters belong to the current list entry. Retain unrelated params (including
 * project, env, ws and basePath) and read the live URL to compose rapid changes. */
export function listURL(href: string, patch: Record<string, string | null>) {
  const url = new URL(href);
  for (const [key, value] of Object.entries(patch)) {
    if (value) url.searchParams.set(key, value);
    else url.searchParams.delete(key);
  }
  return url.href;
}

/** Identifies the list a search belongs to. Filters and open details may change
 * while typing, but text must never carry over to another project or environment. */
export function listScope(pathname: string, params: Pick<URLSearchParams, "get">) {
  return JSON.stringify([pathname, ...["ws", "project", "env"].map(key => params.get(key))]);
}

export function replaceListParams(patch: Record<string, string | null>) {
  const url = listURL(location.href, patch);
  if (url !== location.href) {
    history.replaceState({ avenList: history.state?.avenList }, "", url);
  }
}

/** Back should dismiss a detail opened here. Direct links have no list behind
 * them, so Close must stay on this page. Never copy Next's internal history flags. */
export function setListDetail(key: "template" | "trace", id: string | null) {
  const current = new URL(location.href);
  const url = listURL(current.href, { [key]: id });
  if (url === current.href) return;
  if (id && !current.searchParams.has(key)) {
    history.pushState({ avenList: current.href }, "", url);
  } else if (!id && history.state?.avenList === url) {
    history.back();
  } else {
    history.replaceState(id ? { avenList: history.state?.avenList } : null, "", url);
  }
}
