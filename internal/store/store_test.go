package store_test

import (
	"context"
	"path/filepath"
	"testing"

	"hostshare/internal/store"
)

func TestOpenHandlesSpacesAndReopenIdempotently(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "folder with spaces", "host.db")

	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	if _, err := st.EnsureSharedRoot(ctx, filepath.Clean(t.TempDir()), "media"); err != nil {
		_ = st.Close()
		t.Fatalf("EnsureSharedRoot: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}

	// Reopening runs migration check cleanly and preserves rows.
	st2, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer st2.Close()

	roots, err := st2.ListSharedRoots(ctx)
	if err != nil {
		t.Fatalf("ListSharedRoots: %v", err)
	}
	if len(roots) != 1 || roots[0].Label != "media" {
		t.Fatalf("unexpected persisted roots: %+v", roots)
	}
}
