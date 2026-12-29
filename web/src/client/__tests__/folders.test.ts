import { describe, expect, it } from 'vitest';
import type { FileItem, WatchedRecord } from '../../shared/types';
import {
  ALL_SHARES_LOCATION,
  formatFileFolderPath,
  normalizeRelDir,
  parseLocationFromSearch,
  resolveFolderView,
  serializeLocationToSearch,
} from '../folders';

function makeFile(overrides: Partial<FileItem> & { id: string; name: string }): FileItem {
  return {
    size_bytes: 1000,
    mime_type: 'application/pdf',
    modified_at: '2026-12-27T12:00:00Z',
    etag: `"etag-${overrides.id}"`,
    has_thumbnail: false,
    media_type: 'other',
    root_id: 1,
    root_name: 'Manga',
    rel_dir: '',
    ...overrides,
  };
}

const multiRootCatalog: FileItem[] = [
  makeFile({
    id: 'f-1',
    name: 'README.txt',
    root_id: 1,
    root_name: 'Manga',
    rel_dir: '',
    size_bytes: 100,
    modified_at: '2026-12-21T10:00:00Z',
  }),
  makeFile({
    id: 'f-2',
    name: 'Chapter 10.pdf',
    root_id: 1,
    root_name: 'Manga',
    rel_dir: 'Dragon Ball',
    size_bytes: 2000,
    modified_at: '2026-12-25T10:00:00Z',
  }),
  makeFile({
    id: 'f-3',
    name: 'Chapter 2.pdf',
    root_id: 1,
    root_name: 'Manga',
    rel_dir: 'Dragon Ball',
    size_bytes: 1500,
    modified_at: '2026-12-26T10:00:00Z',
  }),
  makeFile({
    id: 'f-4',
    name: 'Episode 2.mkv',
    root_id: 2,
    root_name: 'Anime',
    rel_dir: 'Urusei Yatsura/OVAs',
    size_bytes: 50_000,
    mime_type: 'video/x-matroska',
    media_type: 'video',
    modified_at: '2026-12-28T10:00:00Z',
  }),
  makeFile({
    id: 'f-5',
    name: 'Episode 10.mkv',
    root_id: 2,
    root_name: 'Anime',
    rel_dir: 'Urusei Yatsura/OVAs',
    size_bytes: 60_000,
    mime_type: 'video/x-matroska',
    media_type: 'video',
    modified_at: '2026-12-29T10:00:00Z',
  }),
];

describe('normalizeRelDir & URL query serialization', () => {
  it('normalizes slashes and strips dot / parent traversal segments', () => {
    expect(normalizeRelDir('')).toBe('');
    expect(normalizeRelDir('/')).toBe('');
    expect(normalizeRelDir('Dragon Ball\\Arc 1/')).toBe('Dragon Ball/Arc 1');
    expect(normalizeRelDir('../secret/../../Dragon Ball/./OVAs')).toBe('secret/Dragon Ball/OVAs');
  });

  it('round-trips folder locations via URL query strings cleanly', () => {
    expect(serializeLocationToSearch(ALL_SHARES_LOCATION)).toBe('');
    expect(parseLocationFromSearch('')).toEqual(ALL_SHARES_LOCATION);

    const nested = { rootId: 2, relDir: 'Urusei Yatsura/OVAs' };
    const qs = serializeLocationToSearch(nested);
    expect(qs).toContain('root=2');
    expect(parseLocationFromSearch(qs)).toEqual(nested);

    const rootOnly = { rootId: 1, relDir: '' };
    expect(parseLocationFromSearch(serializeLocationToSearch(rootOnly))).toEqual(rootOnly);
  });
});

