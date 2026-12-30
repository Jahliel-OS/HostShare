import type {
  ApiErrorEnvelope,
  AuthStatus,
  FileItem,
  FileRequestResponse,
  HostInfo,
  LoginResponse,
  MediaInfo,
  QualityPreset,
  WatchedRecord,
} from './types';

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly retryAfterSeconds?: number;

  constructor(status: number, code: string, message: string, retryAfterSeconds?: number) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.retryAfterSeconds = retryAfterSeconds;
  }
}

async function parseError(resp: Response): Promise<ApiError> {
  const retryRaw = resp.headers.get('Retry-After');
  const retryParsed = retryRaw ? Number.parseInt(retryRaw, 10) : Number.NaN;
  const retryAfterSeconds = Number.isFinite(retryParsed) && retryParsed > 0 ? retryParsed : undefined;

  try {
    const data = (await resp.json()) as Partial<ApiErrorEnvelope>;
    if (data.error && typeof data.error.message === 'string') {
      return new ApiError(
        resp.status,
        typeof data.error.code === 'string' ? data.error.code : 'api_error',
        data.error.message,
        retryAfterSeconds,
      );
    }
  } catch {
    // Ignore non-JSON error payloads and fall back to HTTP status text.
  }
  return new ApiError(
    resp.status,
    'http_error',
    resp.statusText || `HTTP ${resp.status}`,
    retryAfterSeconds,
  );
}

export function fileContentUrl(
  id: string,
  mode: boolean | 'download' | 'stream' | 'preview' = false,
): string {
  const base = `/api/v1/files/${encodeURIComponent(id)}/content`;
  if (mode === true || mode === 'download') {
    return `${base}?download=1`;
  }
  if (mode === 'stream') {
    return `${base}?intent=stream`;
  }
  if (mode === 'preview') {
    return `${base}?intent=preview`;
  }
  return base;
}

export function fileThumbUrl(id: string): string {
  return `/api/v1/files/${encodeURIComponent(id)}/thumb`;
}

export function filePreviewUrl(id: string): string {
  return `/api/v1/files/${encodeURIComponent(id)}/preview`;
}

export function fileHlsUrl(id: string, quality: QualityPreset): string {
  return `/api/v1/files/${encodeURIComponent(id)}/hls/${encodeURIComponent(quality)}/index.m3u8`;
}

export function fileSubtitleUrl(id: string, trackIndex: number): string {
  return `/api/v1/files/${encodeURIComponent(id)}/subtitles/${trackIndex}.vtt`;
}

export async function fetchMediaInfo(id: string, signal?: AbortSignal): Promise<MediaInfo> {
  const resp = await fetch(`/api/v1/files/${encodeURIComponent(id)}/media-info`, {
    signal,
    cache: 'no-store',
  });
  if (!resp.ok) {
    throw await parseError(resp);
  }
  return (await resp.json()) as MediaInfo;
}

export async function fetchAuthStatus(signal?: AbortSignal): Promise<AuthStatus> {
  const resp = await fetch('/api/v1/auth/status', { signal, cache: 'no-store' });
  if (!resp.ok) {
    throw await parseError(resp);
  }
  return (await resp.json()) as AuthStatus;
}

export async function loginClient(username: string, password?: string): Promise<LoginResponse> {
  const resp = await fetch('/api/v1/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      username,
      password: password ?? '',
    }),
  });
  if (!resp.ok) {
    throw await parseError(resp);
  }
  return (await resp.json()) as LoginResponse;
}

export async function logoutClient(): Promise<void> {
  const resp = await fetch('/api/v1/auth/logout', { method: 'POST' });
  if (!resp.ok) {
    throw await parseError(resp);
  }
}

export async function fetchFiles(signal?: AbortSignal): Promise<FileItem[]> {
  const resp = await fetch('/api/v1/files', { signal, cache: 'no-store' });
  if (!resp.ok) {
    throw await parseError(resp);
  }
  return (await resp.json()) as FileItem[];
}

export async function fetchHostInfo(signal?: AbortSignal): Promise<HostInfo> {
  const resp = await fetch('/api/v1/host/info', { signal, cache: 'no-store' });
  if (!resp.ok) {
    throw await parseError(resp);
  }
  return (await resp.json()) as HostInfo;
}

export async function fetchWatched(
  clientName: string,
  signal?: AbortSignal,
): Promise<WatchedRecord[]> {
  const q = new URLSearchParams({ client_name: clientName });
  const resp = await fetch(`/api/v1/watched?${q.toString()}`, { signal, cache: 'no-store' });
  if (!resp.ok) {
    throw await parseError(resp);
  }
  return (await resp.json()) as WatchedRecord[];
}

export async function upsertWatched(
  fileId: string,
  clientName: string,
  watched: boolean,
  positionSeconds: number,
): Promise<WatchedRecord> {
  const resp = await fetch(`/api/v1/watched/${encodeURIComponent(fileId)}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      client_name: clientName,
      watched,
      position_seconds: Math.max(0, Number.isFinite(positionSeconds) ? positionSeconds : 0),
    }),
  });
  if (!resp.ok) {
    throw await parseError(resp);
  }
  return (await resp.json()) as WatchedRecord;
}

export async function submitFileRequest(
  clientName: string,
  message: string,
): Promise<FileRequestResponse> {
  const resp = await fetch('/api/v1/requests', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ client_name: clientName, message }),
  });
  if (!resp.ok) {
    throw await parseError(resp);
  }
  return (await resp.json()) as FileRequestResponse;
}
