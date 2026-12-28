import { useEffect, useRef, useState } from 'react';
import { fileContentUrl } from '../../shared/api';
import type { ConnectionStatus, FileItem, WatchedRecord } from '../../shared/types';
import { formatBytes, formatDateShort } from '../sorting';

interface MediaModalProps {
  file: FileItem;
  watched?: WatchedRecord;
  connection: ConnectionStatus;
  onClose: () => void;
  onDownload: (file: FileItem) => void;
  onSaveProgress: (file: FileItem, watched: boolean, positionSeconds: number) => void;
}

export function MediaModal({
  file,
  watched,
  connection,
  onClose,
  onDownload,
  onSaveProgress,
}: MediaModalProps) {
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const pausedByDisconnectRef = useRef(false);
  const savedTimeRef = useRef<number>(watched?.position_seconds ?? 0);
  const lastSavedStampRef = useRef<number>(0);

  const [streamRev, setStreamRev] = useState(0);
  const [tapToResume, setTapToResume] = useState(false);

  const isWatched = Boolean(watched?.watched);
  const hostOnline = connection === 'online';

  useEffect(() => {
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') {
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onClose]);

  // Auto-pause video when Host disconnects; auto-seek & resume via Range on reconnect.
  useEffect(() => {
    if (file.media_type !== 'video') {
      return;
    }
    const video = videoRef.current;
    if (!video) {
      return;
    }

    if (!hostOnline) {
      if (!video.paused) {
        pausedByDisconnectRef.current = true;
      }
      if (Number.isFinite(video.currentTime) && video.currentTime > 0) {
        savedTimeRef.current = video.currentTime;
        onSaveProgress(file, isWatched, video.currentTime);
      }
      video.pause();
      setTapToResume(false);
      return;
    }

    if (pausedByDisconnectRef.current) {
      pausedByDisconnectRef.current = false;
      setStreamRev((prev) => prev + 1);
    }
  }, [hostOnline, file, isWatched, onSaveProgress]);

  const handleVideoLoadedMetadata = () => {
    const video = videoRef.current;
    if (!video) {
      return;
    }
    if (savedTimeRef.current > 0 && savedTimeRef.current < (video.duration || Infinity)) {
      try {
        video.currentTime = savedTimeRef.current;
      } catch {
        // Ignore seek errors on short/unseekable clips.
      }
    }
    if (streamRev > 0 && hostOnline) {
      void video.play().catch(() => {
        setTapToResume(true);
      });
    }
  };

  const handleTimeUpdate = () => {
    const video = videoRef.current;
    if (!video || !Number.isFinite(video.currentTime)) {
      return;
    }
    savedTimeRef.current = video.currentTime;
    const now = Date.now();
    const nearEnd =
      Number.isFinite(video.duration) && video.duration > 0 && video.currentTime / video.duration >= 0.9;
    if (nearEnd && !isWatched) {
      lastSavedStampRef.current = now;
      onSaveProgress(file, true, video.currentTime);
      return;
    }
    if (now - lastSavedStampRef.current >= 5000) {
      lastSavedStampRef.current = now;
      onSaveProgress(file, isWatched, video.currentTime);
    }
  };

  const handleVideoEnded = () => {
    onSaveProgress(file, true, 0);
  };

  const handleManualResume = () => {
    const video = videoRef.current;
    if (!video) {
      return;
    }
    setTapToResume(false);
    void video.play().catch(() => {
      setTapToResume(true);
    });
  };

  const streamSrc =
    streamRev > 0
      ? `${fileContentUrl(file.id)}?rev=${streamRev}`
      : fileContentUrl(file.id);

  return (
    <div
      className="hs-modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-labelledby="hs-media-modal-title"
      onClick={(ev) => {
        if (ev.target === ev.currentTarget) {
          onClose();
        }
      }}
    >
      <div className="hs-modal hs-media-modal">
        <div className="hs-modal-header">
          <div className="hs-modal-title-wrap">
            <h2 id="hs-media-modal-title" className="hs-modal-title" title={file.name}>
              {file.name}
            </h2>
            <p className="hs-modal-subtitle">
              {formatBytes(file.size_bytes)} · {file.mime_type} · {formatDateShort(file.modified_at)}
            </p>
          </div>
          <button
            type="button"
            className="hs-btn hs-btn-ghost hs-btn-sm"
            aria-label="Close preview"
            onClick={onClose}
          >
            Close
          </button>
        </div>

        <div className="hs-media-stage">
          {file.media_type === 'video' && (
            <div className="hs-video-wrap">
              <video
                ref={videoRef}
                key={streamSrc}
                className="hs-video-player"
                src={streamSrc}
                controls
                playsInline
                preload="metadata"
                onLoadedMetadata={handleVideoLoadedMetadata}
                onTimeUpdate={handleTimeUpdate}
                onEnded={handleVideoEnded}
              />
              {!hostOnline && (
                <div className="hs-media-overlay" role="status">
                  Host Offline — Playback paused at {Math.floor(savedTimeRef.current)}s. Will resume
                  automatically on reconnect.
                </div>
              )}
              {tapToResume && hostOnline && (
                <div className="hs-media-overlay">
                  <span>Host reconnected.</span>
                  <button
                    type="button"
                    className="hs-btn hs-btn-primary hs-btn-sm"
                    onClick={handleManualResume}
                  >
                    Tap to Resume
                  </button>
                </div>
              )}
            </div>
          )}

          {file.media_type === 'image' && (
            <img
              src={fileContentUrl(file.id)}
              alt={file.name}
              className="hs-image-preview"
              onLoad={() => {
                if (!isWatched) {
                  onSaveProgress(file, true, 0);
                }
              }}
            />
          )}

          {file.media_type === 'other' && (
            <div className="hs-file-preview-card">
              <p className="hs-file-preview-label">Direct browser preview is unavailable for this file type.</p>
              <p className="hs-file-preview-meta">
                Use the resumable download button below to save <strong>{file.name}</strong>.
              </p>
            </div>
          )}
        </div>

        <div className="hs-modal-footer">
          <button
            type="button"
            className="hs-btn hs-btn-ghost"
            onClick={() => onSaveProgress(file, !isWatched, savedTimeRef.current)}
          >
            {isWatched ? 'Mark Unwatched' : 'Mark Watched'}
          </button>
          <button
            type="button"
            className="hs-btn hs-btn-primary"
            disabled={!hostOnline}
            onClick={() => onDownload(file)}
          >
            Download ({formatBytes(file.size_bytes)})
          </button>
        </div>
      </div>
    </div>
  );
}
