import { useEffect, useState, type FormEvent } from 'react';
import { EvaClockDigits, EvaCountdownDigits } from '@/components/evangelion/seven-seg';
import type { AuthMode } from '../../shared/types';
import { AdminApiError } from '../api';
import {
  computeCountdownParts,
  revokeAdminSession,
  rotateDynamicCode,
  updateAdminAuth,
  type AdminAuthResponse,
  type AdminSessionItem,
  type AuditLogItem,
} from '../securityApi';
import { SecurityTables } from './SecurityTables';

interface SecurityPanelProps {
  authState: AdminAuthResponse;
  sessions: readonly AdminSessionItem[];
  auditLogs: readonly AuditLogItem[];
  onRefresh: () => Promise<void>;
}

const TTL_PRESETS = [
  { label: '15M', seconds: 900 },
  { label: '1H', seconds: 3600 },
  { label: '24H', seconds: 86400 },
] as const;

export function SecurityPanel({
  authState,
  sessions,
  auditLogs,
  onRefresh,
}: SecurityPanelProps) {
  const [selectedMode, setSelectedMode] = useState<AuthMode>(authState.mode);
  const [staticPassword, setStaticPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [dynamicTTL, setDynamicTTL] = useState<number>(authState.dynamic_ttl_seconds || 3600);

  const [saving, setSaving] = useState(false);
  const [rotating, setRotating] = useState(false);
  const [revokingId, setRevokingId] = useState<string | null>(null);
  const [copiedCode, setCopiedCode] = useState(false);
  const [feedback, setFeedback] = useState<{ ok: boolean; text: string } | null>(null);
  const [nowMs, setNowMs] = useState<number>(() => Date.now());

  useEffect(() => {
    setSelectedMode(authState.mode);
    setDynamicTTL(authState.dynamic_ttl_seconds || 3600);
  }, [authState.mode, authState.dynamic_ttl_seconds]);

  useEffect(() => {
    if (authState.mode !== 'dynamic' || !authState.dynamic_expires_at) {
      return;
    }
    const tick = window.setInterval(() => {
      const now = Date.now();
      setNowMs(now);
      const target = Date.parse(authState.dynamic_expires_at ?? '');
      if (Number.isFinite(target) && now >= target + 500) {
        void onRefresh();
      }
    }, 100);
    return () => window.clearInterval(tick);
  }, [authState.mode, authState.dynamic_expires_at, onRefresh]);

  const countdown = computeCountdownParts(authState.dynamic_expires_at, nowMs);

  const handleSaveAuth = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    setFeedback(null);

    if (selectedMode === 'static') {
      if (staticPassword !== '' && staticPassword !== confirmPassword) {
        setFeedback({ ok: false, text: 'Static password confirmation does not match.' });
        return;
      }
      if (!authState.has_static_password && staticPassword.trim() === '') {
        setFeedback({ ok: false, text: 'Enter a static password before enabling static mode.' });
        return;
      }
    }

    setSaving(true);
    try {
      await updateAdminAuth({
        mode: selectedMode,
        static_password:
          selectedMode === 'static' && staticPassword.trim() !== '' ? staticPassword : undefined,
        dynamic_ttl_seconds: dynamicTTL,
      });
      setStaticPassword('');
      setConfirmPassword('');
      setFeedback({ ok: true, text: `Access policy updated to ${selectedMode.toUpperCase()} mode.` });
      await onRefresh();
    } catch (err: unknown) {
      setFeedback({
        ok: false,
        text: err instanceof AdminApiError ? err.message : 'Failed to update access settings.',
      });
    } finally {
      setSaving(false);
    }
  };

  const handleRotateNow = async () => {
    setRotating(true);
    setFeedback(null);
    try {
      await rotateDynamicCode();
      setFeedback({
        ok: true,
        text: 'Dynamic code rotated. Existing client sessions and downloads remain uninterrupted.',
      });
      await onRefresh();
    } catch (err: unknown) {
      setFeedback({
        ok: false,
        text: err instanceof AdminApiError ? err.message : 'Failed to rotate access code.',
      });
    } finally {
      setRotating(false);
    }
  };

  const handleCopyCode = async () => {
    if (!authState.dynamic_code) return;
    try {
      await navigator.clipboard.writeText(authState.dynamic_code);
      setCopiedCode(true);
      window.setTimeout(() => setCopiedCode(false), 1800);
    } catch {
      setFeedback({ ok: false, text: 'Clipboard copy blocked; copy the code manually.' });
    }
  };

  const handleRevoke = async (session: AdminSessionItem) => {
    setRevokingId(session.id);
    setFeedback(null);
    try {
      await revokeAdminSession(session.id);
      setFeedback({
        ok: true,
        text: `Revoked session for "${session.username}" (${session.client_ip}).`,
      });
      await onRefresh();
    } catch (err: unknown) {
      setFeedback({
        ok: false,
        text: err instanceof AdminApiError ? err.message : 'Failed to revoke session.',
      });
    } finally {
      setRevokingId(null);
    }
  };

  return (
    <div className="ha-stack">
      <div className="ha-panel-grid">
        <section className="ha-card" aria-label="Host Access Policy">
          <div className="ha-section-head">
            <h2 className="ha-section-title">
              ACCESS &amp; CREDENTIAL GATE
              <span className="ha-section-jp" aria-hidden="true">
                認証制御
              </span>
            </h2>
            <span className="eu-badge" data-variant={authState.mode === 'open' ? undefined : 'mint'}>
              ACTIVE: {authState.mode.toUpperCase()}
            </span>
          </div>

          <form onSubmit={(e) => void handleSaveAuth(e)} className="ha-form-grid">
            <div className="eu-field ha-form-full">
              <span className="eu-field-label">ACCESS MODE</span>
              <div className="ha-mode-group" role="radiogroup" aria-label="Host access mode">
                {(['open', 'static', 'dynamic'] as const).map((mode) => (
                  <button
                    key={mode}
                    type="button"
                    role="radio"
                    aria-checked={selectedMode === mode}
                    className={`eu-btn ha-btn-sm ${selectedMode === mode ? 'ha-mode-active' : ''}`}
                    data-variant={selectedMode === mode ? 'primary' : undefined}
                    onClick={() => setSelectedMode(mode)}
                  >
                    {mode === 'open'
                      ? 'OPEN (USERNAME)'
                      : mode === 'static'
                        ? 'STATIC PASSWORD'
                        : 'DYNAMIC CODE'}
                  </button>
                ))}
              </div>
            </div>

            {selectedMode === 'static' && (
              <>
                <div className="eu-field">
                  <label className="eu-field-label" htmlFor="ha-static-pw">
                    {authState.has_static_password ? 'REPLACE STATIC PASSWORD' : 'STATIC PASSWORD'}
                  </label>
                  <input
                    id="ha-static-pw"
                    type="password"
                    className="eu-input"
                    value={staticPassword}
                    placeholder={
                      authState.has_static_password
                        ? 'Leave blank to keep existing hash'
                        : 'Enter domain password'
                    }
                    onChange={(e) => setStaticPassword(e.target.value)}
                    autoComplete="new-password"
                  />
                </div>
                <div className="eu-field">
                  <label className="eu-field-label" htmlFor="ha-static-confirm">
                    CONFIRM PASSWORD
                  </label>
                  <input
                    id="ha-static-confirm"
                    type="password"
                    className="eu-input"
                    value={confirmPassword}
                    placeholder="Re-enter password"
                    onChange={(e) => setConfirmPassword(e.target.value)}
                    autoComplete="new-password"
                  />
                </div>
                <div className="ha-form-full ha-inline-actions">
                  <span
                    className="eu-badge"
                    data-variant={authState.has_static_password ? 'mint' : undefined}
                  >
                    {authState.has_static_password
                      ? 'ARGON2ID HASH STORED AT REST'
                      : 'NO PASSWORD HASH STORED YET'}
                  </span>
                </div>
              </>
            )}

            {selectedMode === 'dynamic' && (
              <div className="eu-field ha-form-full">
                <span className="eu-field-label">ROTATION TTL WINDOW</span>
                <div className="ha-presets">
                  {TTL_PRESETS.map((preset) => (
                    <button
                      key={preset.seconds}
                      type="button"
                      className="eu-btn ha-btn-sm"
                      data-variant={dynamicTTL === preset.seconds ? 'primary' : undefined}
                      onClick={() => setDynamicTTL(preset.seconds)}
                    >
                      {preset.label}
                    </button>
                  ))}
                </div>
              </div>
            )}

            {feedback && (
              <div
                className={`ha-form-full ${feedback.ok ? 'ha-feedback' : 'ha-feedback-err'}`}
                role="status"
              >
                {feedback.text}
              </div>
            )}

            <div className="ha-form-full ha-actions-row">
              <button type="submit" className="eu-btn" data-variant="primary" disabled={saving}>
                {saving ? 'APPLYING...' : 'APPLY ACCESS POLICY'}
              </button>
              {authState.mode === 'dynamic' && (
                <button
                  type="button"
                  className="eu-btn"
                  disabled={rotating}
                  onClick={() => void handleRotateNow()}
                >
                  {rotating ? 'ROTATING...' : 'ROTATE NOW'}
                </button>
              )}
            </div>
          </form>
        </section>

        <section className="ha-card" aria-label="Dynamic Access Code Countdown">
          <div className="ha-section-head">
            <h2 className="ha-section-title">
              DYNAMIC ACCESS CODE
              <span className="ha-section-jp" aria-hidden="true">
                活動限界
              </span>
            </h2>
            <span className="eu-badge" data-variant={authState.mode === 'dynamic' ? 'mint' : undefined}>
              {authState.mode === 'dynamic' ? 'ROTATING' : 'STANDBY'}
            </span>
          </div>

          {authState.mode === 'dynamic' && authState.dynamic_code ? (
            <>
              <div className="ha-code-bar">
                <code className="ha-code-value" data-testid="dynamic-access-code">
                  {authState.dynamic_code}
                </code>
                <div className="ha-inline-actions">
                  <button
                    type="button"
                    className="eu-btn ha-btn-sm"
                    onClick={() => void handleCopyCode()}
                  >
                    {copiedCode ? 'COPIED' : 'COPY CODE'}
                  </button>
                  <button
                    type="button"
                    className="eu-btn ha-btn-sm"
                    data-variant="primary"
                    disabled={rotating}
                    onClick={() => void handleRotateNow()}
                  >
                    ROTATE NOW
                  </button>
                </div>
              </div>

              <div
                className="eu-countdown-chassis ha-countdown-compact"
                data-power={countdown.isCritical ? 'internal' : 'external'}
                aria-label="Dynamic access code time remaining"
              >
                <div className="eu-cd-beam-top" aria-hidden="true" />
                <div className="ha-cd-body">
                  <div className="eu-cd-head">
                    <span className="eu-cd-jp" aria-hidden="true">
                      有効期限まで
                    </span>
                    <span className="eu-cd-en">CODE ROTATION COUNTDOWN</span>
                  </div>
                  {countdown.shortDisplay ? (
                    <EvaCountdownDigits
                      mins={countdown.mins}
                      secs={countdown.secs}
                      centis={countdown.centis}
                      className="eu-cd-svg ha-cd-svg"
                    />
                  ) : (
                    <EvaClockDigits
                      hours={countdown.hours}
                      mins={countdown.mins}
                      secs={countdown.secs}
                      className="eu-cd-svg ha-cd-svg"
                    />
                  )}
                  <div className="ha-cd-foot">
                    <span>TTL: {Math.round(authState.dynamic_ttl_seconds / 60)} MIN</span>
                    <span>ACTIVE SESSIONS PRESERVED ON ROTATION</span>
                  </div>
                </div>
              </div>
            </>
          ) : (
            <div className="ha-empty">
              Switch to <strong>DYNAMIC CODE</strong> mode to generate a time-limited rotating
              access code with live EVA-UI countdown. Existing sessions and resumable downloads
              never drop on rotation.
            </div>
          )}
        </section>
      </div>

      <SecurityTables
        sessions={sessions}
        auditLogs={auditLogs}
        revokingId={revokingId}
        onRefresh={() => void onRefresh()}
        onRevoke={(s) => void handleRevoke(s)}
      />
    </div>
  );
}
