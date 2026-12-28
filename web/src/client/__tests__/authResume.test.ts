import { describe, expect, it, vi } from 'vitest';
import type { FileItem } from '../../shared/types';
import { DownloadManager } from '../download/manager';
import type { DownloadSink, DownloadTask } from '../download/types';

function makeFile(sizeBytes: number): FileItem {
  return {
    id: '550e8400-e29b-41d4-a716-446655440000',
    name: 'movie.mp4',
    size_bytes: sizeBytes,
    mime_type: 'video/mp4',
    modified_at: '2026-12-28T12:00:00Z',
    etag: '"etag-v1"',
    has_thumbnail: true,
    media_type: 'video',
  };
}

describe('DownloadManager 401 unauthorized state preservation', () => {
  it('preserves saved byte offset on 401 and resumes from exact offset after re-auth', async () => {
    const file = makeFile(8);
    const written = new Uint8Array(8);
    let finished = false;
    let aborted = false;

    const sink: DownloadSink = {
      tier: 'fsa',
      write: async (offset, chunk) => {
        written.set(chunk, offset);
      },
      finish: async () => {
        finished = true;
        return true;
      },
      abort: async () => {
        aborted = true;
      },
    };

    let call = 0;
    const ranges: string[] = [];
    const fetchImpl = vi.fn(async (_input: string, init?: RequestInit) => {
      call += 1;
      const headers = new Headers(init?.headers);
      ranges.push(headers.get('Range') ?? '');
      if (call === 1) {
        return new Response(new Uint8Array([1, 2, 3, 4]), {
          status: 206,
          headers: { ETag: '"etag-v1"' },
        });
      }
      if (call === 2) {
        return new Response(JSON.stringify({ error: { code: 'unauthorized', message: 'auth required' } }), {
          status: 401,
        });
      }
      return new Response(new Uint8Array([5, 6, 7, 8]), {
        status: 206,
        headers: { ETag: '"etag-v1"' },
      });
    });

    let latestTasks: DownloadTask[] = [];
    const onAuthRequired = vi.fn();
    const mgr = new DownloadManager({
      chunkSizeBytes: 4,
      fetchImpl,
      detectCapabilities: async () => ({
        hasFSA: true,
        hasOPFS: false,
        availableQuotaBytes: 1024,
      }),
      createSink: async () => sink,
      onAuthRequired,
      onChange: (tasks) => {
        latestTasks = tasks;
      },
    });

    await mgr.startDownload(file);
    await vi.waitFor(() => {
      expect(onAuthRequired).toHaveBeenCalledTimes(1);
    });

    expect(aborted).toBe(false);
    expect(latestTasks[0]?.status).toBe('paused_auth');
    expect(latestTasks[0]?.bytesReceived).toBe(4);

    // Re-authenticate -> manager resumes seamlessly from byte 4.
    mgr.resumeAfterAuth();
    await vi.waitFor(() => {
      expect(latestTasks[0]?.status).toBe('completed');
    });

    expect(finished).toBe(true);
    expect(ranges).toEqual(['bytes=0-3', 'bytes=4-7', 'bytes=4-7']);
    expect(Array.from(written)).toEqual([1, 2, 3, 4, 5, 6, 7, 8]);
  });
});
