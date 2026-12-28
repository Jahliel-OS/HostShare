import { fileContentUrl } from '../../shared/api';
import type { FileItem } from '../../shared/types';
import { createFSASink, isFSASupported } from './fsa';
import { triggerNativeDownload } from './native';
import {
  createOPFSSink,
  estimateAvailableQuotaBytes,
  hasEnoughOPFSQuota,
  isOPFSSupported,
} from './opfs';
import type {
  BrowserCapabilities,
  DownloadSink,
  DownloadTask,
  DownloadTier,
  FetchLike,
} from './types';

export const DEFAULT_CHUNK_BYTES = 1024 * 1024; // 1 MiB chunks

export function selectDownloadTier(caps: BrowserCapabilities, sizeBytes: number): DownloadTier {
  if (caps.hasFSA) {
    return 'fsa';
  }
  if (caps.hasOPFS && hasEnoughOPFSQuota(sizeBytes, caps.availableQuotaBytes)) {
    return 'opfs';
  }
  return 'native';
}

export interface DownloadManagerOptions {
  chunkSizeBytes?: number;
  fetchImpl?: FetchLike;
  detectCapabilities?: () => Promise<BrowserCapabilities>;
  createSink?: (tier: DownloadTier, taskId: string, file: FileItem) => Promise<DownloadSink>;
  triggerNative?: (url: string, fileName: string) => void;
  onAuthRequired?: () => void;
  onChange: (tasks: DownloadTask[]) => void;
}

interface ActiveEntry {
  task: DownloadTask;
  sink: DownloadSink | null;
  controller: AbortController | null;
  running: boolean;
}

export class DownloadManager {
  private readonly chunkSize: number;
  private readonly fetchImpl: FetchLike;
  private readonly detectCapabilities: () => Promise<BrowserCapabilities>;
  private readonly createSink: (
    tier: DownloadTier,
    taskId: string,
    file: FileItem,
  ) => Promise<DownloadSink>;
  private readonly triggerNative: (url: string, fileName: string) => void;
  private readonly onAuthRequired?: () => void;
  private readonly onChange: (tasks: DownloadTask[]) => void;

  private readonly entries = new Map<string, ActiveEntry>();
  private hostOnline = true;
  private seq = 0;

  constructor(opts: DownloadManagerOptions) {
    this.chunkSize = opts.chunkSizeBytes ?? DEFAULT_CHUNK_BYTES;
    this.fetchImpl = opts.fetchImpl ?? ((input, init) => fetch(input, init));
    this.detectCapabilities =
      opts.detectCapabilities ??
      (async () => ({
        hasFSA: isFSASupported(),
        hasOPFS: isOPFSSupported(),
        availableQuotaBytes: await estimateAvailableQuotaBytes(),
      }));
    this.createSink =
      opts.createSink ??
      (async (tier, taskId, file) => {
        if (tier === 'fsa') {
          return createFSASink(file.name);
        }
        return createOPFSSink(taskId, file.name);
      });
    this.triggerNative = opts.triggerNative ?? triggerNativeDownload;
    this.onAuthRequired = opts.onAuthRequired;
    this.onChange = opts.onChange;
  }

  getTasks(): DownloadTask[] {
    return Array.from(this.entries.values(), (e) => ({ ...e.task }));
  }

  setHostOnline(online: boolean): void {
    const wasOnline = this.hostOnline;
    this.hostOnline = online;

    if (!online) {
      let changed = false;
      for (const entry of this.entries.values()) {
        if (entry.task.status === 'downloading') {
          entry.task.status = 'paused_offline';
          entry.task.notice = 'Host offline — download paused and will resume automatically.';
          entry.controller?.abort();
          changed = true;
        }
      }
      if (changed) {
        this.emit();
      }
      return;
    }

    if (!wasOnline && online) {
      for (const entry of this.entries.values()) {
        if (entry.task.status === 'paused_offline' && entry.task.tier !== 'native') {
          entry.task.status = 'downloading';
          entry.task.notice = undefined;
          this.emit();
          void this.pump(entry);
        }
      }
    }
  }

