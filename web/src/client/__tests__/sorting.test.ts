import { describe, expect, it } from 'vitest';
import type { FileItem, WatchedRecord } from '../../shared/types';
import type { FolderEntry } from '../folders';
import {
  compareNatural,
  formatBytes,
  loadSortPreference,
  saveSortPreference,
  sortFiles,
  sortFolders,
} from '../sorting';

const sampleFiles: FileItem[] = [
  {
    id: '11111111-1111-4111-8111-111111111111',
    name: 'Episode 10.mkv',
    size_bytes: 5_000_000,
    mime_type: 'video/x-matroska',
    modified_at: '2026-12-20T10:00:00Z',
    etag: '"etag-1"',
    has_thumbnail: false,
    media_type: 'video',
  },
  {
    id: '22222222-2222-4222-8222-222222222222',
    name: 'Episode 2.mkv',
    size_bytes: 120_000,
    mime_type: 'video/x-matroska',
    modified_at: '2026-12-27T12:00:00Z',
    etag: '"etag-2"',
    has_thumbnail: false,
    media_type: 'video',
  },
  {
    id: '33333333-3333-4333-8333-333333333333',
    name: 'episode 1.mkv',
    size_bytes: 25_000_000,
    mime_type: 'video/x-matroska',
    modified_at: '2026-12-24T08:00:00Z',
    etag: '"etag-3"',
    has_thumbnail: false,
    media_type: 'video',
  },
];

describe('compareNatural & sortFiles', () => {
  it('sorts naturally A-Z and Z-A so Episode 2 precedes Episode 10', () => {
    expect(compareNatural('Episode 2.mkv', 'Episode 10.mkv')).toBeLessThan(0);
    expect(compareNatural('Chapter 2.pdf', 'Chapter 10.pdf')).toBeLessThan(0);

    const asc = sortFiles(sampleFiles, 'name', 'asc', {}, 1);
    expect(asc.map((f) => f.name)).toEqual([
      'episode 1.mkv',
      'Episode 2.mkv',
      'Episode 10.mkv',
    ]);

    const desc = sortFiles(sampleFiles, 'name', 'desc', {}, 1);
    expect(desc.map((f) => f.name)).toEqual([
      'Episode 10.mkv',
      'Episode 2.mkv',
      'episode 1.mkv',
    ]);
  });

  it('sorts by date descending and ascending', () => {
    const desc = sortFiles(sampleFiles, 'date', 'desc', {}, 1);
    expect(desc.map((f) => f.name)).toEqual([
      'Episode 2.mkv',
      'episode 1.mkv',
      'Episode 10.mkv',
    ]);

    const asc = sortFiles(sampleFiles, 'date', 'asc', {}, 1);
    expect(asc.map((f) => f.name)).toEqual([
      'Episode 10.mkv',
      'episode 1.mkv',
      'Episode 2.mkv',
    ]);
  });

  it('sorts by size descending and ascending', () => {
    const desc = sortFiles(sampleFiles, 'size', 'desc', {}, 1);
    expect(desc.map((f) => f.name)).toEqual([
      'episode 1.mkv',
      'Episode 10.mkv',
      'Episode 2.mkv',
    ]);

    const asc = sortFiles(sampleFiles, 'size', 'asc', {}, 1);
    expect(asc.map((f) => f.name)).toEqual([
      'Episode 2.mkv',
      'Episode 10.mkv',
      'episode 1.mkv',
    ]);
  });

  it('sorts by per-user watched status', () => {
    const watched: Record<string, WatchedRecord> = {
      '22222222-2222-4222-8222-222222222222': {
        file_id: '22222222-2222-4222-8222-222222222222',
        watched: true,
        position_seconds: 0,
        updated_at: '2026-12-27T13:00:00Z',
      },
    };
    const unwatchedFirst = sortFiles(sampleFiles, 'watched', 'asc', watched, 1);
    expect(unwatchedFirst[2]?.name).toBe('Episode 2.mkv');

    const watchedFirst = sortFiles(sampleFiles, 'watched', 'desc', watched, 1);
    expect(watchedFirst[0]?.name).toBe('Episode 2.mkv');
  });

  it('produces deterministic random ordering for the same seed and changes across seeds', () => {
    const runA = sortFiles(sampleFiles, 'random', 'desc', {}, 42).map((f) => f.id);
    const runB = sortFiles(sampleFiles, 'random', 'desc', {}, 42).map((f) => f.id);
    expect(runA).toEqual(runB);

    const seenOrders = new Set<string>();
    for (let seed = 1; seed <= 12; seed += 1) {
      seenOrders.add(sortFiles(sampleFiles, 'random', 'desc', {}, seed).map((f) => f.id).join(','));
    }
    expect(seenOrders.size).toBeGreaterThan(1);
  });
});

