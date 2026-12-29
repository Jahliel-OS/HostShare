package catalog

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"hostshare/internal/store"
)

// IndexStats summarizes the outcome of a folder scan.
type IndexStats struct {
	Indexed int
	Pruned  int
	Skipped int
}

// Indexer scans approved shared folders and syncs opaque-UUID metadata into SQLite.
type Indexer struct {
	store           *store.Store
	ffmpegAvailable bool
}

// NewIndexer creates a catalog indexer backed by store.
func NewIndexer(st *store.Store, ffmpegAvailable bool) *Indexer {
	return &Indexer{
		store:           st,
		ffmpegAvailable: ffmpegAvailable,
	}
}

// RegisterAndScan registers shareDirs as approved shared roots and scans all roots.
func (idx *Indexer) RegisterAndScan(ctx context.Context, shareDirs []string) (IndexStats, error) {
	for _, dir := range shareDirs {
		canonical, err := CanonicalRoot(dir)
		if err != nil {
			return IndexStats{}, fmt.Errorf("catalog: register share dir %q: %w", dir, err)
		}
		label := filepath.Base(canonical)
		if _, err := idx.store.EnsureSharedRoot(ctx, canonical, label); err != nil {
			return IndexStats{}, fmt.Errorf("catalog: store shared root %q: %w", canonical, err)
		}
	}
	return idx.ScanAll(ctx)
}

// ScanAll scans every configured shared root and prunes removed files.
func (idx *Indexer) ScanAll(ctx context.Context) (IndexStats, error) {
	roots, err := idx.store.ListSharedRoots(ctx)
	if err != nil {
		return IndexStats{}, fmt.Errorf("catalog: list roots: %w", err)
	}
	var total IndexStats
	for _, root := range roots {
		stats, err := idx.ScanRoot(ctx, root)
		if err != nil {
			return total, err
		}
		total.Indexed += stats.Indexed
		total.Pruned += stats.Pruned
		total.Skipped += stats.Skipped
	}
	return total, nil
}

// ScanRoot recursively scans one shared root while enforcing symlink containment.
func (idx *Indexer) ScanRoot(ctx context.Context, root store.SharedRoot) (IndexStats, error) {
	realRoot, err := CanonicalRoot(root.Path)
	if err != nil {
		return IndexStats{}, fmt.Errorf("catalog: canonicalize root %q: %w", root.Path, err)
	}

	keep := make(map[string]struct{})
	var stats IndexStats

	walkErr := filepath.WalkDir(realRoot, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			stats.Skipped++
			return nil
		}
		if path == realRoot {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			stats.Skipped++
			return nil
		}
		if d.IsDir() {
			return nil
		}

		relOS, err := filepath.Rel(realRoot, path)
		if err != nil {
			stats.Skipped++
			return nil
		}
		relSlash := filepath.ToSlash(relOS)

		safePath, info, err := ResolveSafePath(realRoot, relSlash)
		if err != nil {
			stats.Skipped++
			return nil
		}

		if err := idx.indexFile(ctx, root.ID, realRoot, relSlash, safePath, info); err != nil {
			return err
		}
		keep[relSlash] = struct{}{}
		stats.Indexed++
		return nil
	})
	if walkErr != nil {
		return stats, fmt.Errorf("catalog: walk root %q: %w", realRoot, walkErr)
	}

	pruned, err := idx.store.PruneRootFiles(ctx, root.ID, keep)
	if err != nil {
		return stats, fmt.Errorf("catalog: prune root %q: %w", realRoot, err)
	}
	stats.Pruned = pruned
	return stats, nil
}

func (idx *Indexer) indexFile(
	ctx context.Context,
	rootID int64,
	realRoot string,
	relSlash string,
	safePath string,
	info os.FileInfo,
) error {
	id, err := idx.store.LookupFileIDByPath(ctx, rootID, relSlash)
	if errors.Is(err, store.ErrNotFound) {
		id, err = NewUUID()
		if err != nil {
			return err
		}
	} else if err != nil {
		return fmt.Errorf("catalog: lookup uuid for %q: %w", relSlash, err)
	}

	f, err := os.Open(safePath)
	if err != nil {
		return fmt.Errorf("catalog: open %q: %w", relSlash, err)
	}
	defer f.Close()

	mimeType, mediaType := ClassifyFile(info.Name(), f)
	etag, err := ComputeETag(id, f, info)
	if err != nil {
		return fmt.Errorf("catalog: compute etag for %q: %w", relSlash, err)
	}

	posterRel := ""
	hasThumb := false
	if mediaType == "image" && IsPureGoThumbImage(mimeType) {
		hasThumb = true
	} else if mediaType == "video" {
		posterRel = findSidecarPoster(realRoot, relSlash)
		hasThumb = posterRel != "" || idx.ffmpegAvailable
	}

	rec := store.FileRecord{
		ID:            id,
		RootID:        rootID,
		RootPath:      realRoot,
		RelPath:       relSlash,
		RelDir:        NormalizeRelDir(relSlash),
		Name:          filepath.Base(safePath),
		SizeBytes:     info.Size(),
		MimeType:      mimeType,
		MediaType:     mediaType,
		ModifiedAt:    info.ModTime().UTC(),
		MtimeUnixNano: info.ModTime().UTC().UnixNano(),
		ETag:          etag,
		HasThumbnail:  hasThumb,
		PosterRelPath: posterRel,
	}
	if err := idx.store.UpsertFile(ctx, rec); err != nil {
		return fmt.Errorf("catalog: upsert %q: %w", relSlash, err)
	}
	return nil
}

func findSidecarPoster(realRoot, videoRelSlash string) string {
	dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(videoRelSlash)))
	base := filepath.Base(videoRelSlash)
	stem := strings.TrimSuffix(base, filepath.Ext(base))

	candidates := []string{
		stem + ".jpg",
		stem + ".jpeg",
		stem + ".png",
		stem + ".webp",
		"poster.jpg",
		"poster.png",
		"poster.webp",
	}
	for _, cand := range candidates {
		rel := cand
		if dir != "." && dir != "" {
			rel = dir + "/" + cand
		}
		if _, _, err := ResolveSafePath(realRoot, rel); err == nil {
			return rel
		}
	}
	return ""
}
