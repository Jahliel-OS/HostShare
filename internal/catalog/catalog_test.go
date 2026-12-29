package catalog_test

import (
	"context"
	"errors"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hostshare/internal/catalog"
	"hostshare/internal/store"
)

func TestUUIDGenerationAndValidation(t *testing.T) {
	id, err := catalog.NewUUID()
	if err != nil {
		t.Fatalf("NewUUID failed: %v", err)
	}
	if !catalog.IsValidUUID(id) {
		t.Fatalf("expected generated UUID %q to be valid", id)
	}

	invalidCases := []string{
		"",
		"not-a-uuid",
		"../../etc/passwd",
		"550e8400-e29b-41d4-a716-44665544000",   // too short
		"550e8400-e29b-41d4-a716-4466554400000", // too long
		"550e8400-e29b-41d4-a716-44665544000g",  // non-hex
		"550e8400e29b-41d4-a716-4466554400000",  // bad hyphen
	}
	for _, tc := range invalidCases {
		if catalog.IsValidUUID(tc) {
			t.Errorf("expected %q to be rejected as invalid UUID", tc)
		}
	}
}

func TestResolveSafePathBlocksEscapes(t *testing.T) {
	root := t.TempDir()
	outsideDir := t.TempDir()

	insideFile := filepath.Join(root, "sub", "clip.mp4")
	if err := os.MkdirAll(filepath.Dir(insideFile), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(insideFile, []byte("hello"), 0o644); err != nil {
		t.Fatalf("write inside file: %v", err)
	}
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("top-secret"), 0o644); err != nil {
		t.Fatalf("write outside file: %v", err)
	}

	resolved, info, err := catalog.ResolveSafePath(root, "sub/clip.mp4")
	if err != nil {
		t.Fatalf("expected valid path inside root, got: %v", err)
	}
	if info.Size() != 5 || filepath.Base(resolved) != "clip.mp4" {
		t.Fatalf("unexpected resolved file %q (size=%d)", resolved, info.Size())
	}

	escapeCases := []string{
		"",
		"../secret.txt",
		"sub/../../secret.txt",
		"/etc/passwd",
		outsideFile,
		"sub\x00clip.mp4",
	}
	for _, tc := range escapeCases {
		if _, _, err := catalog.ResolveSafePath(root, tc); !errors.Is(err, catalog.ErrPathEscape) {
			t.Errorf("ResolveSafePath(%q): expected ErrPathEscape, got %v", tc, err)
		}
	}

	// Verify directory itself is rejected as non-regular file.
	if _, _, err := catalog.ResolveSafePath(root, "sub"); !errors.Is(err, catalog.ErrNotRegularFile) {
		t.Errorf("ResolveSafePath(dir): expected ErrNotRegularFile, got %v", err)
	}

	// Best-effort symlink escape check (Windows without developer mode may forbid symlink creation).
	linkPath := filepath.Join(root, "escape_link.txt")
	if err := os.Symlink(outsideFile, linkPath); err == nil {
		if _, _, resolveErr := catalog.ResolveSafePath(root, "escape_link.txt"); !errors.Is(resolveErr, catalog.ErrPathEscape) {
			t.Errorf("escaping symlink should return ErrPathEscape, got %v", resolveErr)
		}
	}
}

