import type { FolderEntry, FolderLocation } from '../folders';
import { formatBytes } from '../sorting';

interface FolderCardProps {
  folder: FolderEntry;
  onOpen: (location: FolderLocation) => void;
}

export function FolderCard({ folder, onOpen }: FolderCardProps) {
  const itemLabel = `${folder.itemCount} ${folder.itemCount === 1 ? 'item' : 'items'}`;
  const subfolderLabel =
    folder.subfolderCount > 0
      ? `${folder.subfolderCount} ${folder.subfolderCount === 1 ? 'folder' : 'folders'}`
      : null;

  return (
    <article className="hs-card hs-folder-card" data-folder-key={folder.key}>
      <button
        type="button"
        className="hs-folder-btn"
        aria-label={`Open folder ${folder.name}`}
        onClick={() => onOpen({ rootId: folder.rootId, relDir: folder.relDir })}
      >
        <div className="hs-folder-visual" aria-hidden="true">
          <div className="hs-folder-frame">
            <svg
              className="hs-folder-icon"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.6"
              strokeLinecap="square"
              strokeLinejoin="miter"
            >
              <path d="M2.5 5.5h6.5l2 2.25h10.5v11h-19z" />
              <path d="M2.5 9.5h19" />
            </svg>
            <span className="hs-folder-tag">DIR // {folder.itemCount}</span>
          </div>
          <span className="hs-media-badge hs-badge-folder">FOLDER</span>
          {folder.allWatched && <span className="hs-watched-pill">WATCHED</span>}
        </div>

        <div className="hs-card-body">
          <span className="hs-card-name hs-folder-name" title={folder.name}>
            {folder.name}
          </span>
          <div className="hs-card-meta hs-folder-meta">
            <span>{itemLabel}</span>
            {subfolderLabel && (
              <>
                <span aria-hidden="true">·</span>
                <span>{subfolderLabel}</span>
              </>
            )}
            <span aria-hidden="true">·</span>
            <span>{formatBytes(folder.totalBytes)}</span>
          </div>
        </div>
      </button>
    </article>
  );
}
