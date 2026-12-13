// Browser storage can be unavailable during prerendering or blocked by browser settings.
type StorageArea = "localStorage" | "sessionStorage";

export function readStorage(key: string, area: StorageArea = "localStorage"): string | null {
  if (typeof window === "undefined") return null;
  try {
    return window[area].getItem(key);
  } catch {
    return null;
  }
}

export function writeStorage(key: string, value: string, area: StorageArea = "localStorage") {
  if (typeof window === "undefined") return;
  try {
    window[area].setItem(key, value);
  } catch {
    /* ignore quota or blocked storage */
  }
}

export function removeStorage(key: string) {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.removeItem(key);
  } catch {
    /* ignore blocked storage */
  }
}
