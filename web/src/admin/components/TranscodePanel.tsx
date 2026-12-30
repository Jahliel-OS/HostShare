import { useState } from 'react';
import { AdminApiError } from '../api';
import {
  formatEncoderBadge,
  reprobeTranscodeHardware,
  summarizeActiveTranscodes,
  updateTranscodeMode,
  type HWAccelMode,
  type TranscodeStatusResponse,
} from '../transcodeApi';

interface TranscodePanelProps {
  status: TranscodeStatusResponse;
  onStatusUpdated: (next: TranscodeStatusResponse) => void;
}

export function TranscodePanel({ status, onStatusUpdated }: TranscodePanelProps) {
  const [savingMode, setSavingMode] = useState(false);
  const [probing, setProbing] = useState(false);
  const [feedback, setFeedback] = useState<string | null>(null);
  const [errorText, setErrorText] = useState<string | null>(null);

  const probe = status.probe;
  const availableGpuEncoders = probe.encoders.filter(
    (enc) => enc.mode !== 'cpu' && enc.available,
  );
  const selectedUnavailableGpu =
    status.mode !== 'auto' &&
    status.mode !== 'cpu' &&
    !availableGpuEncoders.some((enc) => enc.mode === status.mode);

  const summary = summarizeActiveTranscodes(status.active_sessions);
  const isProbing = probing || probe.probing;

  let headerBadgeLabel = 'FFMPEG NOT DETECTED';
  let headerBadgeVariant: 'mint' | 'blue' | 'emergency' | undefined;
  if (isProbing) {
    headerBadgeLabel = 'PROBING GPU...';
    headerBadgeVariant = 'blue';
  } else if (probe.ffmpeg_available) {
    headerBadgeLabel = status.using_gpu_default
      ? `GPU READY · ${status.effective_encoder.toUpperCase()}`
      : `CPU MODE · ${status.effective_encoder.toUpperCase()}`;
    headerBadgeVariant = status.using_gpu_default ? 'mint' : undefined;
  }

  async function handleModeChange(nextMode: HWAccelMode) {
    setSavingMode(true);
    setFeedback(null);
    setErrorText(null);
    try {
      const updated = await updateTranscodeMode(nextMode);
      onStatusUpdated(updated);
      setFeedback(
        `Saved hardware acceleration mode "${updated.mode}" (effective: ${updated.effective_encoder}).`,
      );
    } catch (err: unknown) {
      setErrorText(
        err instanceof AdminApiError
          ? err.message
          : 'Failed to update hardware acceleration mode.',
      );
    } finally {
      setSavingMode(false);
    }
  }

  async function handleReprobe() {
    setProbing(true);
    setFeedback(null);
    setErrorText(null);
    try {
      const updated = await reprobeTranscodeHardware();
      onStatusUpdated(updated);
      const gpuCount = updated.probe.encoders.filter(
        (enc) => enc.mode !== 'cpu' && enc.available,
      ).length;
      setFeedback(
        gpuCount > 0
          ? `Probe complete: ${gpuCount} GPU encoder(s) available; auto selects ${updated.probe.selected_auto}.`
          : 'Probe complete: no working GPU encoders detected; Tier 3 streams will use CPU (libx264).',
      );
    } catch (err: unknown) {
      setErrorText(
        err instanceof AdminApiError ? err.message : 'Failed to probe hardware encoders.',
      );
    } finally {
      setProbing(false);
    }
  }

  return (
    <section className="ha-card" aria-label="Hardware transcoding acceleration">
      <div className="ha-section-head">
        <h2 className="ha-section-title">
          HARDWARE TRANSCODING (TIER 3 HLS)
          <span className="ha-section-jp">映像変換</span>
        </h2>
        <span className="eu-badge" data-variant={headerBadgeVariant}>
          {headerBadgeLabel}
        </span>
      </div>

      <div className="ha-hw-grid">
        <div className="eu-stack-sm">
          <div className="ha-hw-subhead">
            <span className="eu-field-label">DETECTED ENCODERS ({probe.os.toUpperCase() || 'HOST'})</span>
            <button
              type="button"
              className="eu-btn ha-btn-sm"
              disabled={isProbing || savingMode}
              onClick={() => void handleReprobe()}
            >
              {isProbing ? 'PROBING...' : 'RE-DETECT GPU'}
            </button>
          </div>

          {probe.encoders.length === 0 ? (
            <div className="ha-empty">No FFmpeg encoder telemetry available yet.</div>
          ) : (
            <div className="ha-encoder-list" role="list" aria-label="Hardware encoder availability">
              {probe.encoders.map((enc) => (
                <div
                  key={enc.id}
                  role="listitem"
                  className="ha-encoder-item"
                  title={enc.reason || `${enc.label} (${enc.id})`}
                >
                  <div className="ha-encoder-meta">
                    <strong>{enc.label}</strong>
                    <span className="eu-inline-meta">{enc.id}</span>
                  </div>
                  <div className="ha-encoder-state">
                    <span
                      className="eu-badge"
                      data-variant={enc.available ? 'mint' : undefined}
                    >
                      {enc.available ? 'AVAILABLE' : 'UNAVAILABLE'}
                    </span>
                    {!enc.available && enc.reason && (
                      <span className="ha-encoder-reason">{enc.reason}</span>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}

          <div className="eu-field">
            <label className="eu-field-label" htmlFor="ha-hwaccel-mode">
              HARDWARE ACCELERATION MODE
            </label>
            <select
              id="ha-hwaccel-mode"
              aria-label="Hardware acceleration mode"
              className="eu-input ha-select"
              value={status.mode}
              disabled={savingMode || isProbing}
              onChange={(ev) => void handleModeChange(ev.target.value as HWAccelMode)}
            >
              <option value="auto">
                Auto (Prefer GPU{probe.selected_auto && probe.selected_auto !== 'libx264' ? ` — ${probe.selected_auto}` : ' — CPU fallback'})
              </option>
              <option value="cpu">CPU Only (libx264)</option>
              {availableGpuEncoders.map((enc) => (
                <option key={enc.mode} value={enc.mode}>
                  {enc.label} ({enc.id})
                </option>
              ))}
              {selectedUnavailableGpu && (
                <option value={status.mode}>
                  {status.mode.toUpperCase()} (Unavailable — falls back to CPU)
                </option>
              )}
            </select>
            <span className="eu-inline-meta">
              Encode-only GPU profile keeps 10-bit decode and scaling on CPU, with transparent
              per-stream CPU fallback if a GPU session fails.
            </span>
          </div>

          {feedback && (
            <div className="ha-feedback" role="status">
              {feedback}
            </div>
          )}
          {errorText && (
            <div className="ha-feedback-err" role="alert">
              {errorText}
            </div>
          )}
        </div>

        <div className="eu-stack-sm">
          <div className="ha-hw-subhead">
            <span className="eu-field-label">ACTIVE HLS STREAMS</span>
            <div className="ha-inline-actions">
              <span
                className="eu-badge"
                data-variant={summary.gpu > 0 ? 'mint' : summary.cpuFallback > 0 ? 'emergency' : undefined}
              >
                {summary.total === 0
                  ? 'IDLE'
                  : summary.gpu > 0
                    ? `${summary.gpu} GPU ACTIVE`
                    : summary.cpuFallback > 0
                      ? `${summary.cpuFallback} CPU FALLBACK`
                      : `${summary.total} ACTIVE`}
              </span>
            </div>
          </div>

          {status.active_sessions.length === 0 ? (
            <div className="ha-empty">
              No active HLS transcode streams. Tier 1 Direct Play and Tier 2 Remux keep CPU and GPU
              idle.
            </div>
          ) : (
            <div className="ha-active-list" role="list" aria-label="Active HLS transcode sessions">
              {status.active_sessions.map((sess) => {
                const badge = formatEncoderBadge(sess);
                return (
                  <div
                    key={`${sess.file_id}:${sess.quality}`}
                    role="listitem"
                    className="ha-active-item"
                  >
                    <div className="ha-active-head">
                      <strong className="ha-cell-wrap" title={sess.file_name}>
                        {sess.file_name}
                      </strong>
                      <span className="eu-badge">{sess.quality.toUpperCase()}</span>
                    </div>
                    <div className="ha-active-meta">
                      <span className="eu-badge" data-variant={badge.variant}>
                        {badge.label}
                      </span>
                      <span className="eu-inline-meta">
                        {sess.tier === 'remux' ? 'TIER 2 REMUX' : 'TIER 3 TRANSCODE'}
                      </span>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </section>
  );
}
