import type { ApiErrorEnvelope, FileRequestResponse } from '../shared/types';

export interface TelemetryResponse {
  host_online: boolean;
  domain: string;
  public_url: string;
  active_clients: number;
  current_upload_bps: number;
  bandwidth_limit_bps: number;
  max_concurrent_streams: number;
  active_streams: number;
  indexed_files: number;
  pending_requests: number;
  autostart_enabled: boolean;
  auth_mode?: 'open' | 'static' | 'dynamic';
  transport_mode?: 'direct' | 'tsnet';
  active_sessions?: number;
  data_dir?: string;
  transcode_hwaccel?: string;
  active_transcodes?: number;
  active_gpu_transcodes?: number;
}

export interface SharedFolderItem {
  id: number;
  path: string;
  label: string;
  file_count: number;
  created_at: string;
}

export interface SettingsResponse {
  domain: string;
  bandwidth_limit_bps: number;
  max_concurrent_streams: number;
  autostart_enabled: boolean;
  transcode_hwaccel?: string;
}

export interface UpdateSettingsInput {
  domain?: string;
  bandwidth_limit_bps?: number;
  max_concurrent_streams?: number;
  autostart_enabled?: boolean;
  transcode_hwaccel?: string;
}

export interface PowerResponse {
  host_online: boolean;
  public_url: string;
}

export interface RescanResponse {
  indexed: number;
  pruned: number;
  skipped: number;
}

export class AdminApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = 'AdminApiError';
    this.status = status;
    this.code = code;
  }
}

async function parseAdminResponse<T>(res: Response): Promise<T> {
  if (!res.ok) {
    let code = 'http_error';
    let message = `Request failed (${res.status})`;
    try {
      const data = (await res.json()) as Partial<ApiErrorEnvelope>;
      if (data.error?.code) code = data.error.code;
      if (data.error?.message) message = data.error.message;
    } catch {
      // Keep default status message when body is non-JSON.
    }
    throw new AdminApiError(res.status, code, message);
  }
  return (await res.json()) as T;
}

export async function fetchTelemetry(signal?: AbortSignal): Promise<TelemetryResponse> {
  const res = await fetch('/admin/api/v1/telemetry', { signal, cache: 'no-store' });
  return parseAdminResponse<TelemetryResponse>(res);
}

export async function fetchFolders(signal?: AbortSignal): Promise<SharedFolderItem[]> {
  const res = await fetch('/admin/api/v1/folders', { signal, cache: 'no-store' });
  return parseAdminResponse<SharedFolderItem[]>(res);
}

export async function addFolder(path: string, label?: string): Promise<SharedFolderItem> {
  const res = await fetch('/admin/api/v1/folders', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ path, label: label ?? '' }),
  });
  return parseAdminResponse<SharedFolderItem>(res);
}

export async function deleteFolder(id: number): Promise<void> {
  const res = await fetch(`/admin/api/v1/folders/${encodeURIComponent(String(id))}`, {
    method: 'DELETE',
  });
  await parseAdminResponse<unknown>(res);
}

export async function rescanFolders(): Promise<RescanResponse> {
  const res = await fetch('/admin/api/v1/folders/rescan', {
    method: 'POST',
  });
  return parseAdminResponse<RescanResponse>(res);
}

export async function fetchRequests(signal?: AbortSignal): Promise<FileRequestResponse[]> {
  const res = await fetch('/admin/api/v1/requests', { signal, cache: 'no-store' });
  return parseAdminResponse<FileRequestResponse[]>(res);
}

export async function updateRequestStatus(
  id: string,
  status: 'fulfilled' | 'dismissed',
): Promise<FileRequestResponse> {
  const res = await fetch(`/admin/api/v1/requests/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ status }),
  });
  return parseAdminResponse<FileRequestResponse>(res);
}

export async function updateSettings(input: UpdateSettingsInput): Promise<SettingsResponse> {
  const res = await fetch('/admin/api/v1/settings', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(input),
  });
  return parseAdminResponse<SettingsResponse>(res);
}

export async function setHostPower(online: boolean): Promise<PowerResponse> {
  const res = await fetch('/admin/api/v1/power', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ online }),
  });
  return parseAdminResponse<PowerResponse>(res);
}

// ---------------------------------------------------------------------------
// Pure telemetry formatting & conversion utilities
// ---------------------------------------------------------------------------

const BYTES_PER_MIB = 1024 * 1024;

export interface SplitReadout {
  value: string;
  unit: string;
}

export function splitRateBPS(bps: number): SplitReadout {
  const safe = Number.isFinite(bps) && bps > 0 ? bps : 0;
  if (safe === 0) {
    return { value: '0', unit: 'B/S' };
  }
  const units = ['B/S', 'KB/S', 'MB/S', 'GB/S', 'TB/S'] as const;
  let val = safe;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx += 1;
  }
  const digits = idx === 0 ? 0 : val >= 100 ? 1 : 2;
  return {
    value: val.toFixed(digits),
    unit: units[idx] ?? 'B/S',
  };
}

export function formatRateBPS(bps: number): string {
  const { value, unit } = splitRateBPS(bps);
  return `${value} ${unit}`;
}

export function bpsToMbps(bps: number): number {
  if (!Number.isFinite(bps) || bps <= 0) return 0;
  return Math.round((bps / BYTES_PER_MIB) * 100) / 100;
}

export function mbpsToBps(mbps: number): number {
  if (!Number.isFinite(mbps) || mbps <= 0) return 0;
  return Math.round(mbps * BYTES_PER_MIB);
}

/**
 * Computes meter utilization percentage (0..100).
 * When limitBPS is 0 (unlimited), scales smoothly against a 100 MB/s visual ceiling.
 */
export function computeThrottlePercent(currentBPS: number, limitBPS: number): number {
  const safeCurrent = Number.isFinite(currentBPS) && currentBPS > 0 ? currentBPS : 0;
  const ceiling = limitBPS > 0 ? limitBPS : 100 * BYTES_PER_MIB;
  return Math.max(0, Math.min(100, Math.round((safeCurrent / ceiling) * 100)));
}

export function formatCount(n: number): string {
  const safe = Number.isFinite(n) && n > 0 ? Math.floor(n) : 0;
  return safe.toLocaleString('en-US');
}
