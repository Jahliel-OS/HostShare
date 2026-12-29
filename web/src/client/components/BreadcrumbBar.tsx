import type { BreadcrumbItem, FolderLocation } from '../folders';

interface BreadcrumbBarProps {
  breadcrumbs: readonly BreadcrumbItem[];
  parentLocation: FolderLocation | null;
  onNavigate: (location: FolderLocation) => void;
}

export function BreadcrumbBar({
  breadcrumbs,
  parentLocation,
  onNavigate,
}: BreadcrumbBarProps) {
  return (
    <div className="hs-breadcrumbs-bar">
      <button
        type="button"
        className="eu-btn hs-btn-sm hs-up-btn"
        disabled={parentLocation === null}
        onClick={() => {
          if (parentLocation !== null) {
            onNavigate(parentLocation);
          }
        }}
        aria-label="Go up one folder"
      >
        ← Up
      </button>

      <nav className="hs-breadcrumbs" aria-label="Folder breadcrumbs">
        <ol className="hs-breadcrumb-list">
          {breadcrumbs.map((crumb, idx) => {
            const isCurrent = idx === breadcrumbs.length - 1;
            return (
              <li
                key={`${crumb.location.rootId ?? 'all'}:${crumb.location.relDir}`}
                className="hs-breadcrumb-item"
              >
                {idx > 0 && (
                  <span className="hs-breadcrumb-sep" aria-hidden="true">
                    /
                  </span>
                )}
                {isCurrent ? (
                  <span className="hs-breadcrumb-current" aria-current="page" title={crumb.label}>
                    {crumb.label}
                  </span>
                ) : (
                  <button
                    type="button"
                    className="hs-breadcrumb-link"
                    title={crumb.label}
                    onClick={() => onNavigate(crumb.location)}
                  >
                    {crumb.label}
                  </button>
                )}
              </li>
            );
          })}
        </ol>
      </nav>
    </div>
  );
}
