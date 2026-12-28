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
            <h2 id="hs-request-title" className="hs-modal-title">
              Request a File
            </h2>
            <p className="hs-modal-subtitle">
              Send a 1-way request to the Host as <strong>{username}</strong>.
            </p>
          </div>
          <button
            type="button"
            className="hs-btn hs-btn-ghost hs-btn-sm"
            aria-label="Close request drawer"
            onClick={onClose}
          >
            Close
          </button>
        </div>

        {submitted ? (
          <div className="hs-request-confirm" role="status">
            <p className="hs-confirm-title">Request sent to Host</p>
            <blockquote className="hs-confirm-quote">{submitted.message}</blockquote>
            <p className="hs-confirm-meta">
              Submitted as <strong>{submitted.client_name}</strong> · Status: {submitted.status}
            </p>
            <div className="hs-modal-footer">
              <button
                type="button"
                className="hs-btn hs-btn-secondary"
                onClick={() => setSubmitted(null)}
              >
                Send Another
              </button>
              <button type="button" className="hs-btn hs-btn-primary" onClick={onClose}>
                Done
              </button>
            </div>
          </div>
        ) : (
          <form className="hs-request-form" onSubmit={handleSubmit}>
            <label htmlFor="hs-request-textarea" className="hs-field-label">
              What file or movie are you looking for?
            </label>
            <textarea
              id="hs-request-textarea"
              className="hs-textarea"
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

            <div className="hs-request-counter-row">
              <span
                className={`hs-char-counter ${remaining <= 20 ? 'hs-char-warn' : ''}`}
                aria-live="polite"
              >
                {charCount} / {MAX_CHARS}
              </span>
              {!hostOnline && (
                <span className="hs-inline-warn">Host is currently offline.</span>
              )}
            </div>

            {errorText && (
              <p className="hs-form-error" role="alert">
                {errorText}
              </p>
            )}

            <div className="hs-modal-footer">
              <button type="button" className="hs-btn hs-btn-ghost" onClick={onClose}>
                Cancel
              </button>
              <button
                type="submit"
                className="hs-btn hs-btn-primary"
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
