package catalog

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"hostshare/internal/store"
)

func TestWatcherDetectsCreateModifyAndRemove(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	shareDir := filepath.Join(tmp, "shared")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("mkdir share: %v", err)
	}

	st, err := store.Open(ctx, filepath.Join(tmp, "catalog.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	indexer := NewIndexer(st, false)
	if _, err := indexer.RegisterAndScan(ctx, []string{shareDir}); err != nil {
		t.Fatalf("initial scan: %v", err)
	}

	changes := make(chan CatalogChangeEvent, 16)
	watcher, err := NewWatcher(st, indexer, 60*time.Millisecond, func(ev CatalogChangeEvent) {
		changes <- ev
	})
	if err != nil {
		t.Fatalf("new watcher: %v", err)
	}
	if err := watcher.Start(ctx); err != nil {
		t.Fatalf("start watcher: %v", err)
	}
	defer watcher.Close()

	waitForChange := func(label string) CatalogChangeEvent {
		t.Helper()
		select {
		case ev := <-changes:
			return ev
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for catalog change (%s)", label)
			return CatalogChangeEvent{}
		}
	}

	// 1. Create a new file inside the watched shared directory.
	filePath := filepath.Join(shareDir, "clip_01.txt")
	if err := os.WriteFile(filePath, []byte("initial-payload-v1"), 0o644); err != nil {
		t.Fatalf("write new file: %v", err)
	}
	waitForChange("create")

	files, err := st.ListFiles(ctx)
	if err != nil {
		t.Fatalf("list files after create: %v", err)
	}
	if len(files) != 1 || files[0].Name != "clip_01.txt" {
		t.Fatalf("expected 1 indexed file clip_01.txt, got %+v", files)
	}
	initialETag := files[0].ETag

	// 2. Modify the file and confirm ETag updates via fsnotify delta.
	time.Sleep(25 * time.Millisecond)
	if err := os.WriteFile(filePath, []byte("updated-payload-v2-longer"), 0o644); err != nil {
		t.Fatalf("modify file: %v", err)
	}
	waitForChange("modify")

	files, err = st.ListFiles(ctx)
	if err != nil {
		t.Fatalf("list files after modify: %v", err)
	}
	if len(files) != 1 || files[0].ETag == initialETag {
		t.Fatalf("expected updated ETag after modify, initial=%s current=%+v", initialETag, files)
	}

	// 3. Remove the file and confirm SQLite prunes it.
	if err := os.Remove(filePath); err != nil {
		t.Fatalf("remove file: %v", err)
	}
	waitForChange("remove")

	files, err = st.ListFiles(ctx)
	if err != nil {
		t.Fatalf("list files after remove: %v", err)
	}
	if len(files) != 0 {
		t.Fatalf("expected 0 files after remove, got %+v", files)
	}
}

func TestWatcherRecursivelyTracksNewAndDeletedSubdirectories(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	shareDir := filepath.Join(tmp, "Anime")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("mkdir share: %v", err)
	}

	st, err := store.Open(ctx, filepath.Join(tmp, "catalog.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	indexer := NewIndexer(st, false)
	if _, err := indexer.RegisterAndScan(ctx, []string{shareDir}); err != nil {
		t.Fatalf("initial scan: %v", err)
	}

	changes := make(chan CatalogChangeEvent, 16)
	watcher, err := NewWatcher(st, indexer, 60*time.Millisecond, func(ev CatalogChangeEvent) {
		changes <- ev
	})
	if err != nil {
		t.Fatalf("new watcher: %v", err)
	}
	if err := watcher.Start(ctx); err != nil {
		t.Fatalf("start watcher: %v", err)
	}
	defer watcher.Close()

	waitUntil := func(label string, cond func([]store.FileRecord) bool) []store.FileRecord {
		t.Helper()
		deadline := time.After(6 * time.Second)
		for {
			files, err := st.ListFiles(ctx)
			if err == nil && cond(files) {
				return files
			}
			select {
			case <-changes:
				// Re-check condition after catalog change event.
			case <-time.After(100 * time.Millisecond):
				// Poll fallback in case multiple fsnotify events coalesced.
			case <-deadline:
				files, _ := st.ListFiles(ctx)
				t.Fatalf("timed out waiting for %s; current files: %+v", label, files)
				return nil
			}
		}
	}

	// 1. Dynamically create a new empty nested subdirectory tree after watcher start.
	ovaDir := filepath.Join(shareDir, "Urusei Yatsura", "OVAs")
	if err := os.MkdirAll(ovaDir, 0o755); err != nil {
		t.Fatalf("mkdir nested dir: %v", err)
	}
	// Give the watcher a brief moment to register recursive watches on the new empty dirs.
	time.Sleep(180 * time.Millisecond)

	// 2. Drop a file inside the brand-new nested directory and verify it is discovered with normalized rel_dir.
	ep2Path := filepath.Join(ovaDir, "Episode 2.mkv")
	if err := os.WriteFile(ep2Path, []byte("episode-2-data"), 0o644); err != nil {
		t.Fatalf("write nested ep2: %v", err)
	}
	files := waitUntil("nested ep2 create", func(recs []store.FileRecord) bool {
		return len(recs) == 1 && recs[0].Name == "Episode 2.mkv"
	})
	if files[0].RelDir != "Urusei Yatsura/OVAs" || files[0].RootName != "Anime" {
		t.Fatalf("unexpected nested metadata: root=%q rel_dir=%q", files[0].RootName, files[0].RelDir)
	}

	// 3. Create an even deeper child folder and file inside the watched nested folder.
	specialsDir := filepath.Join(ovaDir, "Specials")
	if err := os.MkdirAll(specialsDir, 0o755); err != nil {
		t.Fatalf("mkdir specials: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(specialsDir, "Bonus 1.mp4"), []byte("bonus-data"), 0o644); err != nil {
		t.Fatalf("write bonus: %v", err)
	}
	files = waitUntil("deeper nested bonus create", func(recs []store.FileRecord) bool {
		return len(recs) == 2
	})
	foundBonus := false
	for _, f := range files {
		if f.Name == "Bonus 1.mp4" {
			foundBonus = true
			if f.RelDir != "Urusei Yatsura/OVAs/Specials" {
				t.Fatalf("unexpected deep rel_dir %q", f.RelDir)
			}
		}
	}
	if !foundBonus {
		t.Fatalf("Bonus 1.mp4 not found in %+v", files)
	}

	// 4. Delete the entire nested subtree and verify SQLite prunes all nested files cleanly.
	if err := os.RemoveAll(filepath.Join(shareDir, "Urusei Yatsura")); err != nil {
		t.Fatalf("remove nested tree: %v", err)
	}
	waitUntil("nested subtree delete", func(recs []store.FileRecord) bool {
		return len(recs) == 0
	})
}
