import type { ApiErrorEnvelope } from '../shared/types';
import { AdminApiError } from './api';

export type HWAccelMode = 'auto' | 'cpu' | 'nvenc' | 'qsv' | 'videotoolbox' | 'vaapi';

export interface EncoderProbeStatus {
  id: string;
  mode: HWAccelMode;
  label: string;
  available: boolean;
  reason?: string;
}

export interface HardwareProbeReport {
  os: string;
  probed_at?: string;
  probing: boolean;
  ffmpeg_available: boolean;
  selected_auto: string;
  encoders: EncoderProbeStatus[];
}

export interface ActiveTranscodeSession {
  file_id: string;
  file_name: string;
  quality: string;
  tier: 'remux' | 'transcode' | string;
  encoder: string;
  using_gpu: boolean;
  fallback_from?: string;
  started_at: string;
}

export interface TranscodeStatusResponse {
  mode: HWAccelMode;
  effective_encoder: string;
  using_gpu_default: boolean;
  probe: HardwareProbeReport;
  active_sessions: ActiveTranscodeSession[];
}

export const DEFAULT_TRANSCODE_STATUS: TranscodeStatusResponse = {
  mode: 'auto',
  effective_encoder: 'libx264',
  using_gpu_default: false,
  probe: {
    os: '',
    probing: false,
    ffmpeg_available: false,
    selected_auto: 'libx264',
    encoders: [],
  },
  active_sessions: [],
};

async function parseTranscodeResponse<T>(res: Response): Promise<T> {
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

export async function fetchTranscodeStatus(
  signal?: AbortSignal,
): Promise<TranscodeStatusResponse> {
  const res = await fetch('/admin/api/v1/transcode', { signal, cache: 'no-store' });
  return parseTranscodeResponse<TranscodeStatusResponse>(res);
}

export async function updateTranscodeMode(
  mode: HWAccelMode,
): Promise<TranscodeStatusResponse> {
  const res = await fetch('/admin/api/v1/transcode', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ mode }),
  });
  return parseTranscodeResponse<TranscodeStatusResponse>(res);
}

export async function reprobeTranscodeHardware(): Promise<TranscodeStatusResponse> {
  const res = await fetch('/admin/api/v1/transcode/probe', {
    method: 'POST',
  });
  return parseTranscodeResponse<TranscodeStatusResponse>(res);
}

export function formatEncoderBadge(session: ActiveTranscodeSession): {
  label: string;
  variant?: 'mint' | 'blue' | 'emergency';
} {
  if (session.tier === 'remux' || session.encoder === 'copy') {
    return { label: 'REMUX · COPY', variant: 'blue' };
  }
  if (session.using_gpu) {
    return { label: `GPU · ${session.encoder.toUpperCase()}`, variant: 'mint' };
  }
  if (session.fallback_from) {
    return {
      label: `CPU FALLBACK (${session.fallback_from.toUpperCase()} → LIBX264)`,
      variant: 'emergency',
    };
  }
  return { label: `CPU · ${session.encoder.toUpperCase()}` };
}

export interface ActiveTranscodeSummary {
  total: number;
  gpu: number;
  cpu: number;
  cpuFallback: number;
  remux: number;
}

export function summarizeActiveTranscodes(
  sessions: ActiveTranscodeSession[],
): ActiveTranscodeSummary {
  let gpu = 0;
  let cpu = 0;
  let cpuFallback = 0;
  let remux = 0;

  for (const s of sessions) {
    if (s.tier === 'remux' || s.encoder === 'copy') {
      remux += 1;
    } else if (s.using_gpu) {
      gpu += 1;
    } else {
      cpu += 1;
      if (s.fallback_from) {
        cpuFallback += 1;
      }
    }
  }

  return {
    total: sessions.length,
    gpu,
    cpu,
    cpuFallback,
    remux,
  };
}
