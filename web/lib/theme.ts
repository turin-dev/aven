import type { Appearance } from "./api";

export type ColorMode = Appearance["mode"];
export const DEFAULT_APPEARANCE: Appearance = { theme: "classic", mode: "dark" };
export const SYSTEM_QUERY = "(prefers-color-scheme: dark)";
const CACHE_PREFIX = "aven.appearance.";
const TAB_ACCOUNT = "aven.appearance-account";
const LEGACY_KEY = "theme";
const BACKGROUNDS = {
  classic: { dark: "#101113", light: "#ffffff" },
  railway: { dark: "#13111c", light: "#faf9fc" },
};

function isMode(value: unknown): value is ColorMode {
  return value === "system" || value === "light" || value === "dark";
}

export function readPageAppearance(): Appearance {
  if (typeof document === "undefined") return DEFAULT_APPEARANCE;
  const { theme, mode } = document.documentElement.dataset;
  return { theme: theme === "railway" ? theme : "classic", mode: isMode(mode) ? mode : "dark" };
}

export function applyAppearance({ theme, mode }: Appearance) {
  const root = document.documentElement;
  const resolved = mode === "system" ? (window.matchMedia(SYSTEM_QUERY).matches ? "dark" : "light") : mode;
  const changing = !root.classList.contains(resolved) || root.dataset["theme"] !== theme;
  if (changing) root.classList.add("theme-switching");
  root.dataset["theme"] = theme;
  root.dataset["mode"] = mode;
  root.classList.remove(resolved === "dark" ? "light" : "dark");
  root.classList.add(resolved);
  root.style.colorScheme = resolved;
  document.querySelector('meta[name="theme-color"]')?.setAttribute("content", BACKGROUNDS[theme][resolved]);
  if (changing) {
    void window.getComputedStyle(root).color;
    window.requestAnimationFrame(() => root.classList.remove("theme-switching"));
  }
}

export const appearanceKey = (userId: string) => CACHE_PREFIX + userId;

export function cacheAppearance(userId: string, appearance: Appearance) {
  try {
    localStorage.setItem(appearanceKey(userId), JSON.stringify(appearance));
    sessionStorage.setItem(TAB_ACCOUNT, userId);
  } catch { /* The account preference still lives on the server. */ }
}

/** Reserve the old browser-wide mode for the first signed-in account, including retries after a failed import. */
export function claimLegacyMode(userId: string): ColorMode | null {
  try {
    const key = appearanceKey(userId) + ".legacy";
    const mode = localStorage.getItem(key) ?? localStorage.getItem(LEGACY_KEY);
    if (!isMode(mode)) return null;
    localStorage.setItem(key, mode);
    localStorage.removeItem(LEGACY_KEY);
    return mode;
  } catch { return null; }
}

export function clearLegacyMode(userId: string) {
  try { localStorage.removeItem(appearanceKey(userId) + ".legacy"); } catch { /* Storage may be disabled. */ }
}

// A reload of this tab can paint the last verified account's palette before React mounts.
// A fresh navigation (including login, invite acceptance and SSO) waits for its own /auth/me.
export const THEME_INIT_SCRIPT = `(function () {
  try {
    var root = document.documentElement;
    var theme = "classic", mode = localStorage.getItem(${JSON.stringify(LEGACY_KEY)});
    var nav = performance.getEntriesByType("navigation")[0];
    var id = sessionStorage.getItem(${JSON.stringify(TAB_ACCOUNT)});
    var publicPage = location.pathname.split("/").some(function (part) { return ["login", "invite", "oauth"].includes(part); });
    if (nav && nav.type === "reload" && id && !publicPage) {
      var cached = JSON.parse(localStorage.getItem(${JSON.stringify(CACHE_PREFIX)} + id));
      if (cached) { theme = cached.theme; mode = cached.mode; }
    }
    if (theme !== "railway") theme = "classic";
    if (mode !== "light" && mode !== "system") mode = "dark";
    var resolved = mode === "system" ? (window.matchMedia(${JSON.stringify(SYSTEM_QUERY)}).matches ? "dark" : "light") : mode;
    root.dataset.theme = theme;
    root.dataset.mode = mode;
    root.classList.remove(resolved === "dark" ? "light" : "dark");
    root.classList.add(resolved);
    root.style.colorScheme = resolved;
    var meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.setAttribute("content", ${JSON.stringify(BACKGROUNDS)}[theme][resolved]);
  } catch (e) {}
})()`;
