import type { DownloadSink } from './types';

interface WorkerResponse {
  id: number;
  ok: boolean;
  error?: string;
}

const QUOTA_HEADROOM_BYTES = 10 * 1024 * 1024; // 10 MiB safety margin

export function isOPFSSupported(): boolean {
  return (
    typeof window !== 'undefined' &&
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
  if (availableQuotaBytes === null) {
    // Conservative guard when browser refuses quota estimate.
    return sizeBytes <= 250 * 1024 * 1024;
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

  const cleanupTemp = async (): Promise<void> => {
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

  const exportFromOPFS = async (): Promise<void> => {
    const root = await navigator.storage.getDirectory();
    const handle = await root.getFileHandle(tempFileName);
    const file = await handle.getFile();
    const blobUrl = URL.createObjectURL(file);
    try {
      const a = document.createElement('a');
      a.href = blobUrl;
      a.download = downloadName;
      a.rel = 'noopener';
      a.style.display = 'none';
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
    } finally {
      // Give browser download manager time to open the blob reference before revoking & deleting OPFS copy.
      setTimeout(() => {
        URL.revokeObjectURL(blobUrl);
        void cleanupTemp();
      }, 5000);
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
      // Stage as ready_to_save so user-gesture restrictions on Safari/mobile never lose a completed file.
      return false;
    },
    async saveToDisk(): Promise<void> {
      await exportFromOPFS();
    },
    async abort(): Promise<void> {
      closed = true;
      await cleanupTemp();
    },
  };
}
