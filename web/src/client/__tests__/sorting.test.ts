import { describe, expect, it } from 'vitest';
import type { FileItem, WatchedRecord } from '../../shared/types';
import { formatBytes, sortFiles } from '../sorting';

const sampleFiles: FileItem[] = [
  {
    id: '11111111-1111-4111-8111-111111111111',
    name: 'beta_clip.mp4',
    size_bytes: 5_000_000,
    mime_type: 'video/mp4',
    modified_at: '2026-12-20T10:00:00Z',
    etag: '"etag-1"',
    has_thumbnail: true,
    media_type: 'video',
  },
  {
    id: '22222222-2222-4222-8222-222222222222',
    name: 'alpha_photo.png',
    size_bytes: 120_000,
    mime_type: 'image/png',
    modified_at: '2026-12-27T12:00:00Z',
    etag: '"etag-2"',
    has_thumbnail: true,
    media_type: 'image',
  },
  {
    id: '33333333-3333-4333-8333-333333333333',
    name: 'gamma_archive.zip',
    size_bytes: 25_000_000,
    mime_type: 'application/zip',
    modified_at: '2026-12-24T08:00:00Z',
    etag: '"etag-3"',
    has_thumbnail: false,
    media_type: 'other',
  },
];

describe('sortFiles', () => {
  it('sorts by date descending and ascending', () => {
    const desc = sortFiles(sampleFiles, 'date', 'desc', {}, 1);
    expect(desc.map((f) => f.name)).toEqual([
      'alpha_photo.png',
      'gamma_archive.zip',
      'beta_clip.mp4',
    ]);

    const asc = sortFiles(sampleFiles, 'date', 'asc', {}, 1);
    expect(asc.map((f) => f.name)).toEqual([
      'beta_clip.mp4',
      'gamma_archive.zip',
      'alpha_photo.png',
    ]);
  });

  it('sorts by size descending and ascending', () => {
    const desc = sortFiles(sampleFiles, 'size', 'desc', {}, 1);
    expect(desc.map((f) => f.name)).toEqual([
      'gamma_archive.zip',
      'beta_clip.mp4',
      'alpha_photo.png',
    ]);

    const asc = sortFiles(sampleFiles, 'size', 'asc', {}, 1);
    expect(asc.map((f) => f.name)).toEqual([
      'alpha_photo.png',
      'beta_clip.mp4',
      'gamma_archive.zip',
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
    expect(unwatchedFirst[2]?.name).toBe('alpha_photo.png');

    const watchedFirst = sortFiles(sampleFiles, 'watched', 'desc', watched, 1);
    expect(watchedFirst[0]?.name).toBe('alpha_photo.png');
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

describe('formatBytes', () => {
  it('formats 0-byte, KB, MB, and GB values cleanly', () => {
    expect(formatBytes(0)).toBe('0 B');
    expect(formatBytes(512)).toBe('512 B');
    expect(formatBytes(1024 * 1024)).toBe('1.0 MB');
    expect(formatBytes(2.5 * 1024 * 1024 * 1024)).toBe('2.5 GB');
  });
});
