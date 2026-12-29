import { fileContentUrl } from '../../shared/api';
import type { FileItem } from '../../shared/types';
import { createFSASink, isFSASupported } from './fsa';
import { triggerNativeDownload } from './native';
import {
  createOPFSSink,
  estimateAvailableQuotaBytes,
  hasEnoughOPFSQuota,
  isOPFSSupported,
  MAX_OPFS_FILE_BYTES,
} from './opfs';
import {
  isActiveDownloadStatus,
  type BrowserCapabilities,
  type DownloadSink,
  type DownloadTask,
  type DownloadTier,
  type FetchLike,
} from './types';

export const DEFAULT_CHUNK_BYTES = 1024 * 1024; // 1 MiB chunks
export const TRANSFER_ID_HEADER = 'X-HostShare-Transfer-ID';
const DEFAULT_NATIVE_COOLDOWN_MS = 1500;
const DEFAULT_FSA_INSTANT_ABORT_MS = 150;

/**
 * Selects the download engine tier.
 * - Chromium secure contexts with File System Access API stream chunks directly to disk ('fsa').
 * - Browsers without FSA (Safari, Firefox, mobile, or non-HTTPS LAN/Tailscale IP origins)
 *   default to native browser streaming ('native') so PDFs and multi-GB videos save reliably
 *   with zero JS memory overhead.
 * - Opt-in OPFS staging ('opfs') is strictly capped to small files (<= 50 MiB) with quota headroom.
 */
export function selectDownloadTier(
  caps: BrowserCapabilities,
  sizeBytes: number,
  preferResumableFallback = false,
): DownloadTier {
  if (caps.hasFSA) {
    return 'fsa';
  }
  if (
    preferResumableFallback &&
    caps.hasOPFS &&
    sizeBytes <= MAX_OPFS_FILE_BYTES &&
    hasEnoughOPFSQuota(sizeBytes, caps.availableQuotaBytes)
  ) {
    return 'opfs';
  }
  return 'native';
}

export interface DownloadManagerOptions {
  chunkSizeBytes?: number;
  preferResumableFallback?: boolean;
  nativeClickCooldownMs?: number;
  fsaInstantAbortMs?: number;
  now?: () => number;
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
  pumpGen: number;
  pendingResume: boolean;
}

export class DownloadManager {
  private readonly chunkSize: number;
  private readonly preferResumableFallback: boolean;
  private readonly nativeClickCooldownMs: number;
  private readonly fsaInstantAbortMs: number;
  private readonly now: () => number;
  private readonly fetchImpl: FetchLike;
  private readonly customDetect?: () => Promise<BrowserCapabilities>;
  private readonly createSink: (
    tier: DownloadTier,
    taskId: string,
    file: FileItem,
  ) => Promise<DownloadSink>;
  private readonly triggerNative: (url: string, fileName: string) => void;
  private readonly onAuthRequired?: () => void;
  private readonly onChange: (tasks: DownloadTask[]) => void;

  private readonly entries = new Map<string, ActiveEntry>();
  private readonly startingFileIds = new Set<string>();
  private readonly lastNativeStartByFileId = new Map<string, number>();
  private fsaBlocked = false;
  private hostOnline = true;
  private seq = 0;

