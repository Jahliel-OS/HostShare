import { describe, expect, it, vi } from 'vitest';
import type { FileItem } from '../../shared/types';
import {
  DownloadManager,
  selectDownloadTier,
  TRANSFER_ID_HEADER,
} from '../download/manager';
import { MAX_OPFS_FILE_BYTES } from '../download/opfs';
import type { DownloadSink, DownloadTask } from '../download/types';
import { isBrowserPlayableVideo } from '../media';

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
  it('defaults to FSA when available and native streaming otherwise (zero JS RAM fallback)', () => {
    expect(
      selectDownloadTier({ hasFSA: true, hasOPFS: true, availableQuotaBytes: 1_000_000_000 }, 50_000),
    ).toBe('fsa');

    // Without FSA, default mode chooses native browser streaming even when OPFS is present
    // so PDFs and large videos save straight to disk without hidden staging or RAM limits.
    expect(
      selectDownloadTier(
        { hasFSA: false, hasOPFS: true, availableQuotaBytes: 500 * 1024 * 1024 },
        50 * 1024 * 1024,
      ),
    ).toBe('native');

    expect(
      selectDownloadTier({ hasFSA: false, hasOPFS: false, availableQuotaBytes: null }, 1024),
    ).toBe('native');
  });

  it('caps opt-in OPFS fallback to small files with quota headroom', () => {
    expect(
      selectDownloadTier(
        { hasFSA: false, hasOPFS: true, availableQuotaBytes: 500 * 1024 * 1024 },
        10 * 1024 * 1024,
        true,
      ),
    ).toBe('opfs');

    // Larger than MAX_OPFS_FILE_BYTES falls back cleanly to native streaming.
    expect(
      selectDownloadTier(
        { hasFSA: false, hasOPFS: true, availableQuotaBytes: 10_000_000_000 },
        MAX_OPFS_FILE_BYTES + 1,
        true,
      ),
    ).toBe('native');

    // Insufficient quota falls back cleanly to native.
    expect(
      selectDownloadTier(
        { hasFSA: false, hasOPFS: true, availableQuotaBytes: 5 * 1024 * 1024 },
        10 * 1024 * 1024,
        true,
      ),
    ).toBe('native');
  });
});

describe('isBrowserPlayableVideo', () => {
  it('rejects MKV/AVI containers and allows MP4/WebM', () => {
    expect(
      isBrowserPlayableVideo({
        name: 'Urusei Yatsura Ova 06.mkv',
        mime_type: 'video/x-matroska',
        media_type: 'video',
      }),
    ).toBe(false);

    expect(
      isBrowserPlayableVideo({
        name: 'clip.avi',
        mime_type: 'video/x-msvideo',
        media_type: 'video',
      }),
    ).toBe(false);

    expect(
      isBrowserPlayableVideo({
        name: 'Avengers.Endgame.mp4',
        mime_type: 'video/mp4',
        media_type: 'video',
      }),
    ).toBe(true);

    expect(
      isBrowserPlayableVideo({
        name: 'trailer.webm',
        mime_type: 'video/webm',
        media_type: 'video',
      }),
    ).toBe(true);

    expect(
      isBrowserPlayableVideo({
        name: 'Dragon Ball 346.pdf',
        mime_type: 'application/pdf',
        media_type: 'other',
      }),
    ).toBe(false);
  });
});

