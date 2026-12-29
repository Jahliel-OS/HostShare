import { useState } from 'react';
import { fileThumbUrl } from '../../shared/api';
import type { FileItem, WatchedRecord } from '../../shared/types';
import type { DownloadTask } from '../download/types';
import { formatBytes, formatDateShort } from '../sorting';

interface FileCardProps {
  file: FileItem;
  watched?: WatchedRecord;
  downloadTask?: DownloadTask;
  folderBadge?: string;
  onOpenFolder?: () => void;
  hostOnline: boolean;
  onOpen: (file: FileItem) => void;
  onDownload: (file: FileItem) => void;
  onSaveReady?: (taskId: string) => void;
  onToggleWatched: (file: FileItem) => void;
}

export function FileCard({
  file,
  watched,
  downloadTask,
  folderBadge,
  onOpenFolder,
  hostOnline,
  onOpen,
  onDownload,
  onSaveReady,
  onToggleWatched,
}: FileCardProps) {
  const [thumbFailed, setThumbFailed] = useState(false);
  const showThumb = file.has_thumbnail && !thumbFailed;
  const isWatched = Boolean(watched?.watched);

  const badgeLabel =
    file.media_type === 'video' ? 'VIDEO' : file.media_type === 'image' ? 'IMAGE' : 'FILE';

  const pct =
    downloadTask && downloadTask.totalBytes > 0
      ? Math.min(100, Math.round((downloadTask.bytesReceived / downloadTask.totalBytes) * 100))
      : 0;

  const showCardProgress =
    downloadTask !== undefined &&
    (downloadTask.status === 'starting' ||
      downloadTask.status === 'downloading' ||
      downloadTask.status === 'paused_offline' ||
      downloadTask.status === 'paused_auth' ||
      downloadTask.status === 'paused_user');

  return (
    <article className="hs-card" data-file-id={file.id}>
      <button
        type="button"
        className="hs-card-media"
        onClick={() => onOpen(file)}
        aria-label={`Open ${file.name}`}
      >
        {showThumb ? (
          <img
            src={fileThumbUrl(file.id)}
            alt={file.name}
            loading="lazy"
            className="hs-card-img"
            onError={() => setThumbFailed(true)}
          />
        ) : (
          <div className="hs-card-fallback" aria-hidden="true">
            <span className="hs-fallback-ext">{extractExtension(file.name, file.media_type)}</span>
          </div>
        )}

        <span className={`hs-media-badge hs-badge-${file.media_type}`}>{badgeLabel}</span>
        {isWatched && <span className="hs-watched-pill">WATCHED</span>}
      </button>

      <div className="hs-card-body">
        <button
          type="button"
          className="hs-card-name"
          title={file.name}
          onClick={() => onOpen(file)}
        >
          {file.name}
        </button>

        {folderBadge && (
          <button
            type="button"
            className="hs-folder-badge"
            title={`Open folder ${folderBadge}`}
            onClick={() => onOpenFolder?.()}
          >
            {folderBadge}
          </button>
        )}

        <div className="hs-card-meta">
          <span>{formatBytes(file.size_bytes)}</span>
          <span aria-hidden="true">·</span>
          <span>{formatDateShort(file.modified_at)}</span>
        </div>

        <div className="hs-card-actions">
          <button
            type="button"
            className="eu-btn hs-btn-sm hs-watch-btn"
            data-variant={isWatched ? 'nominal' : undefined}
            aria-pressed={isWatched}
            onClick={() => onToggleWatched(file)}
          >
            {isWatched ? 'Unmark' : 'Watched'}
          </button>
          {(() => {
            if (downloadTask?.status === 'starting') {
              return (
                <button type="button" className="eu-btn hs-btn-sm" disabled>
                  Preparing...
                </button>
              );
            }
            if (downloadTask?.status === 'downloading') {
              return (
                <button type="button" className="eu-btn hs-btn-sm" disabled>
                  Downloading {pct}%
                </button>
              );
            }
            if (
              downloadTask?.status === 'paused_offline' ||
              downloadTask?.status === 'paused_auth' ||
              downloadTask?.status === 'paused_user'
            ) {
              return (
                <button type="button" className="eu-btn hs-btn-sm" disabled>
                  Paused ({pct}%)
                </button>
              );
            }
            if (downloadTask?.status === 'ready_to_save' && onSaveReady) {
              return (
                <button
                  type="button"
                  className="eu-btn hs-btn-sm"
                  data-variant="primary"
                  onClick={() => onSaveReady(downloadTask.id)}
                >
                  Save File
                </button>
              );
            }
            return (
              <button
                type="button"
                className="eu-btn hs-btn-sm"
                data-variant="primary"
                disabled={!hostOnline}
                onClick={() => onDownload(file)}
              >
                Download
              </button>
            );
          })()}
        </div>
      </div>

      {showCardProgress && (
        <div
          className={`hs-card-progress hs-card-progress-${downloadTask.status}`}
          aria-hidden="true"
        >
          <div className="hs-card-progress-fill" style={{ width: `${pct}%` }} />
        </div>
      )}
    </article>
  );
}

function extractExtension(name: string, mediaType: FileItem['media_type']): string {
  const dot = name.lastIndexOf('.');
  if (dot > 0 && dot < name.length - 1) {
    return name.slice(dot + 1, dot + 6).toUpperCase();
  }
  return mediaType === 'video' ? 'VID' : mediaType === 'image' ? 'IMG' : 'FILE';
}