  constructor(opts: DownloadManagerOptions) {
    this.chunkSize = opts.chunkSizeBytes ?? DEFAULT_CHUNK_BYTES;
    this.preferResumableFallback = opts.preferResumableFallback ?? false;
    this.nativeClickCooldownMs = opts.nativeClickCooldownMs ?? DEFAULT_NATIVE_COOLDOWN_MS;
    this.fsaInstantAbortMs = opts.fsaInstantAbortMs ?? DEFAULT_FSA_INSTANT_ABORT_MS;
    this.now = opts.now ?? (() => Date.now());
    this.fetchImpl = opts.fetchImpl ?? ((input, init) => fetch(input, init));
    this.customDetect = opts.detectCapabilities;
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
          this.abortEntry(entry);
          changed = true;
        } else if (entry.task.tier === 'native' && entry.task.status === 'completed') {
          entry.task.status = 'paused_offline';
          entry.task.notice =
            'Host offline — tap Retry once Host is back online if your browser download was interrupted.';
          changed = true;
        }
      }
      if (changed) {
        this.emit();
      }
      return;
    }

    if (!wasOnline && online) {
      let changed = false;
      for (const entry of this.entries.values()) {
        if (entry.task.status === 'paused_offline' && entry.task.tier !== 'native') {
          entry.task.status = 'downloading';
          entry.task.notice = undefined;
          changed = true;
          void this.pump(entry);
        }
      }
      if (changed) {
        this.emit();
      }
    }
  }

  async startDownload(file: FileItem): Promise<string | null> {
    // Single-flight guard: never allow duplicate active or in-flight transfers for the same fileId.
    const existing = this.findEntryByFileId(file.id);
    if (this.startingFileIds.has(file.id)) {
      return existing?.task.id ?? null;
    }
    if (existing && isActiveDownloadStatus(existing.task.status)) {
      return existing.task.id;
    }
    if (
      existing &&
      existing.task.tier === 'native' &&
      existing.task.status === 'completed' &&
      this.now() - (this.lastNativeStartByFileId.get(file.id) ?? 0) < this.nativeClickCooldownMs
    ) {
      return existing.task.id;
    }

    // Production synchronous fast path: when FSA is unavailable (or blocked by webview/policy)
    // and OPFS is not opted in, trigger native <a href="...?download=1" download> synchronously
    // inside the click handler with zero awaits so Safari/Firefox/mobile never lose user activation.
    if (!this.customDetect && (!isFSASupported() || this.fsaBlocked) && !this.preferResumableFallback) {
      return this.launchNativeTask(file, existing);
    }

    const taskId = `dl-${++this.seq}-${file.id.slice(0, 8)}`;
    this.startingFileIds.add(file.id);
    if (existing) {
      this.entries.delete(existing.task.id);
    }

    const placeholderTask: DownloadTask = {
      id: taskId,
      file,
      tier: 'fsa',
      status: 'starting',
      bytesReceived: 0,
      totalBytes: file.size_bytes,
      etag: file.etag,
      notice: 'Preparing download...',
    };
    const placeholderEntry: ActiveEntry = {
      task: placeholderTask,
      sink: null,
      controller: null,
      running: false,
      pumpGen: 0,
      pendingResume: false,
    };
    this.entries.set(taskId, placeholderEntry);
    this.emit();

    try {
      let tier: DownloadTier;
      let caps: BrowserCapabilities;

      if (this.customDetect) {
        caps = await this.customDetect();
        if (this.fsaBlocked) {
          caps = { ...caps, hasFSA: false };
        }
        tier = selectDownloadTier(caps, file.size_bytes, this.preferResumableFallback);
      } else if (isFSASupported() && !this.fsaBlocked) {
        // Call showSaveFilePicker immediately without awaiting storage.estimate() first.
        caps = { hasFSA: true, hasOPFS: false, availableQuotaBytes: null };
        tier = 'fsa';
      } else {
        const hasOPFS = isOPFSSupported();
        const availableQuotaBytes =
          hasOPFS && file.size_bytes <= MAX_OPFS_FILE_BYTES
            ? await estimateAvailableQuotaBytes()
            : null;
        caps = { hasFSA: false, hasOPFS, availableQuotaBytes };
        tier = selectDownloadTier(caps, file.size_bytes, this.preferResumableFallback);
      }

      if (!this.entries.has(taskId)) {
        return null;
      }

      let sink: DownloadSink | null = null;
      if (tier === 'fsa' || tier === 'opfs') {
        const sinkStartMs = this.now();
        try {
          sink = await this.createSink(tier, taskId, file);
        } catch (err: unknown) {
          const elapsedMs = this.now() - sinkStartMs;
          // Respect genuine human cancellation in an OS Save-As dialog (>= fsaInstantAbortMs).
          // An immediate AbortError (< fsaInstantAbortMs) indicates a restricted browser/webview
          // programmatically suppressed showSaveFilePicker — fall back cleanly to native streaming.
          if (tier === 'fsa' && isAbortError(err) && elapsedMs >= this.fsaInstantAbortMs) {
            this.entries.delete(taskId);
            this.emit();
            return null;
          }
          if (tier === 'fsa' && isAbortError(err)) {
            this.fsaBlocked = true;
          }
          if (
            tier === 'fsa' &&
            this.preferResumableFallback &&
            caps.hasOPFS &&
            file.size_bytes <= MAX_OPFS_FILE_BYTES &&
            hasEnoughOPFSQuota(file.size_bytes, caps.availableQuotaBytes)
          ) {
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

      if (!this.entries.has(taskId)) {
        if (sink) {
          try {
            await sink.abort();
          } catch {
            // Ignore cleanup failure if task was cancelled while opening sink.
          }
        }
        return null;
      }

      if (tier === 'native' || sink === null) {
        this.configureNativeEntry(placeholderEntry, file);
        this.emit();
        if (this.hostOnline) {
          this.lastNativeStartByFileId.set(file.id, this.now());
          this.triggerNative(fileContentUrl(file.id, 'download'), file.name);
        }
        return taskId;
      }

      placeholderEntry.task = {
        id: taskId,
        file,
        tier,
        status: this.hostOnline ? 'downloading' : 'paused_offline',
        bytesReceived: 0,
        totalBytes: file.size_bytes,
        etag: file.etag,
        notice: this.hostOnline ? undefined : 'Host offline — waiting to start download.',
      };
      placeholderEntry.sink = sink;
      this.emit();

      if (this.hostOnline) {
        void this.pump(placeholderEntry);
      }
      return taskId;
    } finally {
      this.startingFileIds.delete(file.id);
    }
  }

  pauseForAuth(): void {
    let changed = false;
    for (const entry of this.entries.values()) {
      if (entry.task.status === 'downloading') {
        entry.task.status = 'paused_auth';
        entry.task.notice =
          'Session expired or revoked — sign in again to resume from saved offset.';
        this.abortEntry(entry);
        changed = true;
      }
    }
    if (changed) {
      this.emit();
    }
  }

  resumeAfterAuth(): void {
    let changed = false;
    for (const entry of this.entries.values()) {
      if (entry.task.status === 'paused_auth' && entry.task.tier !== 'native') {
        if (!this.hostOnline) {
          entry.task.status = 'paused_offline';
          entry.task.notice = 'Host offline — will resume automatically once back online.';
          changed = true;
          continue;
        }
        entry.task.status = 'downloading';
        entry.task.notice = undefined;
        entry.task.errorMessage = undefined;
        changed = true;
        void this.pump(entry);
      }
    }
    if (changed) {
      this.emit();
    }
  }

  pauseDownload(taskId: string): void {
    const entry = this.entries.get(taskId);
    if (!entry || entry.task.status !== 'downloading') {
      return;
    }
    entry.task.status = 'paused_user';
    this.abortEntry(entry);
    this.emit();
  }

  resumeDownload(taskId: string): void {
    const entry = this.entries.get(taskId);
    if (!entry) {
      return;
    }
    if (entry.task.tier === 'native') {
      if (!this.hostOnline) {
        entry.task.status = 'paused_offline';
        entry.task.notice = 'Host offline — tap Retry once Host is back online.';
        this.emit();
        return;
      }
      this.lastNativeStartByFileId.set(entry.task.file.id, this.now());
      this.triggerNative(fileContentUrl(entry.task.file.id, 'download'), entry.task.file.name);
      entry.task.status = 'completed';
      entry.task.bytesReceived = entry.task.totalBytes;
      entry.task.notice = 'Download handed off to your browser.';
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
    this.abortEntry(entry);
    this.entries.delete(taskId);
    this.emit();
    if (entry.sink) {
      try {
        await entry.sink.abort();
      } catch {
        // Ignore cleanup failures on cancel.
      }
    }
  }

  private launchNativeTask(file: FileItem, existing: ActiveEntry | undefined): string {
    if (existing) {
      this.entries.delete(existing.task.id);
    }
    const taskId = `dl-${++this.seq}-${file.id.slice(0, 8)}`;
    const entry: ActiveEntry = {
      task: {
        id: taskId,
        file,
        tier: 'native',
        status: 'completed',
        bytesReceived: 0,
        totalBytes: file.size_bytes,
        etag: file.etag,
      },
      sink: null,
      controller: null,
      running: false,
      pumpGen: 0,
      pendingResume: false,
    };
    this.configureNativeEntry(entry, file);
    this.entries.set(taskId, entry);
    this.emit();

    if (this.hostOnline) {
      this.lastNativeStartByFileId.set(file.id, this.now());
      this.triggerNative(fileContentUrl(file.id, 'download'), file.name);
    }
    return taskId;
  }

  private configureNativeEntry(entry: ActiveEntry, file: FileItem): void {
    entry.sink = null;
    entry.task = {
      id: entry.task.id,
      file,
      tier: 'native',
      status: this.hostOnline ? 'completed' : 'paused_offline',
      bytesReceived: this.hostOnline ? file.size_bytes : 0,
      totalBytes: file.size_bytes,
      etag: file.etag,
      notice: this.hostOnline
        ? 'Download handed off to your browser (streams straight to disk).'
        : 'Host offline — tap Retry once Host is back online.',
    };
  }

  private findEntryByFileId(fileId: string): ActiveEntry | undefined {
    for (const entry of this.entries.values()) {
      if (entry.task.file.id === fileId) {
        return entry;
      }
    }
    return undefined;
  }

  private abortEntry(entry: ActiveEntry): void {
    entry.pumpGen += 1;
    entry.pendingResume = false;
    entry.controller?.abort();
    entry.controller = null;
  }

  private async pump(entry: ActiveEntry): Promise<void> {
    if (!entry.sink) {
      return;
    }
    if (entry.running) {
      // Previous aborted pump is still unwinding; queue a single clean handoff instead of spawning a second loop.
      entry.pendingResume = true;
      return;
    }
    entry.pendingResume = false;
    entry.running = true;
    const gen = entry.pumpGen;

    const isStale = (): boolean =>
      gen !== entry.pumpGen ||
      !this.entries.has(entry.task.id) ||
      entry.task.status !== 'downloading';

    try {
      const url = fileContentUrl(entry.task.file.id, 'download');

      // Handle 0-byte files cleanly without issuing an invalid Range header.
      if (entry.task.totalBytes === 0) {
        const controller = new AbortController();
        entry.controller = controller;
        const resp = await this.fetchImpl(url, {
          headers: { [TRANSFER_ID_HEADER]: entry.task.id },
          signal: controller.signal,
        });
        if (isStale()) {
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
        if (!resp.ok) {
          throw new Error(`HTTP ${resp.status}`);
        }
        const savedImmediately = await entry.sink.finish();
        if (isStale()) {
          return;
        }
        entry.task.status = savedImmediately ? 'completed' : 'ready_to_save';
        entry.task.notice = savedImmediately
          ? 'Download complete.'
          : 'Ready — tap Save File to move to Downloads.';
        this.emit();
        return;
      }

      while (entry.task.bytesReceived < entry.task.totalBytes) {
        if (!this.hostOnline || isStale()) {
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
              [TRANSFER_ID_HEADER]: entry.task.id,
            },
            signal: controller.signal,
          });
        } catch (err: unknown) {
          if (isStale() || isManuallyPaused(entry)) {
            return;
          }
          entry.task.status = 'paused_offline';
          entry.task.notice =
            'Host offline — download paused and will resume automatically.';
          if (!isAbortError(err) && this.hostOnline) {
            entry.task.notice = 'Connection interrupted — waiting for Host to resume.';
          }
          this.emit();
          return;
        }

        if (isStale()) {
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
          if (isStale() || isManuallyPaused(entry)) {
            return;
          }
          entry.task.status = 'paused_offline';
          entry.task.notice = 'Host offline — download paused and will resume automatically.';
          this.emit();
          return;
        }

        if (isStale()) {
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
        if (isStale()) {
          return;
        }
        entry.task.bytesReceived = start + bytes.byteLength;
        this.emit();
      }

      if (isStale()) {
        return;
      }

      const savedImmediately = await entry.sink.finish();
      if (gen !== entry.pumpGen || !this.entries.has(entry.task.id)) {
        return;
      }
      entry.task.status = savedImmediately ? 'completed' : 'ready_to_save';
      entry.task.notice = savedImmediately
        ? 'Download complete.'
        : 'Ready — tap Save File to export to Downloads.';
      this.emit();
    } catch (err: unknown) {
      if (
        gen !== entry.pumpGen ||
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
      if (gen === entry.pumpGen) {
        entry.controller = null;
      }
      entry.running = false;
      if (
        entry.pendingResume &&
        this.hostOnline &&
        this.entries.has(entry.task.id) &&
        entry.task.status === 'downloading'
      ) {
        entry.pendingResume = false;
        void this.pump(entry);
      }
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