func TestSafeContentDispositionPolicy(t *testing.T) {
	tests := []struct {
		name           string
		mimeType       string
		forceDownload  bool
		wantPrefix     string
		wantRFC5987Sub string
	}{
		{"movie.mp4", "video/mp4", false, "inline", "filename*=UTF-8''movie.mp4"},
		{"photo.webp", "image/webp", false, "inline", "filename*=UTF-8''photo.webp"},
		{"movie.mp4", "video/mp4", true, "attachment", "filename*=UTF-8''movie.mp4"},
		{"Urusei Yatsura Ova 06.mkv", "video/x-matroska", false, "attachment", "filename*=UTF-8''Urusei%20Yatsura%20Ova%2006.mkv"},
		{"Urusei Yatsura Ova 06.mkv", "video/x-matroska", true, "attachment", "filename*=UTF-8''Urusei%20Yatsura%20Ova%2006.mkv"},
		{"Dragon Ball 346.pdf", "application/pdf", true, "attachment", "filename*=UTF-8''Dragon%20Ball%20346.pdf"},
		{
			"Avengers.Endgame.2019.1080p.BluRay.x264-[YTS.LT].mp4",
			"video/mp4",
			true,
			"attachment",
			"filename*=UTF-8''Avengers.Endgame.2019.1080p.BluRay.x264-%5BYTS.LT%5D.mp4",
		},
		{"café [1].pdf", "application/pdf", true, "attachment", "filename*=UTF-8''caf%C3%A9%20%5B1%5D.pdf"},
		{"vector.svg", "image/svg+xml", false, "attachment", "filename*=UTF-8''vector.svg"},
		{"evil.html", "text/html", false, "attachment", "filename*=UTF-8''evil.html"},
		{"notes.txt", "text/plain", false, "attachment", "filename*=UTF-8''notes.txt"},
		{"archive.zip", "application/zip", false, "attachment", "filename*=UTF-8''archive.zip"},
	}
	for _, tc := range tests {
		got := catalog.SafeContentDisposition(tc.name, tc.mimeType, tc.forceDownload)
		if !strings.HasPrefix(got, tc.wantPrefix+";") {
			t.Errorf("SafeContentDisposition(%q, %q, %v) = %q, want prefix %q",
				tc.name, tc.mimeType, tc.forceDownload, got, tc.wantPrefix)
		}
		if !strings.Contains(got, `filename="`) {
			t.Errorf("SafeContentDisposition(%q) missing ASCII fallback filename parameter: %q", tc.name, got)
		}
		if !strings.Contains(got, tc.wantRFC5987Sub) {
			t.Errorf("SafeContentDisposition(%q) = %q, want substring %q", tc.name, got, tc.wantRFC5987Sub)
		}
		mediaType, params, err := mime.ParseMediaType(got)
		if err != nil {
			t.Errorf("mime.ParseMediaType(%q) failed: %v", got, err)
			continue
		}
		if mediaType != tc.wantPrefix || params["filename"] != tc.name {
			t.Errorf("parsed Content-Disposition = (%q, %q), want (%q, %q)", mediaType, params["filename"], tc.wantPrefix, tc.name)
		}
	}
}

func TestIndexerPreservesUUIDAndPrunesDeleted(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "host.db")
	shareDir := t.TempDir()

	fileA := filepath.Join(shareDir, "movie_night.mp4")
	fileB := filepath.Join(shareDir, "temp.txt")
	if err := os.WriteFile(fileA, []byte("fake-mp4-data"), 0o644); err != nil {
		t.Fatalf("write fileA: %v", err)
	}
	if err := os.WriteFile(fileB, []byte("temporary"), 0o644); err != nil {
		t.Fatalf("write fileB: %v", err)
	}

	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	idx := catalog.NewIndexer(st, false)
	stats, err := idx.RegisterAndScan(ctx, []string{shareDir})
	if err != nil {
		t.Fatalf("RegisterAndScan: %v", err)
	}
	if stats.Indexed != 2 {
		t.Fatalf("expected 2 indexed files, got %d", stats.Indexed)
	}

	files, err := st.ListFiles(ctx)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	var movieID, movieETag string
	for _, f := range files {
		if f.Name == "movie_night.mp4" {
			movieID = f.ID
			movieETag = f.ETag
		}
	}
	if !catalog.IsValidUUID(movieID) {
		t.Fatalf("expected valid UUID for movie_night.mp4, got %q", movieID)
	}

	// Remove temp.txt and rescan: movie_night.mp4 must keep identical UUID & ETag.
	if err := os.Remove(fileB); err != nil {
		t.Fatalf("remove fileB: %v", err)
	}
	stats2, err := idx.ScanAll(ctx)
	if err != nil {
		t.Fatalf("ScanAll: %v", err)
	}
	if stats2.Indexed != 1 || stats2.Pruned != 1 {
		t.Fatalf("expected indexed=1 pruned=1, got %+v", stats2)
	}

	filesAfter, err := st.ListFiles(ctx)
	if err != nil {
		t.Fatalf("ListFiles after prune: %v", err)
	}
	if len(filesAfter) != 1 {
		t.Fatalf("expected 1 file after prune, got %d", len(filesAfter))
	}
	if filesAfter[0].ID != movieID || filesAfter[0].ETag != movieETag {
		t.Fatalf("UUID/ETag drifted on rescan: got (%s, %s), want (%s, %s)",
			filesAfter[0].ID, filesAfter[0].ETag, movieID, movieETag)
	}
}
