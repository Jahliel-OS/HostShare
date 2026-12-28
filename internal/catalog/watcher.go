package catalog

import (
	"context"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"hostshare/internal/store"
)

// CatalogChangeEvent describes a debounced filesystem delta discovered by Watcher.
type CatalogChangeEvent struct {
	RootIDs []int64
	Stats   IndexStats
}

// Watcher monitors configured shared folders via fsnotify, updates SQLite, and notifies listeners.
type Watcher struct {
	store     *store.Store
	indexer   *Indexer
	fsw       *fsnotify.Watcher
	debounce  time.Duration
	onChanged func(CatalogChangeEvent)

	mu        sync.Mutex
	roots     map[int64]store.SharedRoot
	watched   map[string]int64 // canonical dir path -> rootID
	snapshots map[int64]map[string]string
	closed    bool

	stopCh chan struct{}
	doneCh chan struct{}
}

// NewWatcher creates a filesystem watcher synchronized with store.SharedRoots.
func NewWatcher(
	st *store.Store,
	indexer *Indexer,
	debounce time.Duration,
	onChanged func(CatalogChangeEvent),
) (*Watcher, error) {
	if debounce <= 0 {
		debounce = 250 * time.Millisecond
	}
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("catalog: create fsnotify watcher: %w", err)
	}
	return &Watcher{
		store:     st,
		indexer:   indexer,
		fsw:       fsw,
		debounce:  debounce,
		onChanged: onChanged,
		roots:     make(map[int64]store.SharedRoot),
		watched:   make(map[string]int64),
		snapshots: make(map[int64]map[string]string),
		stopCh:    make(chan struct{}),
		doneCh:    make(chan struct{}),
	}, nil
}

// Start syncs existing shared roots and launches the background event loop.
func (w *Watcher) Start(ctx context.Context) error {
	if err := w.SyncRoots(ctx); err != nil {
		return err
	}
	go w.loop()
	return nil
}

// SyncRoots reconciles fsnotify watch paths against the current shared_roots in SQLite.
func (w *Watcher) SyncRoots(ctx context.Context) error {
	roots, err := w.store.ListSharedRoots(ctx)
	if err != nil {
		return fmt.Errorf("catalog: watcher list roots: %w", err)
	}
	files, err := w.store.ListFiles(ctx)
	if err != nil {
		return fmt.Errorf("catalog: watcher snapshot files: %w", err)
	}

	desiredDirs := make(map[string]int64)
	rootMap := make(map[int64]store.SharedRoot, len(roots))
	for _, root := range roots {
		canonical, err := CanonicalRoot(root.Path)
		if err != nil {
			log.Printf("catalog: watcher skipping unavailable root %q: %v", root.Path, err)
			continue
		}
		root.Path = canonical
		rootMap[root.ID] = root
		collectWatchDirs(canonical, root.ID, desiredDirs)
	}

	nextSnaps := make(map[int64]map[string]string, len(rootMap))
	for id := range rootMap {
		nextSnaps[id] = make(map[string]string)
	}
	for _, f := range files {
		if m, ok := nextSnaps[f.RootID]; ok {
			m[f.RelPath] = f.ETag
		}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}

	for dir := range w.watched {
		if _, keep := desiredDirs[dir]; !keep {
			_ = w.fsw.Remove(dir)
			delete(w.watched, dir)
		}
	}
	for dir, rootID := range desiredDirs {
		if _, exists := w.watched[dir]; !exists {
			if err := w.fsw.Add(dir); err != nil {
				log.Printf("catalog: watcher add dir %q: %v", dir, err)
				continue
			}
			w.watched[dir] = rootID
		}
	}

	w.roots = rootMap
	w.snapshots = nextSnaps
	return nil
}

// Close stops the watcher loop and releases OS directory handles.
func (w *Watcher) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	w.mu.Unlock()

	close(w.stopCh)
	err := w.fsw.Close()
	<-w.doneCh
	return err
}

