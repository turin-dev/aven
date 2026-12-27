import type { Appearance } from "../api";

export function parseMockAppearance(value: unknown): Appearance | undefined {
  if (!value || typeof value !== "object") return undefined;
  const { theme, mode } = value as Partial<Appearance>;
  if ((theme === "classic" || theme === "railway") && (mode === "system" || mode === "light" || mode === "dark")) {
    return { theme, mode };
  }
  return undefined;
}

export function createMockAppearances(storage = () => window.localStorage) {
  const fallback = new Map<string, Appearance>();
  const storageKey = (userID: string, kind: "explicit" | "initial") => `aven.mock.appearance.${kind}.${userID}`;

  function read(key: string): Appearance | undefined {
    const pending = fallback.get(key);
    if (pending) return pending;
    try {
      const raw = storage().getItem(key);
      return raw === null ? undefined : parseMockAppearance(JSON.parse(raw));
    } catch {
      return undefined;
    }
  }

  function get(userID: string) {
    return read(storageKey(userID, "explicit")) ?? read(storageKey(userID, "initial"));
  }

  function set(userID: string, input: Appearance, onlyIfUnset = false): Appearance {
    if (onlyIfUnset) {
      const current = get(userID);
      if (current) return current;
    }
    // A manual choice takes precedence even when a different tab is still importing.
    const target = storageKey(userID, onlyIfUnset ? "initial" : "explicit");
    try {
      storage().setItem(target, JSON.stringify(input));
      fallback.delete(target);
    } catch {
      fallback.set(target, input);
    }
    return onlyIfUnset ? get(userID) ?? input : input;
  }

  return { get, set };
}