describe('DownloadManager pause/resume, single-flight deduplication, and fallback', () => {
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
    const seenTransferIds = new Set<string>();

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
        const transferId = headers[TRANSFER_ID_HEADER] ?? '';
        expect(transferId).not.toBe('');
        seenTransferIds.add(transferId);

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
    expect(seenTransferIds.size).toBe(1);
    expect(requestedRanges).toEqual([
      'bytes=0-63',
      'bytes=64-127',
      'bytes=64-127',
      'bytes=128-191',
      'bytes=192-255',
    ]);
    expect(Array.from(mem.buffer)).toEqual(Array.from(payload));
  });

  it('prevents duplicate parallel chunk loops on rapid double-clicks and WebSocket reconnect flaps', async () => {
    const mem = createMemorySink(payload.byteLength, 'fsa');
    let latestTasks: DownloadTask[] = [];
    let sinkCreations = 0;
    let inFlightFetches = 0;
    let maxConcurrentFetches = 0;
    const requestedRanges: string[] = [];

    const manager = new DownloadManager({
      chunkSizeBytes: 64,
      detectCapabilities: async () => {
        await new Promise((r) => setTimeout(r, 15));
        return { hasFSA: true, hasOPFS: false, availableQuotaBytes: null };
      },
      createSink: async () => {
        sinkCreations += 1;
        await new Promise((r) => setTimeout(r, 15));
        return mem.sink;
      },
      fetchImpl: async (_url, init) => {
        inFlightFetches += 1;
        maxConcurrentFetches = Math.max(maxConcurrentFetches, inFlightFetches);
        try {
          const headers = (init?.headers ?? {}) as Record<string, string>;
          const range = headers['Range'] ?? '';
          requestedRanges.push(range);

          // Simulate slight network latency + abort awareness.
          await new Promise<void>((resolve, reject) => {
            const timer = setTimeout(resolve, 15);
            init?.signal?.addEventListener(
              'abort',
              () => {
                clearTimeout(timer);
                reject(new DOMException('Aborted', 'AbortError'));
              },
              { once: true },
            );
          });

          const match = /^bytes=(\d+)-(\d+)$/.exec(range);
          if (!match) {
            throw new Error(`bad range ${range}`);
          }
          const start = Number(match[1]);
          const end = Number(match[2]);
          return new Response(payload.slice(start, end + 1), {
            status: 206,
            headers: { ETag: file.etag },
          });
        } finally {
          inFlightFetches -= 1;
        }
      },
      onChange: (tasks) => {
        latestTasks = tasks;
      },
    });

    // Fire 3 rapid overlapping clicks for the exact same fileId.
    const [id1, id2, id3] = await Promise.all([
      manager.startDownload(file),
      manager.startDownload(file),
      manager.startDownload(file),
    ]);
    expect(id1).toBeTruthy();
    expect(id2).toBe(id1);
    expect(id3).toBe(id1);
    expect(sinkCreations).toBe(1);

    // Wait for first chunk to start, then flap WS offline -> online -> offline -> online rapidly.
    await waitFor(() => requestedRanges.length >= 1);
    manager.setHostOnline(false);
    manager.setHostOnline(true);
    manager.setHostOnline(false);
    manager.setHostOnline(true);

    // Clicking again while downloading must still return the single active task.
    const id4 = await manager.startDownload(file);
    expect(id4).toBe(id1);

    await waitFor(() => latestTasks[0]?.status === 'completed');

    expect(latestTasks).toHaveLength(1);
    expect(sinkCreations).toBe(1);
    expect(maxConcurrentFetches).toBe(1);
    expect(Array.from(mem.buffer)).toEqual(Array.from(payload));
  });

  it('uses native streaming download with ?download=1 when FSA is unavailable (non-secure context / Safari / Firefox)', async () => {
    const triggerNative = vi.fn();
    const fetchImpl = vi.fn();
    let nowMs = 10_000;
    let latestTasks: DownloadTask[] = [];

    const pdfFile: FileItem = {
      id: '660e8400-e29b-41d4-a716-446655440001',
      name: 'Dragon Ball 346.pdf',
      size_bytes: 2_163_923,
      mime_type: 'application/pdf',
      modified_at: '2026-12-28T06:00:00Z',
      etag: '"etag-pdf"',
      has_thumbnail: false,
      media_type: 'other',
    };

    const manager = new DownloadManager({
      now: () => nowMs,
      detectCapabilities: async () => ({
        hasFSA: false,
        hasOPFS: true,
        availableQuotaBytes: 500 * 1024 * 1024,
      }),
      fetchImpl,
      triggerNative,
      onChange: (tasks) => {
        latestTasks = tasks;
      },
    });

    const id1 = await manager.startDownload(pdfFile);
    expect(id1).toBeTruthy();
    expect(triggerNative).toHaveBeenCalledTimes(1);
    expect(triggerNative).toHaveBeenCalledWith(
      '/api/v1/files/660e8400-e29b-41d4-a716-446655440001/content?download=1',
      'Dragon Ball 346.pdf',
    );
    expect(fetchImpl).not.toHaveBeenCalled();
    expect(latestTasks[0]?.tier).toBe('native');

    // Immediate accidental double-click within cooldown is ignored.
    nowMs += 300;
    const id2 = await manager.startDownload(pdfFile);
    expect(id2).toBe(id1);
    expect(triggerNative).toHaveBeenCalledTimes(1);

    // After cooldown expires, user can deliberately download again.
    nowMs += 2000;
    await manager.startDownload(pdfFile);
    expect(triggerNative).toHaveBeenCalledTimes(2);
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

  it('falls back to native download when showSaveFilePicker immediately aborts (webview/headless), but respects deliberate user cancel', async () => {
    const triggerNative = vi.fn();
    let nowMs = 1_000;
    let latestTasks: DownloadTask[] = [];

    // Case 1: Human opens Save-As dialog and cancels after 400ms -> should NOT fall back.
    const cancelMgr = new DownloadManager({
      now: () => nowMs,
      detectCapabilities: async () => ({ hasFSA: true, hasOPFS: false, availableQuotaBytes: null }),
      createSink: async () => {
        nowMs += 400;
        throw new DOMException('The user aborted a request.', 'AbortError');
      },
      triggerNative,
      onChange: (tasks) => {
        latestTasks = tasks;
      },
    });

    const cancelledId = await cancelMgr.startDownload(file);
    expect(cancelledId).toBeNull();
    expect(triggerNative).not.toHaveBeenCalled();
    expect(latestTasks).toHaveLength(0);

    // Case 2: Restricted webview/headless immediately aborts showSaveFilePicker (< 150ms) -> falls back to native.
    const createSinkSpy = vi.fn(async () => {
      nowMs += 5;
      throw new DOMException('The user aborted a request.', 'AbortError');
    });
    const webviewMgr = new DownloadManager({
      now: () => nowMs,
      detectCapabilities: async () => ({ hasFSA: true, hasOPFS: false, availableQuotaBytes: null }),
      createSink: createSinkSpy,
      triggerNative,
      onChange: (tasks) => {
        latestTasks = tasks;
      },
    });

    const fallbackId = await webviewMgr.startDownload(file);
    expect(fallbackId).toBeTruthy();
    expect(createSinkSpy).toHaveBeenCalledTimes(1);
    expect(triggerNative).toHaveBeenCalledTimes(1);
    expect(triggerNative).toHaveBeenCalledWith(
      '/api/v1/files/550e8400-e29b-41d4-a716-446655440000/content?download=1',
      'sample.mp4',
    );
    expect(latestTasks[0]?.tier).toBe('native');

    // Subsequent downloads remember FSA was blocked and go straight to native without retrying createSink.
    nowMs += 2_000;
    await webviewMgr.startDownload(file);
    expect(createSinkSpy).toHaveBeenCalledTimes(1);
    expect(triggerNative).toHaveBeenCalledTimes(2);
  });
});