func (w *Watcher) loop() {
	defer close(w.doneCh)

	var timer *time.Timer
	var timerCh <-chan time.Time
	dirtyRoots := make(map[int64]struct{})

	schedule := func(rootID int64) {
		dirtyRoots[rootID] = struct{}{}
		if timer == nil {
			timer = time.NewTimer(w.debounce)
			timerCh = timer.C
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(w.debounce)
		}
	}

	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for {
		select {
		case <-w.stopCh:
			return
		case ev, ok := <-w.fsw.Events:
			if !ok {
				return
			}
			if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) == 0 {
				continue
			}
			base := filepath.Base(ev.Name)
			if strings.HasPrefix(base, ".") {
				continue
			}
			rootID, matched := w.matchEventRoot(ev.Name)
			if !matched {
				continue
			}
			if ev.Has(fsnotify.Create) {
				w.maybeWatchNewDir(ev.Name, rootID)
			}
			schedule(rootID)

		case err, ok := <-w.fsw.Errors:
			if !ok {
				return
			}
			log.Printf("catalog: fsnotify error: %v", err)

		case <-timerCh:
			timerCh = nil
			timer = nil
			if len(dirtyRoots) == 0 {
				continue
			}
			ids := make([]int64, 0, len(dirtyRoots))
			for id := range dirtyRoots {
				ids = append(ids, id)
			}
			dirtyRoots = make(map[int64]struct{})
			w.processDirtyRoots(ids)
		}
	}
}

func (w *Watcher) matchEventRoot(eventPath string) (int64, bool) {
	cleaned := filepath.Clean(eventPath)
	parent := filepath.Dir(cleaned)

	w.mu.Lock()
	defer w.mu.Unlock()
	if id, ok := w.watched[cleaned]; ok {
		return id, true
	}
	if id, ok := w.watched[parent]; ok {
		return id, true
	}
	for id, root := range w.roots {
		if isWithinRoot(root.Path, cleaned) {
			return id, true
		}
	}
	return 0, false
}

func (w *Watcher) maybeWatchNewDir(path string, rootID int64) {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return
	}
	newDirs := make(map[string]int64)
	collectWatchDirs(filepath.Clean(path), rootID, newDirs)

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	for dir, rid := range newDirs {
		if _, exists := w.watched[dir]; exists {
			continue
		}
		if err := w.fsw.Add(dir); err == nil {
			w.watched[dir] = rid
		}
	}
}

func (w *Watcher) processDirtyRoots(rootIDs []int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var totalStats IndexStats
	changedRoots := make([]int64, 0, len(rootIDs))

	for _, rootID := range rootIDs {
		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			return
		}
		root, ok := w.roots[rootID]
		prevSnap := w.snapshots[rootID]
		w.mu.Unlock()
		if !ok {
			continue
		}

		stats, err := w.indexer.ScanRoot(ctx, root)
		if err != nil {
			log.Printf("catalog: watcher scan root %q failed: %v", root.Path, err)
			continue
		}

		files, err := w.store.ListFiles(ctx)
		if err != nil {
			log.Printf("catalog: watcher reload files failed: %v", err)
			continue
		}
		currSnap := make(map[string]string)
		for _, f := range files {
			if f.RootID == rootID {
				currSnap[f.RelPath] = f.ETag
			}
		}

		changed := !snapshotsEqual(prevSnap, currSnap)
		w.mu.Lock()
		if _, stillExists := w.roots[rootID]; stillExists {
			w.snapshots[rootID] = currSnap
		}
		w.mu.Unlock()

		if changed {
			changedRoots = append(changedRoots, rootID)
			totalStats.Indexed += stats.Indexed
			totalStats.Pruned += stats.Pruned
			totalStats.Skipped += stats.Skipped
		}
	}

	if len(changedRoots) > 0 && w.onChanged != nil {
		w.onChanged(CatalogChangeEvent{
			RootIDs: changedRoots,
			Stats:   totalStats,
		})
	}
}

func collectWatchDirs(rootDir string, rootID int64, out map[string]int64) {
	_ = filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if path != rootDir && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		out[filepath.Clean(path)] = rootID
		return nil
	})
}

func snapshotsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func isWithinRoot(rootPath, candidate string) bool {
	if strings.EqualFold(filepath.Clean(rootPath), filepath.Clean(candidate)) {
		return true
	}
	return ensureContained(rootPath, candidate) == nil
}
