import { useEffect, useRef, useState } from 'react';
import { fileContentUrl } from '../../shared/api';
import type { ConnectionStatus, FileItem, WatchedRecord } from '../../shared/types';
import type { DownloadTask } from '../download/types';
import { extractFileExtension, isBrowserPlayableVideo } from '../media';
import { formatBytes, formatDateShort } from '../sorting';

interface MediaModalProps {
  file: FileItem;
  folderLabel?: string;
  watched?: WatchedRecord;
  downloadTask?: DownloadTask;
  connection: ConnectionStatus;
  onClose: () => void;
  onDownload: (file: FileItem) => void;
  onSaveReady?: (taskId: string) => void;
  onSaveProgress: (file: FileItem, watched: boolean, positionSeconds: number) => void;
}

export function MediaModal({
  file,
  folderLabel,
  watched,
  downloadTask,
  connection,
  onClose,
  onDownload,
  onSaveReady,
  onSaveProgress,
}: MediaModalProps) {
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const pausedByDisconnectRef = useRef(false);
  const savedTimeRef = useRef<number>(watched?.position_seconds ?? 0);
  const lastSavedStampRef = useRef<number>(0);

  const [streamRev, setStreamRev] = useState(0);
  const [tapToResume, setTapToResume] = useState(false);
  const [videoPlaybackFailed, setVideoPlaybackFailed] = useState(false);

  const isWatched = Boolean(watched?.watched);
  const hostOnline = connection === 'online';
  const canStreamVideo = isBrowserPlayableVideo(file);

  useEffect(() => {
    setVideoPlaybackFailed(false);
    setStreamRev(0);
    setTapToResume(false);
  }, [file.id]);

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
    if (!canStreamVideo || videoPlaybackFailed) {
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
  }, [hostOnline, file, isWatched, canStreamVideo, videoPlaybackFailed, onSaveProgress]);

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
      Number.isFinite(video.duration) &&
      video.duration > 0 &&
      video.currentTime / video.duration >= 0.9;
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
      ? `${fileContentUrl(file.id, 'stream')}&rev=${streamRev}`
      : fileContentUrl(file.id, 'stream');
  const extLabel = extractFileExtension(file.name).toUpperCase();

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
            <div className="hs-modal-kicker-row">
              <span className="hs-modal-jp" aria-hidden="true">
                媒体再生
              </span>
              <span className="eu-badge" data-variant={file.media_type === 'image' ? 'mint' : undefined}>
                {file.media_type.toUpperCase()}
              </span>
            </div>
            <h2 id="hs-media-modal-title" className="hs-modal-title" title={file.name}>
              {file.name}
            </h2>
            <p className="hs-modal-subtitle">
              {folderLabel ? `${folderLabel} · ` : ''}
              {formatBytes(file.size_bytes)} · {file.mime_type} · {formatDateShort(file.modified_at)}
            </p>
          </div>
          <button
            type="button"
            className="eu-btn hs-btn-sm"
            aria-label="Close preview"
            onClick={onClose}
          >
            Close
          </button>
        </div>

        <div className="hs-media-stage">
          {file.media_type === 'video' && canStreamVideo && !videoPlaybackFailed && (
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
                onError={() => {
                  if (hostOnline) {
                    setVideoPlaybackFailed(true);
                  }
                }}
              />
              {!hostOnline && (
                <div className="hs-media-status-bar hs-media-status-alert" role="status">
                  <strong>HOST OFFLINE</strong>
                  <span>
                    Playback paused at {Math.floor(savedTimeRef.current)}s. Will resume
                    automatically on reconnect.
                  </span>
                </div>
              )}
              {tapToResume && hostOnline && (
                <div className="hs-media-status-bar">
                  <span>Host reconnected.</span>
                  <button
                    type="button"
                    className="eu-btn hs-btn-sm"
                    data-variant="primary"
                    onClick={handleManualResume}
                  >
                    Tap to Resume
                  </button>
                </div>
              )}
            </div>
          )}

          {file.media_type === 'video' && (!canStreamVideo || videoPlaybackFailed) && (
            <div className="hs-file-preview-card">
              <span className="hs-fallback-ext hs-preview-ext">{extLabel || 'VIDEO'}</span>
              <p className="hs-file-preview-label">
                In-browser video playback is not supported for {extLabel || 'this video container'}.
              </p>
              <p className="hs-file-preview-meta">
                Download <strong>{file.name}</strong> directly to play it in VLC, MPV, or your
                device&apos;s native media player.
              </p>
            </div>
          )}

          {file.media_type === 'image' && (
            <img
              src={fileContentUrl(file.id, 'stream')}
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
              <span className="hs-fallback-ext hs-preview-ext">{extLabel || 'FILE'}</span>
              <p className="hs-file-preview-label">
                Direct browser preview is unavailable for this file type.
              </p>
              <p className="hs-file-preview-meta">
                Use the download button below to save <strong>{file.name}</strong>.
              </p>
            </div>
          )}
        </div>

        <div className="hs-modal-footer">
          <button
            type="button"
            className="eu-btn hs-btn-md"
            data-variant={isWatched ? 'nominal' : undefined}
            onClick={() => onSaveProgress(file, !isWatched, savedTimeRef.current)}
          >
            {isWatched ? 'Mark Unwatched' : 'Mark Watched'}
          </button>
          {(() => {
            const pct =
              downloadTask && downloadTask.totalBytes > 0
                ? Math.min(
                    100,
                    Math.round((downloadTask.bytesReceived / downloadTask.totalBytes) * 100),
                  )
                : 0;
            if (downloadTask?.status === 'starting') {
              return (
                <button type="button" className="eu-btn hs-btn-md" data-variant="primary" disabled>
                  Preparing Download...
                </button>
              );
            }
            if (downloadTask?.status === 'downloading') {
              return (
                <button type="button" className="eu-btn hs-btn-md" data-variant="primary" disabled>
                  Downloading ({pct}%)...
                </button>
              );
            }
            if (
              downloadTask?.status === 'paused_offline' ||
              downloadTask?.status === 'paused_auth' ||
              downloadTask?.status === 'paused_user'
            ) {
              return (
                <button type="button" className="eu-btn hs-btn-md" data-variant="primary" disabled>
                  Download Paused ({pct}%)
                </button>
              );
            }
            if (downloadTask?.status === 'ready_to_save' && onSaveReady) {
              return (
                <button
                  type="button"
                  className="eu-btn hs-btn-md"
                  data-variant="primary"
                  onClick={() => onSaveReady(downloadTask.id)}
                >
                  Save File ({formatBytes(file.size_bytes)})
                </button>
              );
            }
            return (
              <button
                type="button"
                className="eu-btn hs-btn-md"
                data-variant="primary"
                disabled={!hostOnline}
                onClick={() => onDownload(file)}
              >
                Download ({formatBytes(file.size_bytes)})
              </button>
            );
          })()}
        </div>
      </div>
    </div>
  );
}