  async startDownload(file: FileItem): Promise<string | null> {
    const caps = await this.detectCapabilities();
    let tier = selectDownloadTier(caps, file.size_bytes);
    const taskId = `dl-${++this.seq}-${file.id.slice(0, 8)}`;

    let sink: DownloadSink | null = null;
    if (tier === 'fsa' || tier === 'opfs') {
      try {
        sink = await this.createSink(tier, taskId, file);
      } catch (err: unknown) {
        // User explicitly cancelled the native save-file picker: do not fall back unexpectedly.
        if (tier === 'fsa' && isAbortError(err)) {
          return null;
        }
        // Fallback smoothly from FSA -> OPFS -> Native if API is blocked or fails.
        if (tier === 'fsa' && caps.hasOPFS && hasEnoughOPFSQuota(file.size_bytes, caps.availableQuotaBytes)) {
          try {
            tier = 'opfs';
            sink = await this.createSink('opfs', taskId, file);
          } catch {
            tier = 'native';
            sink = null;
          }
        } else {
          tier = 'native';
          sink = null;
        }
      }
    }

    if (tier === 'native' || sink === null) {
      const task: DownloadTask = {
        id: taskId,
        file,
        tier: 'native',
        status: this.hostOnline ? 'completed' : 'paused_offline',
        bytesReceived: this.hostOnline ? file.size_bytes : 0,
        totalBytes: file.size_bytes,
        etag: file.etag,
        notice:
          'Using native browser download (storage quota exceeded or resumable disk API unavailable).',
      };
      this.entries.set(taskId, { task, sink: null, controller: null, running: false });
      this.emit();
      if (this.hostOnline) {
        this.triggerNative(fileContentUrl(file.id, true), file.name);
      }
      return taskId;
    }

    const task: DownloadTask = {
      id: taskId,
      file,
      tier,
      status: this.hostOnline ? 'downloading' : 'paused_offline',
      bytesReceived: 0,
      totalBytes: file.size_bytes,
      etag: file.etag,
      notice: this.hostOnline ? undefined : 'Host offline — waiting to start download.',
    };
    const entry: ActiveEntry = { task, sink, controller: null, running: false };
    this.entries.set(taskId, entry);
    this.emit();

    if (this.hostOnline) {
      void this.pump(entry);
    }
    return taskId;
  }

  pauseForAuth(): void {
    let changed = false;
    for (const entry of this.entries.values()) {
      if (entry.task.status === 'downloading') {
        entry.task.status = 'paused_auth';
        entry.task.notice =
          'Session expired or revoked — sign in again to resume from saved offset.';
        entry.controller?.abort();
        changed = true;
      }
    }
    if (changed) {
      this.emit();
    }
  }

  resumeAfterAuth(): void {
    for (const entry of this.entries.values()) {
      if (entry.task.status === 'paused_auth' && entry.task.tier !== 'native') {
        if (!this.hostOnline) {
          entry.task.status = 'paused_offline';
          entry.task.notice = 'Host offline — will resume automatically once back online.';
          this.emit();
          continue;
        }
        entry.task.status = 'downloading';
        entry.task.notice = undefined;
        entry.task.errorMessage = undefined;
        this.emit();
        void this.pump(entry);
      }
    }
  }

  pauseDownload(taskId: string): void {
    const entry = this.entries.get(taskId);
    if (!entry || entry.task.status !== 'downloading') {
      return;
    }
    entry.task.status = 'paused_user';
    entry.controller?.abort();
    this.emit();
  }

  resumeDownload(taskId: string): void {
    const entry = this.entries.get(taskId);
    if (!entry) {
      return;
    }
    if (entry.task.tier === 'native') {
      this.triggerNative(fileContentUrl(entry.task.file.id, true), entry.task.file.name);
      entry.task.status = 'completed';
      entry.task.bytesReceived = entry.task.totalBytes;
      this.emit();
      return;
    }
    if (entry.task.status === 'paused_user' || entry.task.status === 'error') {
      entry.task.errorMessage = undefined;
      if (!this.hostOnline) {
        entry.task.status = 'paused_offline';
        entry.task.notice = 'Host offline — will resume automatically once back online.';
        this.emit();
        return;
      }
      entry.task.status = 'downloading';
      this.emit();
      void this.pump(entry);
    }
  }

  async saveReadyDownload(taskId: string): Promise<void> {
    const entry = this.entries.get(taskId);
    if (!entry || entry.task.status !== 'ready_to_save' || !entry.sink?.saveToDisk) {
      return;
    }
    try {
      await entry.sink.saveToDisk();
      entry.task.status = 'completed';
      entry.task.notice = 'Saved to your downloads folder.';
      this.emit();
    } catch (err: unknown) {
      entry.task.status = 'error';
      entry.task.errorMessage = err instanceof Error ? err.message : 'Failed to save file';
      this.emit();
    }
  }

  async restartDownload(taskId: string): Promise<void> {
    const entry = this.entries.get(taskId);
    if (!entry) {
      return;
    }
    const file = entry.task.file;
    await this.cancelDownload(taskId);
    await this.startDownload(file);
  }

  async cancelDownload(taskId: string): Promise<void> {
    const entry = this.entries.get(taskId);
    if (!entry) {
      return;
    }
    entry.controller?.abort();
    if (entry.sink) {
      try {
        await entry.sink.abort();
      } catch {
        // Ignore cleanup failures on cancel.
      }
    }
    this.entries.delete(taskId);
    this.emit();
  }

