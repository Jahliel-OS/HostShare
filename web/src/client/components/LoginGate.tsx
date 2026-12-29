import { useState, type FormEvent } from 'react';
import { SegmentedControl, SegmentedControlItem } from '@ui-sdk/react/segmented-control';
import { EVA_THEMES, type EvaTheme } from '@/components/evangelion/theme';
import { ApiError, loginClient } from '../../shared/api';
import type { AuthMode, LoginResponse } from '../../shared/types';

interface LoginGateProps {
  domain: string;
  mode: AuthMode;
  initialUsername: string;
  notice?: string | null;
  pausedDownloadCount: number;
  theme: EvaTheme;
  onThemeChange: (next: EvaTheme) => void;
  onAuthenticated: (res: LoginResponse) => void;
}

export function LoginGate({
  domain,
  mode,
  initialUsername,
  notice,
  pausedDownloadCount,
  theme,
  onThemeChange,
  onAuthenticated,
}: LoginGateProps) {
  const [username, setUsername] = useState(initialUsername);
  const [password, setPassword] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const needsSecret = mode === 'static' || mode === 'dynamic';

  const handleSubmit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const cleanedUser = username.trim();
    if (!cleanedUser) {
      setError('Please enter your username to continue.');
      return;
    }
    if (needsSecret && !password.trim()) {
      setError(
        mode === 'dynamic'
          ? 'Please enter the current dynamic access code from the Host.'
          : 'Please enter the Host access password.',
      );
      return;
    }

    setSubmitting(true);
    setError(null);
    try {
      const res = await loginClient(cleanedUser, needsSecret ? password : '');
      setPassword('');
      onAuthenticated(res);
    } catch (err: unknown) {
      if (err instanceof ApiError) {
        if (err.status === 429 && err.retryAfterSeconds) {
          setError(
            `Too many failed attempts. Please wait ${err.retryAfterSeconds}s and try again.`,
          );
        } else {
          setError(err.message);
        }
      } else {
        setError('Unable to reach Host right now. Please try again.');
      }
    } finally {
      setSubmitting(false);
    }
  };

  const modeSubtitle =
    mode === 'open'
      ? 'Choose a username to track watched progress and submit file requests.'
      : mode === 'dynamic'
        ? 'Enter your username and the rotating access code provided by the Host.'
        : 'Enter your username and the Host access password to browse shared files.';

  const modeBadgeVariant = mode === 'open' ? 'mint' : mode === 'dynamic' ? undefined : 'blue';
  const modeBadgeLabel =
    mode === 'open'
      ? 'GATE: OPEN ACCESS'
      : mode === 'dynamic'
        ? 'GATE: DYNAMIC CODE'
        : 'GATE: PASSWORD';

  return (
    <div
      className="hs-login-backdrop"
      role="dialog"
      aria-modal="true"
      aria-labelledby="hs-login-title"
    >
      <div className="hs-login-card">
        <div className="hs-login-topbar">
          <div className="hs-login-badge-row">
            <span className="hs-login-jp" aria-hidden="true">
              接続認証
            </span>
            <span className="eu-badge" data-variant={modeBadgeVariant}>
              {modeBadgeLabel}
            </span>
          </div>

          <SegmentedControl<EvaTheme>
            className="eu-seg eu-theme-seg"
            aria-label="Client visual theme"
            value={theme}
            onValueChange={(next) => {
              if (next) onThemeChange(next);
            }}
          >
            {EVA_THEMES.map((item) => (
              <SegmentedControlItem key={item.id} value={item.id} className="eu-seg-item">
                {item.label}
              </SegmentedControlItem>
            ))}
          </SegmentedControl>
        </div>

        <div className="hs-login-header">
          <span className="hs-login-kicker">HOSTSHARE CLIENT ACCESS TERMINAL</span>
          <h1 id="hs-login-title" className="hs-login-domain">
            HOSTSHARE // {domain}
          </h1>
          <p className="hs-login-subtitle">{modeSubtitle}</p>
        </div>

        {notice && (
          <div className="eu-alert" role="status">
            <div className="eu-alert-rail" aria-hidden="true" />
            <div className="eu-alert-body">
              <div className="eu-alert-head">
                <span className="eu-alert-jp" aria-hidden="true">
                  通知
                </span>
                <span className="eu-alert-title">SESSION UPDATE</span>
              </div>
              <p className="eu-alert-desc">{notice}</p>
            </div>
          </div>
        )}

        {pausedDownloadCount > 0 && (
          <div className="eu-alert" data-variant="nominal" role="status">
            <div className="eu-alert-rail" aria-hidden="true" />
            <div className="eu-alert-body">
              <div className="eu-alert-head">
                <span className="eu-alert-jp" aria-hidden="true">
                  転送保持
                </span>
                <span className="eu-alert-title">
                  {pausedDownloadCount} RESUMABLE DOWNLOAD(S) PRESERVED
                </span>
              </div>
              <p className="eu-alert-desc">
                Sign in to resume automatically from your exact saved byte offset.
              </p>
            </div>
          </div>
        )}

        <form className="hs-login-form" onSubmit={(e) => void handleSubmit(e)}>
          <div className="eu-field">
            <label htmlFor="hs-login-username" className="eu-field-label">
              Username
            </label>
            <input
              id="hs-login-username"
              type="text"
              className="eu-input hs-login-input"
              value={username}
              maxLength={64}
              autoComplete="username"
              placeholder="e.g. alex"
              onChange={(e) => setUsername(e.target.value)}
              disabled={submitting}
              autoFocus
            />
          </div>

          {needsSecret && (
            <div className="eu-field">
              <label htmlFor="hs-login-secret" className="eu-field-label">
                {mode === 'dynamic' ? 'Dynamic Access Code' : 'Host Password'}
              </label>
              <input
                id="hs-login-secret"
                type={mode === 'dynamic' ? 'text' : 'password'}
                className="eu-input hs-login-input"
                value={password}
                autoComplete={mode === 'dynamic' ? 'one-time-code' : 'current-password'}
                placeholder={mode === 'dynamic' ? 'XXXX-XXXX-XXXX' : 'Enter Host password'}
                onChange={(e) => setPassword(e.target.value)}
                disabled={submitting}
              />
            </div>
          )}

          {error && (
            <div className="eu-alert" data-variant="emergency" role="alert">
              <div className="eu-alert-hazard" aria-hidden="true" />
              <div className="eu-alert-body">
                <div className="eu-alert-head">
                  <span className="eu-alert-jp" aria-hidden="true">
                    拒否
                  </span>
                  <span className="eu-alert-title">ACCESS DENIED</span>
                </div>
                <p className="eu-alert-desc">{error}</p>
              </div>
            </div>
          )}

          <button
            type="submit"
            className="eu-btn hs-btn-md hs-login-submit"
            data-variant="primary"
            disabled={submitting}
          >
            {submitting ? 'AUTHENTICATING...' : 'CONNECT TO HOST'}
          </button>
        </form>
      </div>
    </div>
  );
}
