import type { FileItem, WatchedRecord } from '../shared/types';
import type { FolderEntry } from './folders';

export type SortMode = 'name' | 'date' | 'size' | 'watched' | 'random';
export type SortDirection = 'asc' | 'desc';

export interface SortPreference {
  mode: SortMode;
  direction: SortDirection;
}

const SORT_PREF_STORAGE_KEY = 'hostshare.client.sortPreference';
const DEFAULT_SORT_PREF: SortPreference = { mode: 'date', direction: 'desc' };
const VALID_MODES: ReadonlySet<string> = new Set(['name', 'date', 'size', 'watched', 'random']);

/**
 * Natural numeric-aware, case-insensitive string comparator so
 * "Episode 2.mkv" sorts before "Episode 10.mkv".
 */
export function compareNatural(a: string, b: string): number {
  return a.localeCompare(b, undefined, { numeric: true, sensitivity: 'base' });
}

export function loadSortPreference(storage?: Pick<Storage, 'getItem'>): SortPreference {
  try {
    const store = storage ?? (typeof window !== 'undefined' ? window.localStorage : undefined);
    const raw = store?.getItem(SORT_PREF_STORAGE_KEY);
    if (!raw) {
      return DEFAULT_SORT_PREF;
    }
    const parsed: unknown = JSON.parse(raw);
    if (typeof parsed !== 'object' || parsed === null) {
      return DEFAULT_SORT_PREF;
    }
    const rec = parsed as Record<string, unknown>;
    const mode = typeof rec['mode'] === 'string' && VALID_MODES.has(rec['mode'])
      ? (rec['mode'] as SortMode)
      : DEFAULT_SORT_PREF.mode;
    const direction: SortDirection =
      rec['direction'] === 'asc' || rec['direction'] === 'desc'
        ? rec['direction']
        : mode === 'name' || mode === 'watched'
          ? 'asc'
          : 'desc';
    return { mode, direction };
  } catch {
    return DEFAULT_SORT_PREF;
  }
}

export function saveSortPreference(
  pref: SortPreference,
  storage?: Pick<Storage, 'setItem'>,
): void {
  try {
    const store = storage ?? (typeof window !== 'undefined' ? window.localStorage : undefined);
    store?.setItem(SORT_PREF_STORAGE_KEY, JSON.stringify(pref));
  } catch {
    // Ignore storage quota or privacy-mode errors.
  }
}

/**
 * Deterministic 32-bit FNV-1a hash combining a shuffle seed with an opaque ID or folder key.
 */
export function deterministicRank(seed: number, id: string): number {
  let h = (2166136261 ^ (seed >>> 0)) >>> 0;
  for (let i = 0; i < id.length; i += 1) {
    h ^= id.charCodeAt(i);
    h = Math.imul(h, 16777619) >>> 0;
  }
  // Final avalanche mix for uniform ordering across similar UUID prefixes.
  h ^= h >>> 16;
  h = Math.imul(h, 0x85ebca6b) >>> 0;
  h ^= h >>> 13;
  h = Math.imul(h, 0xc2b2ae35) >>> 0;
  h ^= h >>> 16;
  return h >>> 0;
}

export function sortFiles(
  files: readonly FileItem[],
  mode: SortMode,
  direction: SortDirection,
  watchedMap: Readonly<Record<string, WatchedRecord>>,
  shuffleSeed: number,
): FileItem[] {
  const copy = [...files];
  const dir = direction === 'asc' ? 1 : -1;

  copy.sort((a, b) => {
    switch (mode) {
      case 'name': {
        const diff = compareNatural(a.name, b.name);
        if (diff !== 0) {
          return diff * dir;
        }
        const exact = a.name.localeCompare(b.name);
        if (exact !== 0) {
          return exact * dir;
        }
        return a.id.localeCompare(b.id) * dir;
      }
      case 'date': {
        const diff = Date.parse(a.modified_at) - Date.parse(b.modified_at);
        if (diff !== 0 && !Number.isNaN(diff)) {
          return diff * dir;
        }
        return compareNatural(a.name, b.name);
      }
      case 'size': {
        if (a.size_bytes !== b.size_bytes) {
          return (a.size_bytes - b.size_bytes) * dir;
        }
        return compareNatural(a.name, b.name);
      }
      case 'watched': {
        const aWatched = watchedMap[a.id]?.watched ? 1 : 0;
        const bWatched = watchedMap[b.id]?.watched ? 1 : 0;
        if (aWatched !== bWatched) {
          // asc puts unwatched first; desc puts watched first.
          return (aWatched - bWatched) * dir;
        }
        const dateDiff = Date.parse(b.modified_at) - Date.parse(a.modified_at);
        if (dateDiff !== 0 && !Number.isNaN(dateDiff)) {
          return dateDiff;
        }
        return compareNatural(a.name, b.name);
      }
      case 'random': {
        const ra = deterministicRank(shuffleSeed, a.id);
        const rb = deterministicRank(shuffleSeed, b.id);
        if (ra !== rb) {
          return ra - rb;
        }
        return a.id.localeCompare(b.id);
      }
    }
  });
  return copy;
}

export function sortFolders(
  folders: readonly FolderEntry[],
  mode: SortMode,
  direction: SortDirection,
  shuffleSeed: number,
): FolderEntry[] {
  const copy = [...folders];
  const dir = direction === 'asc' ? 1 : -1;

  copy.sort((a, b) => {
    switch (mode) {
      case 'name': {
        const diff = compareNatural(a.name, b.name);
        if (diff !== 0) {
          return diff * dir;
        }
        return a.key.localeCompare(b.key) * dir;
      }
      case 'date': {
        const diff = Date.parse(a.latestModifiedAt) - Date.parse(b.latestModifiedAt);
        if (diff !== 0 && !Number.isNaN(diff)) {
          return diff * dir;
        }
        return compareNatural(a.name, b.name);
      }
      case 'size': {
        if (a.totalBytes !== b.totalBytes) {
          return (a.totalBytes - b.totalBytes) * dir;
        }
        return compareNatural(a.name, b.name);
      }
      case 'watched': {
        const aWatched = a.allWatched ? 1 : 0;
        const bWatched = b.allWatched ? 1 : 0;
        if (aWatched !== bWatched) {
          return (aWatched - bWatched) * dir;
        }
        return compareNatural(a.name, b.name);
      }
      case 'random': {
        const ra = deterministicRank(shuffleSeed, a.key);
        const rb = deterministicRank(shuffleSeed, b.key);
        if (ra !== rb) {
          return ra - rb;
        }
        return a.key.localeCompare(b.key);
      }
    }
  });
  return copy;
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) {
    return '0 B';
  }
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let value = bytes;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx += 1;
  }
  const unit = units[idx] ?? 'B';
  if (idx === 0) {
    return `${Math.round(value)} ${unit}`;
  }
  return `${value >= 100 ? value.toFixed(0) : value.toFixed(1)} ${unit}`;
}

export function formatDateShort(iso: string): string {
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) {
    return iso;
  }
  return new Intl.DateTimeFormat(undefined, {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
  }).format(new Date(ts));
}
