import { useEffect, useState, type FormEvent } from 'react';
import { ApiError, submitFileRequest } from '../../shared/api';
import type { FileRequestResponse } from '../../shared/types';

const MAX_CHARS = 280;

interface RequestDrawerProps {
  open: boolean;
  username: string;
  hostOnline: boolean;
  onClose: () => void;
}

export function RequestDrawer({ open, username, hostOnline, onClose }: RequestDrawerProps) {
  const [message, setMessage] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [errorText, setErrorText] = useState<string | null>(null);
  const [submitted, setSubmitted] = useState<FileRequestResponse | null>(null);

  useEffect(() => {
    if (!open) {
      return;
    }
    setSubmitted(null);
    setErrorText(null);
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') {
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, onClose]);

  if (!open) {
    return null;
  }

  const charCount = Array.from(message).length;
  const remaining = MAX_CHARS - charCount;
  const trimmed = message.trim();

  const handleSubmit = async (ev: FormEvent<HTMLFormElement>) => {
    ev.preventDefault();
    if (!trimmed) {
      setErrorText('Please enter the file or media you want to request.');
      return;
    }
    if (charCount > MAX_CHARS) {
      setErrorText(`Requests must be ${MAX_CHARS} characters or fewer.`);
      return;
    }
    setSubmitting(true);
    setErrorText(null);
    try {
      const resp = await submitFileRequest(username, trimmed);
      setSubmitted(resp);
      setMessage('');
    } catch (err: unknown) {
      if (err instanceof ApiError) {
        setErrorText(err.message);
      } else {
        setErrorText('Could not send request. Check that the Host is online.');
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      className="hs-modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-labelledby="hs-request-title"
      onClick={(ev) => {
        if (ev.target === ev.currentTarget) {
          onClose();
        }
      }}
    >
      <div className="hs-modal hs-request-modal">
        <div className="hs-modal-header">
          <div className="hs-modal-title-wrap">
            <div className="hs-modal-kicker-row">
              <span className="hs-modal-jp" aria-hidden="true">
                要請送信
              </span>
              <span className="eu-badge">1-WAY DISPATCH</span>
            </div>
            <h2 id="hs-request-title" className="hs-modal-title">
              Request a File
            </h2>
            <p className="hs-modal-subtitle">
              Send a 1-way request to the Host as <strong>{username}</strong>.
            </p>
          </div>
          <button
            type="button"
            className="eu-btn hs-btn-sm"
            aria-label="Close request drawer"
            onClick={onClose}
          >
            Close
          </button>
        </div>

        {submitted ? (
          <div className="hs-request-confirm" role="status">
            <div className="eu-alert" data-variant="nominal">
              <div className="eu-alert-rail" aria-hidden="true" />
              <div className="eu-alert-body">
                <div className="eu-alert-head">
                  <span className="eu-alert-jp" aria-hidden="true">
                    受理
                  </span>
                  <span className="eu-alert-title">REQUEST SENT TO HOST</span>
                </div>
                <p className="eu-alert-desc">
                  Submitted as <strong>{submitted.client_name}</strong> · Status:{' '}
                  {submitted.status.toUpperCase()}
                </p>
              </div>
            </div>
            <blockquote className="hs-confirm-quote">{submitted.message}</blockquote>
            <div className="hs-modal-footer">
              <button
                type="button"
                className="eu-btn hs-btn-md"
                onClick={() => setSubmitted(null)}
              >
                Send Another
              </button>
              <button
                type="button"
                className="eu-btn hs-btn-md"
                data-variant="primary"
                onClick={onClose}
              >
                Done
              </button>
            </div>
          </div>
        ) : (
          <form className="hs-request-form" onSubmit={handleSubmit}>
            <div className="eu-field">
              <label htmlFor="hs-request-textarea" className="eu-field-label">
                What file or movie are you looking for?
              </label>
              <textarea
                id="hs-request-textarea"
                className="eu-textarea hs-textarea"
                rows={4}
                maxLength={MAX_CHARS}
                placeholder="e.g. Could you share Interstellar (2014) 1080p?"
                value={message}
                disabled={submitting}
                onChange={(ev) => {
                  setMessage(ev.target.value);
                  if (errorText) {
                    setErrorText(null);
                  }
                }}
              />
            </div>

            <div className="hs-request-counter-row">
              <span
                className={`hs-char-counter ${remaining <= 20 ? 'hs-char-warn' : ''}`}
                aria-live="polite"
              >
                {charCount} / {MAX_CHARS}
              </span>
              {!hostOnline && (
                <span className="eu-badge" data-variant="emergency">
                  HOST OFFLINE
                </span>
              )}
            </div>

            {errorText && (
              <div className="eu-alert" data-variant="emergency" role="alert">
                <div className="eu-alert-hazard" aria-hidden="true" />
                <div className="eu-alert-body">
                  <div className="eu-alert-head">
                    <span className="eu-alert-jp" aria-hidden="true">
                      警告
                    </span>
                    <span className="eu-alert-title">DISPATCH FAILED</span>
                  </div>
                  <p className="eu-alert-desc">{errorText}</p>
                </div>
              </div>
            )}

            <div className="hs-modal-footer">
              <button type="button" className="eu-btn hs-btn-md" onClick={onClose}>
                Cancel
              </button>
              <button
                type="submit"
                className="eu-btn hs-btn-md"
                data-variant="primary"
                disabled={submitting || !hostOnline || trimmed.length === 0}
              >
                {submitting ? 'Sending...' : 'Send Request'}
              </button>
            </div>
          </form>
        )}
      </div>
    </div>
  );
}
