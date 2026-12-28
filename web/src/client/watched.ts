import type { WatchedRecord } from '../shared/types';

const USERNAME_KEY = 'hostshare:username';
const WATCHED_PREFIX = 'hostshare:watched:';

export function normalizeUsername(raw: string): string {
  const cleaned = raw.trim().replace(/\s+/g, ' ').slice(0, 64);
  return cleaned || 'guest';
}

export function loadStoredUsername(): string {
  try {
    const saved = window.localStorage.getItem(USERNAME_KEY);
    return normalizeUsername(saved ?? 'guest');
  } catch {
    return 'guest';
  }
}

export function saveStoredUsername(username: string): string {
  const normalized = normalizeUsername(username);
  try {
    window.localStorage.setItem(USERNAME_KEY, normalized);
  } catch {
    // Ignore private-mode storage quota errors.
  }
  return normalized;
}

export function loadLocalWatched(username: string): Record<string, WatchedRecord> {
  try {
    const raw = window.localStorage.getItem(WATCHED_PREFIX + normalizeUsername(username));
    if (!raw) {
      return {};
    }
    const parsed = JSON.parse(raw) as unknown;
    if (typeof parsed !== 'object' || parsed === null) {
      return {};
    }
    return parsed as Record<string, WatchedRecord>;
  } catch {
    return {};
  }
}

export function saveLocalWatched(
  username: string,
  records: Readonly<Record<string, WatchedRecord>>,
): void {
  try {
    window.localStorage.setItem(
      WATCHED_PREFIX + normalizeUsername(username),
      JSON.stringify(records),
    );
  } catch {
    // Ignore storage quota errors.
  }
}

export function mergeWatchedRecords(
  local: Readonly<Record<string, WatchedRecord>>,
  remote: readonly WatchedRecord[],
): Record<string, WatchedRecord> {
  const merged: Record<string, WatchedRecord> = { ...local };
  for (const item of remote) {
    const prev = merged[item.file_id];
    if (!prev || Date.parse(item.updated_at) >= Date.parse(prev.updated_at)) {
      merged[item.file_id] = item;
    }
  }
  return merged;
}
