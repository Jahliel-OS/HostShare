/// <reference lib="webworker" />

type WorkerRequest =
  | { id: number; op: 'open'; fileName: string }
  | { id: number; op: 'write'; offset: number; buffer: ArrayBuffer }
  | { id: number; op: 'close' }
  | { id: number; op: 'remove'; fileName: string };

type WorkerResponse =
  | { id: number; ok: true }
  | { id: number; ok: false; error: string };

let activeHandle: FileSystemSyncAccessHandle | null = null;
let activeFileName = '';

self.onmessage = async (event: MessageEvent<WorkerRequest>): Promise<void> => {
  const req = event.data;
  try {
    switch (req.op) {
      case 'open': {
        const root = await navigator.storage.getDirectory();
        const fileHandle = await root.getFileHandle(req.fileName, {
          create: true,
        });
        activeHandle = await fileHandle.createSyncAccessHandle();
        activeFileName = req.fileName;
        break;
      }
      case 'write': {
        if (!activeHandle) {
          throw new Error('OPFS sync access handle is not open');
        }
        const bytes = new Uint8Array(req.buffer);
        activeHandle.write(bytes, { at: req.offset });
        break;
      }
      case 'close': {
        if (activeHandle) {
          activeHandle.flush();
          activeHandle.close();
          activeHandle = null;
        }
        break;
      }
      case 'remove': {
        if (activeHandle) {
          activeHandle.close();
          activeHandle = null;
        }
        const target = req.fileName || activeFileName;
        if (target) {
          const root = await navigator.storage.getDirectory();
          try {
            await root.removeEntry(target);
          } catch {
            // Ignore if already removed.
          }
        }
        activeFileName = '';
        break;
      }
    }
    const okMsg: WorkerResponse = { id: req.id, ok: true };
    self.postMessage(okMsg);
  } catch (err: unknown) {
    const message = err instanceof Error ? err.message : 'OPFS worker error';
    const errMsg: WorkerResponse = { id: req.id, ok: false, error: message };
    self.postMessage(errMsg);
  }
};