describe('sortFolders', () => {
  const sampleFolders: FolderEntry[] = [
    {
      key: 'dir:1:Season 10',
      name: 'Season 10',
      rootId: 1,
      rootName: 'Anime',
      relDir: 'Season 10',
      itemCount: 5,
      subfolderCount: 0,
      totalBytes: 500,
      latestModifiedAt: '2026-12-20T00:00:00Z',
      allWatched: false,
    },
    {
      key: 'dir:1:Season 2',
      name: 'Season 2',
      rootId: 1,
      rootName: 'Anime',
      relDir: 'Season 2',
      itemCount: 12,
      subfolderCount: 1,
      totalBytes: 2000,
      latestModifiedAt: '2026-12-28T00:00:00Z',
      allWatched: true,
    },
    {
      key: 'dir:1:season 1',
      name: 'season 1',
      rootId: 1,
      rootName: 'Anime',
      relDir: 'season 1',
      itemCount: 8,
      subfolderCount: 0,
      totalBytes: 1000,
      latestModifiedAt: '2026-12-24T00:00:00Z',
      allWatched: false,
    },
  ];

  it('sorts folders naturally A-Z and Z-A', () => {
    expect(sortFolders(sampleFolders, 'name', 'asc', 1).map((f) => f.name)).toEqual([
      'season 1',
      'Season 2',
      'Season 10',
    ]);
    expect(sortFolders(sampleFolders, 'name', 'desc', 1).map((f) => f.name)).toEqual([
      'Season 10',
      'Season 2',
      'season 1',
    ]);
  });

  it('sorts folders by total size and latest date', () => {
    expect(sortFolders(sampleFolders, 'size', 'desc', 1).map((f) => f.name)).toEqual([
      'Season 2',
      'season 1',
      'Season 10',
    ]);
    expect(sortFolders(sampleFolders, 'date', 'asc', 1).map((f) => f.name)).toEqual([
      'Season 10',
      'season 1',
      'Season 2',
    ]);
  });
});

describe('sort preference persistence', () => {
  it('saves and loads sort preference from storage and falls back safely on invalid values', () => {
    const bag = new Map<string, string>();
    const mockStorage = {
      getItem: (k: string) => bag.get(k) ?? null,
      setItem: (k: string, v: string) => {
        bag.set(k, v);
      },
    };

    expect(loadSortPreference(mockStorage)).toEqual({ mode: 'date', direction: 'desc' });

    saveSortPreference({ mode: 'name', direction: 'asc' }, mockStorage);
    expect(loadSortPreference(mockStorage)).toEqual({ mode: 'name', direction: 'asc' });

    saveSortPreference({ mode: 'name', direction: 'desc' }, mockStorage);
    expect(loadSortPreference(mockStorage)).toEqual({ mode: 'name', direction: 'desc' });

    mockStorage.setItem('hostshare.client.sortPreference', '{corrupt-json');
    expect(loadSortPreference(mockStorage)).toEqual({ mode: 'date', direction: 'desc' });
  });
});

describe('formatBytes', () => {
  it('formats 0-byte, KB, MB, and GB values cleanly', () => {
    expect(formatBytes(0)).toBe('0 B');
    expect(formatBytes(512)).toBe('512 B');
    expect(formatBytes(1024 * 1024)).toBe('1.0 MB');
    expect(formatBytes(2.5 * 1024 * 1024 * 1024)).toBe('2.5 GB');
  });
});
