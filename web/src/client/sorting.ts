import type { FileItem, WatchedRecord } from '../shared/types';

export type SortMode = 'date' | 'size' | 'watched' | 'random';
export type SortDirection = 'asc' | 'desc';

/**
 * Deterministic 32-bit FNV-1a hash combining a shuffle seed with an opaque file UUID.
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
      case 'date': {
        const diff = Date.parse(a.modified_at) - Date.parse(b.modified_at);
        if (diff !== 0 && !Number.isNaN(diff)) {
          return diff * dir;
        }
        return a.name.localeCompare(b.name);
      }
      case 'size': {
        if (a.size_bytes !== b.size_bytes) {
          return (a.size_bytes - b.size_bytes) * dir;
        }
        return a.name.localeCompare(b.name);
      }
      case 'watched': {
        const aWatched = watchedMap[a.id]?.watched ? 1 : 0;
        const bWatched = watchedMap[b.id]?.watched ? 1 : 0;
        if (aWatched !== bWatched) {
          // Default desc puts unwatched first when asc, or watched first when desc.
          return (aWatched - bWatched) * dir;
        }
        const dateDiff = Date.parse(b.modified_at) - Date.parse(a.modified_at);
        if (dateDiff !== 0 && !Number.isNaN(dateDiff)) {
          return dateDiff;
        }
        return a.name.localeCompare(b.name);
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