  private async pump(entry: ActiveEntry): Promise<void> {
    if (entry.running || !entry.sink) {
      return;
    }
    entry.running = true;

    try {
      const url = fileContentUrl(entry.task.file.id, true);

      // Handle 0-byte files cleanly without issuing an invalid Range header.
      if (entry.task.totalBytes === 0) {
        const controller = new AbortController();
        entry.controller = controller;
        const resp = await this.fetchImpl(url, { signal: controller.signal });
        if (resp.status === 401) {
          entry.task.status = 'paused_auth';
          entry.task.notice =
            'Session expired or revoked — sign in again to resume from saved offset.';
          this.emit();
          this.onAuthRequired?.();
          return;
        }
        if (!resp.ok) {
          throw new Error(`HTTP ${resp.status}`);
        }
        const savedImmediately = await entry.sink.finish();
        entry.task.status = savedImmediately ? 'completed' : 'ready_to_save';
        entry.task.notice = savedImmediately
          ? 'Download complete.'
          : 'Ready — tap Save File to move to Downloads.';
        this.emit();
        return;
      }

      while (entry.task.bytesReceived < entry.task.totalBytes) {
        if (!this.hostOnline || entry.task.status !== 'downloading') {
          return;
        }
        const start = entry.task.bytesReceived;
        const end = Math.min(start + this.chunkSize - 1, entry.task.totalBytes - 1);

        const controller = new AbortController();
        entry.controller = controller;

        let resp: Response;
        try {
          resp = await this.fetchImpl(url, {
            method: 'GET',
            headers: {
              Range: `bytes=${start}-${end}`,
              'If-Range': entry.task.etag,
            },
            signal: controller.signal,
          });
        } catch (err: unknown) {
          if (isManuallyPaused(entry) || !this.entries.has(entry.task.id)) {
            return;
          }
          // Network or abort error while Host dropped -> pause cleanly and retain byte offset.
          entry.task.status = 'paused_offline';
          entry.task.notice =
            'Host offline — download paused and will resume automatically.';
          if (!isAbortError(err) && this.hostOnline) {
            entry.task.notice = 'Connection interrupted — waiting for Host to resume.';
          }
          this.emit();
          return;
        }

        const respETag = resp.headers.get('ETag');
        // Mutation safety: If-Range failed (200 OK when resuming past byte 0) or ETag changed.
        if ((start > 0 && resp.status === 200) || (respETag && respETag !== entry.task.etag)) {
          await entry.sink.abort();
          entry.sink = null;
          entry.task.status = 'mutated';
          entry.task.notice =
            'File changed on Host during transfer. Stale partial data was discarded — restart from byte 0.';
          this.emit();
          return;
        }

        if (resp.status === 401) {
          entry.task.status = 'paused_auth';
          entry.task.notice =
            'Session expired or revoked — sign in again to resume from saved offset.';
          this.emit();
          this.onAuthRequired?.();
          return;
        }

        if (resp.status !== 206 && !(start === 0 && resp.status === 200)) {
          entry.task.status = 'error';
          entry.task.errorMessage = `Unexpected HTTP ${resp.status} during transfer`;
          this.emit();
          return;
        }

        let buf: ArrayBuffer;
        try {
          buf = await resp.arrayBuffer();
        } catch {
          if (isManuallyPaused(entry) || !this.entries.has(entry.task.id)) {
            return;
          }
          entry.task.status = 'paused_offline';
          entry.task.notice = 'Host offline — download paused and will resume automatically.';
          this.emit();
          return;
        }

        const bytes = new Uint8Array(buf);
        if (bytes.byteLength === 0) {
          entry.task.status = 'error';
          entry.task.errorMessage = 'Received empty chunk from Host';
          this.emit();
          return;
        }

        await entry.sink.write(start, bytes);
        entry.task.bytesReceived = start + bytes.byteLength;
        this.emit();
      }

      const savedImmediately = await entry.sink.finish();
      entry.task.status = savedImmediately ? 'completed' : 'ready_to_save';
      entry.task.notice = savedImmediately
        ? 'Download complete.'
        : 'Ready — tap Save File to export to Downloads.';
      this.emit();
    } catch (err: unknown) {
      if (
        entry.task.status === 'paused_user' ||
        entry.task.status === 'paused_offline' ||
        entry.task.status === 'paused_auth'
      ) {
        return;
      }
      entry.task.status = 'error';
      entry.task.errorMessage = err instanceof Error ? err.message : 'Download failed';
      this.emit();
    } finally {
      entry.controller = null;
      entry.running = false;
    }
  }

  private emit(): void {
    this.onChange(this.getTasks());
  }
}

function isAbortError(err: unknown): boolean {
  return err instanceof Error && err.name === 'AbortError';
}

function isManuallyPaused(entry: ActiveEntry): boolean {
  return entry.task.status === 'paused_user' || entry.task.status === 'paused_auth';
}
