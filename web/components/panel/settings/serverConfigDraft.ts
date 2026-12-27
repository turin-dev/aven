import type { ServerConfigEntry } from "@/lib/api";
import { t } from "@/lib/i18n";
import { isIPv4, isIPv6, isIPOrCIDR, isLabel, isPort } from "../networking/validate";
import { knownFields, type ConfigFieldSpec } from "./serverConfigFields";

// Missing from the map = untouched, null = remove the line, "" = write an empty value.
export type ConfigDraft = ReadonlyMap<string, string | null>;
export const validKey = (name: string) => /^[A-Z][A-Z0-9_]{0,127}$/.test(name);

export function customEntry(name: string): ServerConfigEntry {
  // Same fallback as lookupKey in internal/selfhost/envfile.go. Catalog entries use the API's secret flag.
  return { name, group: "other", set: false, fixed: false, pending: false, secret: /PASSWORD|SECRET|TOKEN|_KEY$/.test(name) };
}

export function fileValue(entry: ServerConfigEntry): string | null {
  return entry.set && !entry.secret ? (entry.value ?? "") : null;
}

export function flagEnabled(mode: ConfigFieldSpec["flag"], value: string | null) {
  return mode === "one" ? value === "1" : !!value;
}

export function flagValue(entry: ServerConfigEntry, mode: ConfigFieldSpec["flag"], enabled: boolean) {
  const original = fileValue(entry);
  if (flagEnabled(mode, original) === enabled) return original;
  return enabled ? "1" : null;
}

export function editConfig(draft: ConfigDraft, entry: ServerConfigEntry, value: string | null, sending?: ConfigDraft | null): ConfigDraft {
  const next = new Map(draft);
  const matchesFile = value === null ? !entry.set : !entry.secret && value === fileValue(entry);
  // An edit back to the old file value is still an edit if a different value is on its way to the server.
  if (matchesFile && !sending?.has(entry.name)) next.delete(entry.name);
  else next.set(entry.name, value);
  return next;
}

export function configPatch(draft: ConfigDraft) {
  const set: Record<string, string> = {};
  const unset: string[] = [];
  for (const [key, value] of draft) {
    if (value === null) unset.push(key);
    else set[key] = value;
  }
  return { set, unset };
}

export function afterConfigSave(current: ConfigDraft, submitted: ConfigDraft): ConfigDraft {
  const next = new Map(current);
  for (const [key, value] of submitted) {
    if (next.get(key) === value) next.delete(key);
  }
  return next;
}

// selfUpdateInterval accepts Go durations of at least a minute, or case-insensitive "off".
const minuteNanos = 60_000_000_000n;
const nanos: Record<string, bigint> = {
  ns: 1n,
  us: 1000n,
  µs: 1000n,
  μs: 1000n,
  ms: 1_000_000n,
  s: 1_000_000_000n,
  m: minuteNanos,
  h: 3_600_000_000_000n,
};
function validInterval(value: string) {
  if (value.toLowerCase() === "off") return true;
  const duration = value.replace(/^\+/, "");
  const parts = Array.from(duration.matchAll(/(\d+(?:\.\d*)?|\.\d+)(ns|us|µs|μs|ms|s|m|h)/g));
  if (parts.map((part) => part[0]).join("") !== duration) return false;
  let total = 0n;
  for (const [, amount, unit] of parts) {
    if (!amount || !unit) return false;
    const scale = nanos[unit];
    if (scale === undefined) return false;
    const [whole, fraction = ""] = amount.split(".");
    const fractionalNanos = fraction ? (BigInt(fraction) * scale) / 10n ** BigInt(fraction.length) : 0n;
    total += BigInt(whole || "0") * scale + fractionalNanos;
  }
  return total >= minuteNanos && total <= 0x7fff_ffff_ffff_ffffn;
}

function validPublicUrl(value: string) {
  if (!/^https?:\/\/[^/\s]/.test(value) || /\s/.test(value)) return false;
  try {
    return !!new URL(value).hostname;
  } catch {
    return false;
  }
}

export function configError(entry: ServerConfigEntry, value: string | null): string | null {
  if (entry.fixed || !validKey(entry.name)) return t("이 설정은 읽기 전용입니다.");
  if (value === null) return entry.name === "AVEN_ADMIN_PASSWORD" ? t("관리자 비밀번호는 해제할 수 없습니다.") : null;
  if (/[\r\n\0]/.test(value)) return t("줄바꿈이나 널 문자를 사용할 수 없습니다.");
  if (value.includes("\\")) return t("값에 역슬래시를 사용할 수 없습니다.");
  if (value !== value.trim()) return t("값의 앞뒤 공백을 제거하세요.");
  if (value.length >= 2 && /^["']/.test(value) && value.at(-1) === value[0]) return t("값을 감싼 따옴표를 제거하세요.");
  if (entry.name === "AVEN_ADMIN_PASSWORD" && new TextEncoder().encode(value).length < 8) return t("8자 이상이어야 합니다.");
  if (value === "") return null;
  const field = knownFields.get(entry.name)?.field;
  if (field?.customInterval) return validInterval(value) ? null : t("1분 이상의 기간(예: 30m, 2h30m)이나 off를 입력하세요.");
  if (field?.inputMode === "numeric" && !isPort(value)) return t("1부터 65535 사이의 포트 번호를 입력하세요.");
  switch (entry.name) {
    case "AVEN_PUBLIC_URL":
      return validPublicUrl(value) ? null : t("http:// 또는 https://로 시작하는 주소를 입력하세요.");
    case "AVEN_BASE_DOMAIN": {
      const domain = value.toLowerCase().replace(/^\./, "");
      return domain.length <= 253 && domain.split(".").every(isLabel) ? null : t("example.com처럼 도메인 이름만 입력하세요.");
    }
    case "AVEN_LISTEN": {
      const address = /^(?:\[[^\]\s]+\]|[^:\s]*):(\d+)$/.exec(value);
      return address?.[1] && isPort(address[1]) ? null : t("host:port 형식으로 입력하세요 (예: 127.0.0.1:7070).");
    }
    case "AVEN_TRUSTED_PROXIES":
      return value
        .split(",")
        .map((ip) => ip.trim())
        .filter(Boolean)
        .every(isIPOrCIDR)
        ? null
        : t("프록시 IP 또는 CIDR을 쉼표로 구분하세요.");
    case "AVEN_PUBLIC_IPV4":
      return isIPv4(value) ? null : t("올바른 IPv4 주소를 입력하세요.");
    case "AVEN_PUBLIC_IPV6":
      return isIPv6(value) && !value.startsWith("[") ? null : t("올바른 IPv6 주소를 입력하세요.");
    default:
      return null;
  }
}
