import type { DownloadSink } from './types';

interface WritableStreamLike {
  write(data: { type: 'write'; position: number; data: Uint8Array } | Uint8Array): Promise<void>;
  close(): Promise<void>;
  abort?(): Promise<void>;
}

interface SaveFileHandleLike {
  createWritable(options?: { keepExistingData?: boolean }): Promise<WritableStreamLike>;
}

interface WindowWithFSA {
  showSaveFilePicker?: (options?: {
    suggestedName?: string;
  }) => Promise<SaveFileHandleLike>;
}

export function isFSASupported(): boolean {
  if (typeof window === 'undefined') {
    return false;
  }
  const w = window as unknown as WindowWithFSA;
  return typeof w.showSaveFilePicker === 'function' && window.isSecureContext;
}

export async function createFSASink(fileName: string): Promise<DownloadSink> {
  const w = window as unknown as WindowWithFSA;
  if (typeof w.showSaveFilePicker !== 'function') {
    throw new Error('File System Access API is unavailable');
  }

  const handle = await w.showSaveFilePicker({ suggestedName: fileName });
  const writable = await handle.createWritable({ keepExistingData: false });
  let closed = false;

  return {
    tier: 'fsa',
    async write(offset: number, chunk: Uint8Array): Promise<void> {
      if (closed) {
        throw new Error('download sink already closed');
      }
      await writable.write({ type: 'write', position: offset, data: chunk });
    },
    async finish(): Promise<boolean> {
      if (!closed) {
        closed = true;
        await writable.close();
      }
      return true;
    },
    async abort(): Promise<void> {
      if (!closed) {
        closed = true;
        if (typeof writable.abort === 'function') {
          await writable.abort();
        } else {
          await writable.close();
        }
      }
    },
  };
}
