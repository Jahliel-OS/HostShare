import { useEffect, useState, type FormEvent } from 'react';
import { Switch, SwitchThumb } from '@ui-sdk/react/switch';
import { EvaMeter } from '@/components/evangelion/meter';
import { EvaWaveform } from '@/components/evangelion/waveform';
import {
  AdminApiError,
  bpsToMbps,
  computeThrottlePercent,
  formatRateBPS,
  mbpsToBps,
  updateSettings,
  type TelemetryResponse,
} from '../api';

interface TelemetryPanelProps {
  telemetry: TelemetryResponse;
  onSettingsSaved: () => Promise<void>;
}

const BANDWIDTH_PRESETS_MBPS = [
  { label: 'UNLIMITED', value: 0 },
  { label: '5 MB/S', value: 5 },
  { label: '15 MB/S', value: 15 },
  { label: '50 MB/S', value: 50 },
];

export function TelemetryPanel({ telemetry, onSettingsSaved }: TelemetryPanelProps) {
  const [domainInput, setDomainInput] = useState(telemetry.domain);
  const [capMbpsInput, setCapMbpsInput] = useState(String(bpsToMbps(telemetry.bandwidth_limit_bps)));
  const [maxStreamsInput, setMaxStreamsInput] = useState(String(telemetry.max_concurrent_streams));
  const [autostartInput, setAutostartInput] = useState(telemetry.autostart_enabled);
  const [dirty, setDirty] = useState(false);

  const [saving, setSaving] = useState(false);
  const [feedback, setFeedback] = useState<string | null>(null);
  const [errorText, setErrorText] = useState<string | null>(null);

  useEffect(() => {
    if (!dirty) {
      setDomainInput(telemetry.domain);
      setCapMbpsInput(String(bpsToMbps(telemetry.bandwidth_limit_bps)));
      setMaxStreamsInput(String(telemetry.max_concurrent_streams));
      setAutostartInput(telemetry.autostart_enabled);
    }
  }, [
    dirty,
    telemetry.domain,
    telemetry.bandwidth_limit_bps,
    telemetry.max_concurrent_streams,
    telemetry.autostart_enabled,
  ]);

  const throttlePct = computeThrottlePercent(
    telemetry.current_upload_bps,
    telemetry.bandwidth_limit_bps,
  );
  const waveSpeed = telemetry.host_online
    ? telemetry.current_upload_bps > 0
      ? Math.min(2.6, 0.8 + throttlePct / 50)
      : 0.45
    : 0;
  const wavePhase = telemetry.host_online
    ? Math.round((throttlePct / 100) * 34)
    : 0;

  async function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setFeedback(null);
    setErrorText(null);

    const trimmedDomain = domainInput.trim();
    if (!trimmedDomain) {
      setErrorText('Host domain name cannot be empty.');
      return;
    }

    const parsedMbps = Number(capMbpsInput);
    if (!Number.isFinite(parsedMbps) || parsedMbps < 0) {
      setErrorText('Bandwidth cap must be 0 (unlimited) or a positive MB/s value.');
      return;
    }

    const parsedStreams = Number(maxStreamsInput);
    if (!Number.isInteger(parsedStreams) || parsedStreams < 0) {
      setErrorText('Max concurrent streams must be 0 (unlimited) or a whole number.');
      return;
    }

    setSaving(true);
    try {
      await updateSettings({
        domain: trimmedDomain,
        bandwidth_limit_bps: mbpsToBps(parsedMbps),
        max_concurrent_streams: parsedStreams,
        autostart_enabled: autostartInput,
      });
      setDirty(false);
      await onSettingsSaved();
      setFeedback('Host directive saved and applied live.');
    } catch (err: unknown) {
      setErrorText(
        err instanceof AdminApiError ? err.message : 'Failed to update Host settings.',
      );
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="eu-stack-md">
      {telemetry.host_online && (
        <div className="eu-alert" data-variant="nominal" role="status">
          <div className="eu-alert-rail" aria-hidden="true" />
          <div className="eu-alert-body">
            <div className="eu-alert-head">
              <span className="eu-alert-jp" aria-hidden="true">
                正常稼働
              </span>
              <span className="eu-alert-title">TRANSPORT DATA PLANE NOMINAL</span>
            </div>
            <p className="eu-alert-desc">
              Serving {telemetry.indexed_files.toLocaleString('en-US')} indexed file(s) on{' '}
              {telemetry.public_url} with {telemetry.active_streams} active stream(s) and{' '}
              {telemetry.bandwidth_limit_bps > 0
                ? `${formatRateBPS(telemetry.bandwidth_limit_bps)} cap`
                : 'unlimited upload bandwidth'}
              .{telemetry.data_dir ? ` Data dir: ${telemetry.data_dir}` : ''}
            </p>
          </div>
        </div>
      )}

      <div className="ha-panel-grid">
        <section className="ha-card" aria-label="Live bandwidth monitor">
          <div className="ha-section-head">
            <h2 className="ha-section-title">
              LIVE TRANSPORT TELEMETRY
              <span className="ha-section-jp">帯域監視</span>
            </h2>
            <span className="eu-badge" data-variant={telemetry.host_online ? 'blue' : 'emergency'}>
              {telemetry.active_streams} ACTIVE STREAM{telemetry.active_streams === 1 ? '' : 'S'}
            </span>
          </div>

          <EvaMeter
            label={
              telemetry.bandwidth_limit_bps > 0
                ? `UPLOAD UTILIZATION (CAP ${formatRateBPS(telemetry.bandwidth_limit_bps)})`
                : 'UPLOAD UTILIZATION (UNLIMITED — 100 MB/S SCALE)'
            }
            value={throttlePct}
            min={0}
            max={100}
            low={60}
            high={85}
            optimum={20}
            segments={24}
            ticks={8}
            showValue
            box
            formatValue={() => `${formatRateBPS(telemetry.current_upload_bps)} (${throttlePct}%)`}
          />

          <EvaWaveform
            title="DATA PLANE CARRIER"
            subtitle={telemetry.host_online ? telemetry.public_url : 'OFFLINE'}
            phase={wavePhase}
            tolerance={24}
            amplitude={telemetry.host_online ? (telemetry.current_upload_bps > 0 ? 0.38 : 0.16) : 0.04}
            speed={waveSpeed}
            paused={!telemetry.host_online}
            height={148}
            readout={{
              label: 'RATE',
              value: formatRateBPS(telemetry.current_upload_bps),
            }}
            legend={[
              { label: 'UPLOAD SIGNAL', tone: 'signal' },
              { label: 'THROTTLE DELTA', tone: 'offset' },
              { label: 'HEARTBEAT CARRIER', tone: 'carrier' },
            ]}
          />
        </section>

        <section className="ha-card" aria-label="Host configuration directives">
          <div className="ha-section-head">
            <h2 className="ha-section-title">
              HOST DIRECTIVES & LIMITS
              <span className="ha-section-jp">運用設定</span>
            </h2>
            <span className="eu-inline-meta">
              APPLIED IMMEDIATELY
            </span>
          </div>

          <form className="eu-stack-sm" onSubmit={(e) => void handleSubmit(e)}>
            <div className="ha-form-grid">
              <div className="eu-field ha-form-full">
                <label className="eu-field-label" htmlFor="ha-domain-input">
                  HOST DOMAIN / WORKSPACE IDENTITY
                </label>
                <div className="eu-input-group">
                  <input
                    id="ha-domain-input"
                    type="text"
                    className="eu-input"
                    maxLength={64}
                    value={domainInput}
                    onChange={(e) => {
                      setDomainInput(e.target.value);
                      setDirty(true);
                    }}
                    placeholder="my-host"
                    required
                  />
                  {domainInput && (
                    <button
                      type="button"
                      className="eu-input-clear"
                      aria-label="Clear host domain"
                      onClick={() => {
                        setDomainInput('');
                        setDirty(true);
                      }}
                    >
                      CLR
                    </button>
                  )}
                </div>
              </div>

              <div className="eu-field">
                <label className="eu-field-label" htmlFor="ha-cap-mbps">
                  UPLOAD CAP (MB/S · 0 = UNLIMITED)
                </label>
                <input
                  id="ha-cap-mbps"
                  type="number"
                  step="0.5"
                  min="0"
                  className="eu-input"
                  value={capMbpsInput}
                  onChange={(e) => {
                    setCapMbpsInput(e.target.value);
                    setDirty(true);
                  }}
                />
              </div>

              <div className="eu-field">
                <label className="eu-field-label" htmlFor="ha-max-streams">
                  MAX STREAMS (0 = UNLIMITED)
                </label>
                <input
                  id="ha-max-streams"
                  type="number"
                  step="1"
                  min="0"
                  className="eu-input"
                  value={maxStreamsInput}
                  onChange={(e) => {
                    setMaxStreamsInput(e.target.value);
                    setDirty(true);
                  }}
                />
              </div>

              <div className="ha-form-full ha-presets" role="group" aria-label="Bandwidth cap presets">
                {BANDWIDTH_PRESETS_MBPS.map((preset) => (
                  <button
                    key={preset.label}
                    type="button"
                    className="eu-btn ha-btn-sm"
                    data-variant={Number(capMbpsInput) === preset.value ? 'primary' : undefined}
                    onClick={() => {
                      setCapMbpsInput(String(preset.value));
                      setDirty(true);
                    }}
                  >
                    {preset.label}
                  </button>
                ))}
              </div>

              <div className="ha-form-full eu-switch-row">
                <div>
                  <div className="eu-check-label">START HOSTSHARE ON OS LOGIN</div>
                  <div className="eu-inline-meta">
                    Registers per-user startup entry (Windows Run / LaunchAgent / XDG).
                  </div>
                </div>
                <Switch
                  className="eu-switch"
                  aria-label="Start HostShare on OS login"
                  checked={autostartInput}
                  onCheckedChange={(checked) => {
                    setAutostartInput(checked);
                    setDirty(true);
                  }}
                >
                  <SwitchThumb className="eu-switch-thumb" />
                </Switch>
              </div>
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

            <div className="ha-actions-row">
              <span className="eu-inline-meta">
                {dirty ? 'UNSAVED CHANGES PENDING' : 'ALL PARAMETERS SYNCHRONIZED'}
              </span>
              <div className="ha-inline-actions">
                {dirty && (
                  <button
                    type="button"
                    className="eu-btn"
                    onClick={() => {
                      setDirty(false);
                      setErrorText(null);
                      setFeedback(null);
                    }}
                  >
                    RESET
                  </button>
                )}
                <button
                  type="submit"
                  className="eu-btn"
                  data-variant="primary"
                  disabled={saving}
                >
                  {saving ? 'APPLYING...' : 'APPLY DIRECTIVE'}
                </button>
              </div>
            </div>
          </form>
        </section>
      </div>
    </div>
  );
}
