/** Notification channel rules shared by the settings form and its tests. */

/** Events of a new channel. Same list as defaultChannelEvents on the server (internal/api/notifications.go). */
export const DEFAULT_CHANNEL_EVENTS = [
  "deploy.failed",
  "deploy.crashed",
  "service.unhealthy",
  "alert.*",
  "volume.limit_exceeded",
  "node.disk_critical",
  "usage.threshold_reached",
  "usage.limit_reached",
  "serverbackup.failed",
  "serverbackup.stale",
];

/** The events a failed backup really emits. The old "backup.failed" name was never emitted. */
export const BACKUP_FAILED_EVENTS = ["volume.backup.failed", "dbbackup.failed"];
const LEGACY_BACKUP_FAILED = "backup.failed";

/** Whether every event of a preset is subscribed. */
export function presetOn(list: string[], values: string[]): boolean {
  if (values === BACKUP_FAILED_EVENTS && list.includes(LEGACY_BACKUP_FAILED)) return true;
  return values.every((v) => list.includes(v));
}

/** Adds the missing events of a preset, or removes all of them when the preset is on. */
export function togglePreset(list: string[], values: string[]): string[] {
  const drop = values === BACKUP_FAILED_EVENTS ? [...values, LEGACY_BACKUP_FAILED] : values;
  if (presetOn(list, values)) return list.filter((x) => !drop.includes(x));
  return [...list, ...values.filter((v) => !list.includes(v))];
}

// Same rules as the server (internal/notify/telegram.go).
export const validBotToken = (s: string) => /^[0-9]{3,20}:[A-Za-z0-9_-]{20,100}$/.test(s);
export const validChatId = (s: string) => /^(-?[1-9][0-9]{0,18}|@[A-Za-z][A-Za-z0-9_]{3,31})$/.test(s);
export const validTopicId = (s: string) => /^[1-9][0-9]{0,9}$/.test(s) && Number(s) <= 2147483647;
