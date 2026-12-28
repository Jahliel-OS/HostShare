import { describe, expect, it } from 'vitest';
import type { FileItem } from '../../shared/types';
import { DownloadManager, selectDownloadTier } from '../download/manager';
import type { DownloadSink, DownloadTask } from '../download/types';

function createMemorySink(totalBytes: number, tier: 'fsa' | 'opfs' = 'fsa'): {
  sink: DownloadSink;
  buffer: Uint8Array;
  aborted: () => boolean;
} {
  const buffer = new Uint8Array(totalBytes);
  let wasAborted = false;
  const sink: DownloadSink = {
    tier,
    async write(offset: number, chunk: Uint8Array): Promise<void> {
      buffer.set(chunk, offset);
    },
    async finish(): Promise<boolean> {
      return tier === 'fsa';
    },
    async abort(): Promise<void> {
      wasAborted = true;
    },
  };
  return { sink, buffer, aborted: () => wasAborted };
}

function waitFor(predicate: () => boolean, timeoutMs = 2000): Promise<void> {
  const start = Date.now();
  return new Promise((resolve, reject) => {
    const check = () => {
      if (predicate()) {
        resolve();
        return;
      }
      if (Date.now() - start > timeoutMs) {
        reject(new Error('timed out waiting for download state'));
        return;
      }
      setTimeout(check, 5);
    };
    check();
  });
}

describe('selectDownloadTier', () => {
  it('chooses FSA > OPFS (with quota guard) > native', () => {
    expect(
      selectDownloadTier({ hasFSA: true, hasOPFS: true, availableQuotaBytes: 1_000_000_000 }, 50_000),
    ).toBe('fsa');

    expect(
      selectDownloadTier(
        { hasFSA: false, hasOPFS: true, availableQuotaBytes: 500 * 1024 * 1024 },
        50 * 1024 * 1024,
      ),
    ).toBe('opfs');

    // Quota too small falls back to native.
    expect(
      selectDownloadTier(
        { hasFSA: false, hasOPFS: true, availableQuotaBytes: 20 * 1024 * 1024 },
        50 * 1024 * 1024,
      ),
    ).toBe('native');

    expect(
      selectDownloadTier({ hasFSA: false, hasOPFS: false, availableQuotaBytes: null }, 1024),
    ).toBe('native');
  });
});

describe('DownloadManager pause/resume and ETag mutation safety', () => {
  const payload = new Uint8Array(256);
  for (let i = 0; i < payload.length; i += 1) {
    payload[i] = (i * 7 + 3) & 0xff;
  }

  const file: FileItem = {
    id: '550e8400-e29b-41d4-a716-446655440000',
    name: 'sample.mp4',
    size_bytes: payload.byteLength,
    mime_type: 'video/mp4',
    modified_at: '2026-12-27T20:00:00Z',
    etag: '"etag-abc"',
    has_thumbnail: true,
    media_type: 'video',
  };

  it('auto-pauses on Host disconnect and resumes from exact byte offset on reconnect', async () => {
    const mem = createMemorySink(payload.byteLength, 'fsa');
    let latestTasks: DownloadTask[] = [];
    let fetchCount = 0;
    const requestedRanges: string[] = [];

    let manager!: DownloadManager;
    manager = new DownloadManager({
      chunkSizeBytes: 64,
      detectCapabilities: async () => ({
        hasFSA: true,
        hasOPFS: false,
        availableQuotaBytes: null,
      }),
      createSink: async () => mem.sink,
      fetchImpl: async (_url, init) => {
        fetchCount += 1;
        const headers = (init?.headers ?? {}) as Record<string, string>;
        const range = headers['Range'] ?? '';
        requestedRanges.push(range);
        expect(headers['If-Range']).toBe(file.etag);

        // Simulate Host going offline right after chunk #2 starts.
        if (fetchCount === 2) {
          manager.setHostOnline(false);
          throw new DOMException('Aborted', 'AbortError');
        }

        const match = /^bytes=(\d+)-(\d+)$/.exec(range);
        if (!match) {
          throw new Error(`bad range ${range}`);
        }
        const start = Number(match[1]);
        const end = Number(match[2]);
        const slice = payload.slice(start, end + 1);
        return new Response(slice, {
          status: 206,
          headers: {
            ETag: file.etag,
            'Content-Range': `bytes ${start}-${end}/${payload.byteLength}`,
          },
        });
      },
      onChange: (tasks) => {
        latestTasks = tasks;
      },
    });

    await manager.startDownload(file);
    await waitFor(() => latestTasks[0]?.status === 'paused_offline');

    expect(latestTasks[0]?.bytesReceived).toBe(64);

    // Host comes back online -> manager automatically resumes at bytes=64-127.
    manager.setHostOnline(true);
    await waitFor(() => latestTasks[0]?.status === 'completed');

    expect(latestTasks[0]?.bytesReceived).toBe(256);
    expect(requestedRanges).toEqual([
      'bytes=0-63',
      'bytes=64-127',
      'bytes=64-127',
      'bytes=128-191',
      'bytes=192-255',
    ]);
    expect(Array.from(mem.buffer)).toEqual(Array.from(payload));
  });

  it('discards stale partial bytes and enters mutated state when If-Range returns 200 OK', async () => {
    const mem = createMemorySink(payload.byteLength, 'fsa');
    let latestTasks: DownloadTask[] = [];
    let callNum = 0;

    const manager = new DownloadManager({
      chunkSizeBytes: 64,
      detectCapabilities: async () => ({
        hasFSA: true,
        hasOPFS: false,
        availableQuotaBytes: null,
      }),
      createSink: async () => mem.sink,
      fetchImpl: async () => {
        callNum += 1;
        if (callNum === 1) {
          return new Response(payload.slice(0, 64), {
            status: 206,
            headers: { ETag: file.etag },
          });
        }
        // File edited on disk -> server responds 200 OK with new ETag on Range+If-Range.
        return new Response(payload, {
          status: 200,
          headers: { ETag: '"etag-mutated"' },
        });
      },
      onChange: (tasks) => {
        latestTasks = tasks;
      },
    });

    await manager.startDownload(file);
    await waitFor(() => latestTasks[0]?.status === 'mutated');

    expect(mem.aborted()).toBe(true);
    expect(latestTasks[0]?.notice).toContain('File changed on Host');
  });
});
