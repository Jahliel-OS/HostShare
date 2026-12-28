import { useState, type FormEvent } from 'react';
import { ApiError, loginClient } from '../../shared/api';
import type { AuthMode, LoginResponse } from '../../shared/types';

interface LoginGateProps {
  domain: string;
  mode: AuthMode;
  initialUsername: string;
  notice?: string | null;
  pausedDownloadCount: number;
  onAuthenticated: (res: LoginResponse) => void;
}

export function LoginGate({
  domain,
  mode,
  initialUsername,
  notice,
  pausedDownloadCount,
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
          setError(`Too many failed attempts. Please wait ${err.retryAfterSeconds}s and try again.`);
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

  return (
    <div className="hs-login-backdrop" role="dialog" aria-modal="true" aria-labelledby="hs-login-title">
      <div className="hs-login-card">
        <div className="hs-login-header">
          <div className="hs-login-badge-row">
            <span className="hs-logo-dot" aria-hidden="true" />
            <span className="hs-login-mode-pill">
              {mode === 'open'
                ? 'Open Access'
                : mode === 'dynamic'
                  ? 'Rotating Access Code'
                  : 'Password Protected'}
            </span>
          </div>
          <h1 id="hs-login-title" className="hs-login-domain">
            {domain}
          </h1>
          <p className="hs-login-subtitle">{modeSubtitle}</p>
        </div>

        {notice && (
          <div className="hs-auth-banner" role="status">
            <strong>Session Update</strong>
            <span>{notice}</span>
          </div>
        )}

        {pausedDownloadCount > 0 && (
          <div className="hs-auth-banner" role="status">
            <strong>{pausedDownloadCount} resumable download(s) preserved</strong>
            <span>Sign in to resume from your exact saved byte offset.</span>
          </div>
        )}

        <form className="hs-login-form" onSubmit={(e) => void handleSubmit(e)}>
          <div className="hs-form-group">
            <label htmlFor="hs-login-username" className="hs-field-label">
              Username
            </label>
            <input
              id="hs-login-username"
              type="text"
              className="hs-input hs-login-input"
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
            <div className="hs-form-group">
              <label htmlFor="hs-login-secret" className="hs-field-label">
                {mode === 'dynamic' ? 'Dynamic Access Code' : 'Host Password'}
              </label>
              <input
                id="hs-login-secret"
                type={mode === 'dynamic' ? 'text' : 'password'}
                className="hs-input hs-login-input"
                value={password}
                autoComplete={mode === 'dynamic' ? 'one-time-code' : 'current-password'}
                placeholder={mode === 'dynamic' ? 'XXXX-XXXX-XXXX' : 'Enter Host password'}
                onChange={(e) => setPassword(e.target.value)}
                disabled={submitting}
              />
            </div>
          )}

          {error && (
            <p className="hs-form-error" role="alert">
              {error}
            </p>
          )}

          <button
            type="submit"
            className="hs-btn hs-btn-primary hs-login-submit"
            disabled={submitting}
          >
            {submitting ? 'Signing in...' : 'Connect to Host'}
          </button>
        </form>
      </div>
    </div>
  );
}
