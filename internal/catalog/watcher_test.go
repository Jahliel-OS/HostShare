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
