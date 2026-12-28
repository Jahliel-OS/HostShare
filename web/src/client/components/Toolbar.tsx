import type { SortDirection, SortMode } from '../sorting';

interface ToolbarProps {
  query: string;
  onQueryChange: (q: string) => void;
  sortMode: SortMode;
  sortDirection: SortDirection;
  onSelectSort: (mode: SortMode) => void;
  onShuffle: () => void;
  visibleCount: number;
  totalCount: number;
}

const SORT_OPTIONS: ReadonlyArray<{ mode: SortMode; label: string }> = [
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
  visibleCount,
  totalCount,
}: ToolbarProps) {
  return (
    <section className="hs-toolbar" aria-label="Gallery controls">
      <div className="hs-search-wrap">
        <input
          type="search"
          className="hs-input hs-search-input"
          value={query}
          placeholder="Filter files by name..."
          aria-label="Filter files by name"
          onChange={(e) => onQueryChange(e.target.value)}
        />
        <span className="hs-count-label">
          {visibleCount === totalCount
            ? `${totalCount} ${totalCount === 1 ? 'file' : 'files'}`
            : `${visibleCount} of ${totalCount} files`}
        </span>
      </div>

      <div className="hs-sort-group" role="group" aria-label="Sort files">
        {SORT_OPTIONS.map((opt) => {
          const active = sortMode === opt.mode;
          const arrow =
            active && opt.mode !== 'random' ? (sortDirection === 'asc' ? ' ↑' : ' ↓') : '';
          return (
            <button
              key={opt.mode}
              type="button"
              className={`hs-btn hs-sort-btn ${active ? 'hs-sort-active' : 'hs-btn-ghost'}`}
              aria-pressed={active}
              onClick={() => onSelectSort(opt.mode)}
            >
              {opt.label}
              {arrow}
            </button>
          );
        })}

        <button
          type="button"
          className="hs-btn hs-btn-secondary hs-shuffle-btn"
          title="Deterministic shuffle"
          onClick={onShuffle}
        >
          Shuffle
        </button>
      </div>
    </section>
  );
}
