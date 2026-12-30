import { describe, expect, it } from 'vitest';
import {
  formatEncoderBadge,
  summarizeActiveTranscodes,
  type ActiveTranscodeSession,
} from '../transcodeApi';

describe('admin transcode helpers', () => {
  it('formats badges for GPU, CPU, transparent CPU fallback, and Tier 2 remux', () => {
    expect(
      formatEncoderBadge({
        file_id: '1',
        file_name: 'movie.mkv',
        quality: '720p',
        tier: 'transcode',
        encoder: 'h264_nvenc',
        using_gpu: true,
        started_at: '2026-12-30T00:00:00Z',
      }),
    ).toEqual({ label: 'GPU · H264_NVENC', variant: 'mint' });

    expect(
      formatEncoderBadge({
        file_id: '2',
        file_name: 'anime.mkv',
        quality: 'original',
        tier: 'transcode',
        encoder: 'libx264',
        using_gpu: false,
        fallback_from: 'h264_nvenc',
        started_at: '2026-12-30T00:00:00Z',
      }),
    ).toEqual({ label: 'CPU FALLBACK (H264_NVENC → LIBX264)', variant: 'emergency' });

    expect(
      formatEncoderBadge({
        file_id: '3',
        file_name: 'episode.mkv',
        quality: 'original',
        tier: 'remux',
        encoder: 'copy',
        using_gpu: false,
        started_at: '2026-12-30T00:00:00Z',
      }),
    ).toEqual({ label: 'REMUX · COPY', variant: 'blue' });
  });

  it('summarizes active GPU, CPU fallback, and remux session counts', () => {
    const sessions: ActiveTranscodeSession[] = [
      {
        file_id: '1',
        file_name: 'a.mkv',
        quality: '720p',
        tier: 'transcode',
        encoder: 'h264_nvenc',
        using_gpu: true,
        started_at: '2026-12-30T00:00:00Z',
      },
      {
        file_id: '2',
        file_name: 'b.mkv',
        quality: '480p',
        tier: 'transcode',
        encoder: 'libx264',
        using_gpu: false,
        fallback_from: 'h264_qsv',
        started_at: '2026-12-30T00:00:01Z',
      },
      {
        file_id: '3',
        file_name: 'c.mkv',
        quality: 'original',
        tier: 'remux',
        encoder: 'copy',
        using_gpu: false,
        started_at: '2026-12-30T00:00:02Z',
      },
    ];
    expect(summarizeActiveTranscodes(sessions)).toEqual({
      total: 3,
      gpu: 1,
      cpu: 1,
      cpuFallback: 1,
      remux: 1,
    });
  });
});