describe('resolveFolderView (multi-root hierarchy)', () => {
  it('lists shared roots at All Shares with recursive item counts and total sizes', () => {
    const view = resolveFolderView(multiRootCatalog, ALL_SHARES_LOCATION);
    expect(view.hasMultipleRoots).toBe(true);
    expect(view.files).toHaveLength(0);
    expect(view.parentLocation).toBeNull();
    expect(view.breadcrumbs.map((b) => b.label)).toEqual(['All Shares']);

    const byName = new Map(view.folders.map((f) => [f.name, f]));
    expect(byName.get('Manga')?.itemCount).toBe(3);
    expect(byName.get('Manga')?.totalBytes).toBe(3600);
    expect(byName.get('Manga')?.subfolderCount).toBe(1);

    expect(byName.get('Anime')?.itemCount).toBe(2);
    expect(byName.get('Anime')?.totalBytes).toBe(110_000);
    expect(byName.get('Anime')?.subfolderCount).toBe(1);
  });

  it('navigates into a shared root and nested subfolders with accurate breadcrumbs and Up parent', () => {
    const inManga = resolveFolderView(multiRootCatalog, { rootId: 1, relDir: '' });
    expect(inManga.breadcrumbs.map((b) => b.label)).toEqual(['All Shares', 'Manga']);
    expect(inManga.parentLocation).toEqual(ALL_SHARES_LOCATION);
    expect(inManga.folders.map((f) => f.name)).toEqual(['Dragon Ball']);
    expect(inManga.folders[0]?.itemCount).toBe(2);
    expect(inManga.folders[0]?.totalBytes).toBe(3500);
    expect(inManga.files.map((f) => f.name)).toEqual(['README.txt']);

    const inOvas = resolveFolderView(multiRootCatalog, {
      rootId: 2,
      relDir: 'Urusei Yatsura/OVAs',
    });
    expect(inOvas.breadcrumbs.map((b) => b.label)).toEqual([
      'All Shares',
      'Anime',
      'Urusei Yatsura',
      'OVAs',
    ]);
    expect(inOvas.parentLocation).toEqual({ rootId: 2, relDir: 'Urusei Yatsura' });
    expect(inOvas.folders).toHaveLength(0);
    expect(inOvas.files.map((f) => f.name)).toEqual(['Episode 2.mkv', 'Episode 10.mkv']);
  });

  it('walks up to the nearest valid ancestor when a deep folder is deleted', () => {
    const view = resolveFolderView(multiRootCatalog, {
      rootId: 2,
      relDir: 'Urusei Yatsura/DeletedSeason/Ep1',
    });
    expect(view.effectiveLocation).toEqual({ rootId: 2, relDir: 'Urusei Yatsura' });
    expect(view.folders.map((f) => f.name)).toEqual(['OVAs']);
  });

  it('computes folder allWatched flag and relative folder badges for search results', () => {
    const watched: Record<string, WatchedRecord> = {
      'f-4': { file_id: 'f-4', watched: true, position_seconds: 0, updated_at: '2026-12-29T00:00:00Z' },
      'f-5': { file_id: 'f-5', watched: true, position_seconds: 0, updated_at: '2026-12-29T00:00:00Z' },
    };
    const top = resolveFolderView(multiRootCatalog, ALL_SHARES_LOCATION, watched);
    const animeFolder = top.folders.find((f) => f.name === 'Anime');
    const mangaFolder = top.folders.find((f) => f.name === 'Manga');
    expect(animeFolder?.allWatched).toBe(true);
    expect(mangaFolder?.allWatched).toBe(false);

    const ep2 = multiRootCatalog.find((f) => f.id === 'f-4')!;
    expect(formatFileFolderPath(ep2, true, top.rootDisplayNames)).toBe(
      'Anime / Urusei Yatsura / OVAs',
    );
  });
});

describe('resolveFolderView (single-root hierarchy)', () => {
  const singleRootFiles = multiRootCatalog.filter((f) => f.root_id === 1);

  it('shows subfolders alongside root files directly at top level without extra wrapper click', () => {
    const top = resolveFolderView(singleRootFiles, ALL_SHARES_LOCATION);
    expect(top.hasMultipleRoots).toBe(false);
    expect(top.breadcrumbs.map((b) => b.label)).toEqual(['All Shares']);
    expect(top.parentLocation).toBeNull();
    expect(top.folders.map((f) => f.name)).toEqual(['Dragon Ball']);
    expect(top.files.map((f) => f.name)).toEqual(['README.txt']);

    const nested = resolveFolderView(singleRootFiles, { rootId: 1, relDir: 'Dragon Ball' });
    expect(nested.breadcrumbs.map((b) => b.label)).toEqual(['All Shares', 'Dragon Ball']);
    expect(nested.parentLocation).toEqual(ALL_SHARES_LOCATION);
    expect(nested.files.map((f) => f.name)).toEqual(['Chapter 10.pdf', 'Chapter 2.pdf']);
  });
});
