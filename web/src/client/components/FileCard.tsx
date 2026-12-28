import { useState } from 'react';
import { fileThumbUrl } from '../../shared/api';
import type { FileItem, WatchedRecord } from '../../shared/types';
import { formatBytes, formatDateShort } from '../sorting';

interface FileCardProps {
  file: FileItem;
  watched?: WatchedRecord;
  hostOnline: boolean;
  onOpen: (file: FileItem) => void;
  onDownload: (file: FileItem) => void;
  onToggleWatched: (file: FileItem) => void;
}

export function FileCard({
  file,
  watched,
  hostOnline,
  onOpen,
  onDownload,
  onToggleWatched,
}: FileCardProps) {
  const [thumbFailed, setThumbFailed] = useState(false);
  const showThumb = file.has_thumbnail && !thumbFailed;
  const isWatched = Boolean(watched?.watched);

  const badgeLabel =
    file.media_type === 'video' ? 'VIDEO' : file.media_type === 'image' ? 'IMAGE' : 'FILE';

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
        {isWatched && <span className="hs-watched-pill">Watched</span>}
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

        <div className="hs-card-meta">
          <span>{formatBytes(file.size_bytes)}</span>
          <span aria-hidden="true">·</span>
          <span>{formatDateShort(file.modified_at)}</span>
        </div>

        <div className="hs-card-actions">
          <button
            type="button"
            className="hs-btn hs-btn-ghost hs-btn-sm"
            aria-pressed={isWatched}
            onClick={() => onToggleWatched(file)}
          >
            {isWatched ? 'Unmark' : 'Watched'}
          </button>
          <button
            type="button"
            className="hs-btn hs-btn-secondary hs-btn-sm"
            disabled={!hostOnline}
            onClick={() => onDownload(file)}
          >
            Download
          </button>
        </div>
      </div>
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
