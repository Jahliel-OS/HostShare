import type { FileItem } from '../../shared/types';

export type DownloadTier = 'fsa' | 'opfs' | 'native';

export type DownloadStatus =
  | 'downloading'
  | 'paused_offline'
  | 'paused_auth'
  | 'paused_user'
  | 'ready_to_save'
  | 'completed'
  | 'mutated'
  | 'error';

export interface DownloadTask {
  id: string;
  file: FileItem;
  tier: DownloadTier;
  status: DownloadStatus;
  bytesReceived: number;
  totalBytes: number;
  etag: string;
  notice?: string;
  errorMessage?: string;
}

export interface DownloadSink {
  readonly tier: DownloadTier;
  write(offset: number, chunk: Uint8Array): Promise<void>;
  /** Finalizes the sink. Returns true if saved immediately, or false if waiting for user tap-to-save. */
  finish(): Promise<boolean>;
  /** Optional explicit user-gesture save trigger for OPFS staging. */
  saveToDisk?(): Promise<void>;
  abort(): Promise<void>;
}

export interface BrowserCapabilities {
  hasFSA: boolean;
  hasOPFS: boolean;
  availableQuotaBytes: number | null;
}

export type FetchLike = (input: string, init?: RequestInit) => Promise<Response>;
