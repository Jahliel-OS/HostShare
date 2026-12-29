import type { DownloadSink } from './types';

interface WorkerResponse {
  id: number;
  ok: boolean;
  error?: string;
}

const QUOTA_HEADROOM_BYTES = 10 * 1024 * 1024; // 10 MiB safety margin
export const MAX_OPFS_FILE_BYTES = 50 * 1024 * 1024; // 50 MiB cap for opt-in OPFS staging
export const OPFS_REVOKE_DELAY_MS = 60_000;

export function isOPFSSupported(): boolean {
  return (
    typeof window !== 'undefined' &&
    window.isSecureContext &&
    typeof Worker !== 'undefined' &&
    typeof navigator !== 'undefined' &&
    typeof navigator.storage?.getDirectory === 'function'
  );
}

export async function estimateAvailableQuotaBytes(): Promise<number | null> {
  if (typeof navigator === 'undefined' || typeof navigator.storage?.estimate !== 'function') {
    return null;
  }
  try {
    const est = await navigator.storage.estimate();
    if (typeof est.quota === 'number' && typeof est.usage === 'number') {
      return Math.max(0, est.quota - est.usage);
    }
  } catch {
    // Fall through if quota estimation is blocked.
  }
  return null;
}

export function hasEnoughOPFSQuota(sizeBytes: number, availableQuotaBytes: number | null): boolean {
  if (sizeBytes > MAX_OPFS_FILE_BYTES) {
    return false;
  }
  if (availableQuotaBytes === null) {
    return true;
  }
  return availableQuotaBytes >= Math.ceil(sizeBytes * 1.15) + QUOTA_HEADROOM_BYTES;
}

export async function createOPFSSink(taskId: string, downloadName: string): Promise<DownloadSink> {
  const tempFileName = `hostshare-${taskId}.part`;
  const worker = new Worker(new URL('./opfs-worker.ts', import.meta.url), { type: 'module' });

  let seq = 0;
  const pending = new Map<number, { resolve: () => void; reject: (err: Error) => void }>();

  worker.onmessage = (ev: MessageEvent<WorkerResponse>) => {
    const msg = ev.data;
    const entry = pending.get(msg.id);
    if (!entry) {
      return;
    }
    pending.delete(msg.id);
    if (msg.ok) {
      entry.resolve();
    } else {
      entry.reject(new Error(msg.error ?? 'OPFS worker operation failed'));
    }
  };

  worker.onerror = (ev: ErrorEvent) => {
    const err = new Error(ev.message || 'OPFS worker crashed');
    for (const entry of pending.values()) {
      entry.reject(err);
    }
    pending.clear();
  };

  const rpc = (payload: Record<string, unknown>, transfer: Transferable[] = []): Promise<void> => {
    const id = ++seq;
    return new Promise<void>((resolve, reject) => {
      pending.set(id, { resolve, reject });
      worker.postMessage({ ...payload, id }, transfer);
    });
  };

  await rpc({ op: 'open', fileName: tempFileName });

  let closed = false;
  let cleanedUp = false;
  let stagedBlobUrl: string | null = null;
  let cleanupTimer: ReturnType<typeof setTimeout> | null = null;

  const revokeStagedUrl = (): void => {
    if (stagedBlobUrl !== null) {
      URL.revokeObjectURL(stagedBlobUrl);
      stagedBlobUrl = null;
    }
  };

  const cleanupTemp = async (): Promise<void> => {
    if (cleanupTimer !== null) {
      clearTimeout(cleanupTimer);
      cleanupTimer = null;
    }
    revokeStagedUrl();
    if (cleanedUp) {
      return;
    }
    cleanedUp = true;
    try {
      await rpc({ op: 'remove', fileName: tempFileName });
    } catch {
      // Ignore cleanup errors if worker is already terminating.
    } finally {
      worker.terminate();
    }
  };

  return {
    tier: 'opfs',
    async write(offset: number, chunk: Uint8Array): Promise<void> {
      if (closed) {
        throw new Error('OPFS sink already closed');
      }
      const copy = new Uint8Array(chunk.byteLength);
      copy.set(chunk);
      await rpc({ op: 'write', offset, buffer: copy.buffer }, [copy.buffer]);
    },
    async finish(): Promise<boolean> {
      if (!closed) {
        closed = true;
        await rpc({ op: 'close' });
      }
      // Prepare the Object URL ahead of time so saveToDisk() triggers a.click() synchronously
      // within the user's tap gesture (never expiring Safari/iOS transient activation).
      const root = await navigator.storage.getDirectory();
      const handle = await root.getFileHandle(tempFileName);
      const file = await handle.getFile();
      revokeStagedUrl();
      stagedBlobUrl = URL.createObjectURL(file);
      return false;
    },
    async saveToDisk(): Promise<void> {
      if (!stagedBlobUrl) {
        throw new Error('Staged file is no longer available');
      }
      const urlToSave = stagedBlobUrl;
      const a = document.createElement('a');
      a.href = urlToSave;
      a.download = downloadName;
      a.rel = 'noopener';
      a.style.display = 'none';
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);

      // Keep the blob URL and OPFS file alive long enough for the OS download manager to finish reading.
      if (cleanupTimer !== null) {
        clearTimeout(cleanupTimer);
      }
      cleanupTimer = setTimeout(() => {
        cleanupTimer = null;
        void cleanupTemp();
      }, OPFS_REVOKE_DELAY_MS);
    },
    async abort(): Promise<void> {
      closed = true;
      await cleanupTemp();
    },
  };
}
