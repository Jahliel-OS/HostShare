import type { SortDirection, SortMode } from '../sorting';

interface ToolbarProps {
  query: string;
  onQueryChange: (q: string) => void;
  sortMode: SortMode;
  sortDirection: SortDirection;
  onSelectSort: (mode: SortMode) => void;
  onShuffle: () => void;
  countLabel: string;
}

const SORT_OPTIONS: ReadonlyArray<{ mode: SortMode; label: string }> = [
  { mode: 'name', label: 'A–Z' },
  { mode: 'date', label: 'Date' },
  { mode: 'size', label: 'Size' },
  { mode: 'watched', label: 'Watched' },
  { mode: 'random', label: 'Random' },
];

export function Toolbar({
  query,
  onQueryChange,
  sortMode,
  sortDirection,
  onSelectSort,
  onShuffle,
  countLabel,
}: ToolbarProps) {
  return (
    <section className="hs-toolbar" aria-label="Gallery controls">
      <div className="hs-search-wrap">
        <div className="eu-input-group hs-search-group">
          <input
            type="search"
            className="eu-input hs-search-input"
            value={query}
            placeholder="Search all files and folders..."
            aria-label="Filter files by name"
            onChange={(e) => onQueryChange(e.target.value)}
          />
          {query.length > 0 && (
            <button
              type="button"
              className="eu-input-clear"
              aria-label="Clear search query"
              onClick={() => onQueryChange('')}
            >
              CLR
            </button>
          )}
        </div>
        <span className="hs-count-label">{countLabel}</span>
      </div>

      <div className="hs-sort-group" role="group" aria-label="Sort files">
        {SORT_OPTIONS.map((opt) => {
          const active = sortMode === opt.mode;
          const displayLabel =
            opt.mode === 'name' && active
              ? sortDirection === 'asc'
                ? 'A–Z ↑'
                : 'Z–A ↓'
              : opt.label +
                (active && opt.mode !== 'random'
                  ? sortDirection === 'asc'
                    ? ' ↑'
                    : ' ↓'
                  : '');
          const ariaLabel =
            opt.mode === 'name'
              ? active && sortDirection === 'asc'
                ? 'Sorted alphabetically A to Z, click for Z to A'
                : active && sortDirection === 'desc'
                  ? 'Sorted alphabetically Z to A, click for A to Z'
                  : 'Sort alphabetically A to Z'
              : undefined;

          return (
            <button
              key={opt.mode}
              type="button"
              className={`eu-btn hs-btn-sm hs-sort-btn ${active ? 'hs-sort-active' : ''}`}
              data-variant={active ? 'primary' : undefined}
              aria-pressed={active}
              aria-label={ariaLabel}
              data-sort-mode={opt.mode}
              onClick={() => onSelectSort(opt.mode)}
            >
              {displayLabel}
            </button>
          );
        })}

        <button
          type="button"
          className="eu-btn hs-btn-sm hs-shuffle-btn"
          data-variant="nominal"
          title="Deterministic shuffle"
          onClick={onShuffle}
        >
          Shuffle
        </button>
      </div>
    </section>
  );
}
