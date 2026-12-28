import type { ApiErrorEnvelope, AuthMode } from '../shared/types';
import { AdminApiError } from './api';

export interface AdminAuthResponse {
  mode: AuthMode;
  has_static_password: boolean;
  dynamic_code?: string;
  dynamic_expires_at?: string;
  dynamic_ttl_seconds: number;
}

export interface UpdateAuthInput {
  mode?: AuthMode;
  static_password?: string;
  dynamic_ttl_seconds?: number;
}

export interface AdminSessionItem {
  id: string;
  username: string;
  client_ip: string;
  user_agent: string;
  created_at: string;
  expires_at: string;
  last_seen_at: string;
}

export interface AuditLogItem {
  id: number;
  event_type: string;
  username: string;
  client_ip: string;
  session_id: string;
  detail: string;
  created_at: string;
}

export type TransportMode = 'direct' | 'tsnet';

export interface TransportStatusResponse {
  mode: TransportMode;
  running: boolean;
  bind_addr: string;
  effective_bind_addr: string;
  public_url: string;
  trusted_proxies: string[];
  is_tls: boolean;
  tsnet_hostname: string;
  tsnet_state_dir: string;
  tsnet_funnel: boolean;
  tailscale_state?: string;
  tailscale_auth_url?: string;
  tailscale_dns_name?: string;
  tailscale_ips?: string[];
  warning?: string;
  last_error?: string;
}

export interface UpdateTransportInput {
  mode?: TransportMode;
  public_url?: string;
  trusted_proxies?: string[];
  tsnet_hostname?: string;
  tsnet_funnel?: boolean;
}

async function parseResponse<T>(res: Response): Promise<T> {
  if (!res.ok) {
    let code = 'http_error';
    let message = `Request failed (${res.status})`;
    try {
      const data = (await res.json()) as Partial<ApiErrorEnvelope>;
      if (data.error?.code) code = data.error.code;
      if (data.error?.message) message = data.error.message;
    } catch {
      // Keep default status message.
    }
    throw new AdminApiError(res.status, code, message);
  }
  return (await res.json()) as T;
}

export async function fetchAdminAuth(signal?: AbortSignal): Promise<AdminAuthResponse> {
  const res = await fetch('/admin/api/v1/auth', { signal, cache: 'no-store' });
  return parseResponse<AdminAuthResponse>(res);
}

export async function updateAdminAuth(input: UpdateAuthInput): Promise<AdminAuthResponse> {
  const res = await fetch('/admin/api/v1/auth', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(input),
  });
  return parseResponse<AdminAuthResponse>(res);
}

export async function rotateDynamicCode(): Promise<AdminAuthResponse> {
  const res = await fetch('/admin/api/v1/auth/rotate', {
    method: 'POST',
  });
  return parseResponse<AdminAuthResponse>(res);
}

export async function fetchAdminSessions(signal?: AbortSignal): Promise<AdminSessionItem[]> {
  const res = await fetch('/admin/api/v1/sessions', { signal, cache: 'no-store' });
  return parseResponse<AdminSessionItem[]>(res);
}

export async function revokeAdminSession(id: string): Promise<void> {
  const res = await fetch(`/admin/api/v1/sessions/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  });
  await parseResponse<unknown>(res);
}

export async function fetchAuditLogs(
  limit = 100,
  signal?: AbortSignal,
): Promise<AuditLogItem[]> {
  const res = await fetch(`/admin/api/v1/audit?limit=${encodeURIComponent(String(limit))}`, {
    signal,
    cache: 'no-store',
  });
  return parseResponse<AuditLogItem[]>(res);
}

export async function fetchTransportStatus(
  signal?: AbortSignal,
): Promise<TransportStatusResponse> {
  const res = await fetch('/admin/api/v1/transport', { signal, cache: 'no-store' });
  return parseResponse<TransportStatusResponse>(res);
}

export async function updateTransportConfig(
  input: UpdateTransportInput,
): Promise<TransportStatusResponse> {
  const res = await fetch('/admin/api/v1/transport', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(input),
  });
  return parseResponse<TransportStatusResponse>(res);
}

export interface CountdownParts {
  remainingMs: number;
  expired: boolean;
  shortDisplay: boolean;
  hours: string;
  mins: string;
  secs: string;
  centis: string;
  isCritical: boolean;
}

/**
 * Splits remaining dynamic-code TTL into 7-segment display components.
 * Uses M:SS:CC (centiseconds) under 10 minutes, and HH:MM:SS at or above 10 minutes.
 */
export function computeCountdownParts(
  expiresAtIso: string | undefined,
  nowMs: number,
): CountdownParts {
  if (!expiresAtIso) {
    return {
      remainingMs: 0,
      expired: true,
      shortDisplay: true,
      hours: '00',
      mins: '0',
      secs: '00',
      centis: '00',
      isCritical: true,
    };
  }
  const targetMs = Date.parse(expiresAtIso);
  if (!Number.isFinite(targetMs)) {
    return {
      remainingMs: 0,
      expired: true,
      shortDisplay: true,
      hours: '00',
      mins: '0',
      secs: '00',
      centis: '00',
      isCritical: true,
    };
  }
  const remainingMs = Math.max(0, targetMs - nowMs);
  const totalSecs = Math.floor(remainingMs / 1000);
  const hoursNum = Math.floor(totalSecs / 3600);
  const minsNum = Math.floor((totalSecs % 3600) / 60);
  const secsNum = totalSecs % 60;
  const centisNum = Math.floor((remainingMs % 1000) / 10);

  const shortDisplay = remainingMs < 10 * 60 * 1000;
  return {
    remainingMs,
    expired: remainingMs <= 0,
    shortDisplay,
    hours: String(Math.min(99, hoursNum)).padStart(2, '0'),
    mins: shortDisplay ? String(minsNum) : String(minsNum).padStart(2, '0'),
    secs: String(secsNum).padStart(2, '0'),
    centis: String(centisNum).padStart(2, '0'),
    isCritical: remainingMs <= 2 * 60 * 1000,
  };
}
