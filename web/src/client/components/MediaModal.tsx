import { useEffect, useRef } from 'react';
import { fileContentUrl, filePreviewUrl } from '../../shared/api';
import type { ConnectionStatus, FileItem, WatchedRecord } from '../../shared/types';
import type { DownloadTask } from '../download/types';
import { extractFileExtension, isPdfFile } from '../media';
import { formatBytes, formatDateShort } from '../sorting';
import { HlsVideoPlayer } from './HlsVideoPlayer';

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
  const savedTimeRef = useRef<number>(watched?.position_seconds ?? 0);
  const isWatched = Boolean(watched?.watched);
  const hostOnline = connection === 'online';
  const extLabel = extractFileExtension(file.name).toUpperCase();
  const isPdf = isPdfFile(file);

  useEffect(() => {
    savedTimeRef.current = watched?.position_seconds ?? 0;
  }, [file.id, watched?.position_seconds]);

  useEffect(() => {
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') {
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onClose]);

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
                {isPdf ? 'PDF' : file.media_type.toUpperCase()}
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
          {file.media_type === 'video' && (
            <HlsVideoPlayer
              file={file}
              watched={watched}
              connection={connection}
              savedTimeRef={savedTimeRef}
              onSaveProgress={onSaveProgress}
            />
          )}

          {file.media_type === 'image' && (
            <img
              src={filePreviewUrl(file.id)}
              alt={file.name}
              className="hs-image-preview"
              onLoad={() => {
                if (!isWatched) {
                  onSaveProgress(file, true, 0);
                }
              }}
            />
          )}

          {file.media_type === 'other' && isPdf && (
            <iframe
              src={fileContentUrl(file.id, 'preview')}
              title={file.name}
              className="hs-pdf-preview"
              onLoad={() => {
                if (!isWatched) {
                  onSaveProgress(file, true, 0);
                }
              }}
            />
          )}

          {file.media_type === 'other' && !isPdf && (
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
