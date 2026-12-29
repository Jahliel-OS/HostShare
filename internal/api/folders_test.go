package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hostshare/internal/api"
)

func TestFilesAndFoldersAPINestedMetadataAndPathIsolation(t *testing.T) {
	dir := t.TempDir()
	animeDir := filepath.Join(dir, "Anime")
	mangaDir := filepath.Join(dir, "Manga")

	mustWrite := func(p string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	mustWrite(filepath.Join(animeDir, "Urusei Yatsura", "OVAs", "Episode 2.mkv"), []byte("ep2-bytes"))
	mustWrite(filepath.Join(animeDir, "Urusei Yatsura", "OVAs", "Episode 10.mkv"), []byte("ep10-bytes-longer"))
	mustWrite(filepath.Join(mangaDir, "README.txt"), []byte("welcome"))
	mustWrite(filepath.Join(mangaDir, "Dragon Ball", "Chapter 2.pdf"), []byte("%PDF-1.4 ch2"))
	mustWrite(filepath.Join(mangaDir, "Dragon Ball", "Chapter 10.pdf"), []byte("%PDF-1.4 ch10"))

	h := startTestHost(t, filepath.Join(dir, "host.db"), animeDir, filepath.Join(dir, "thumbs"), "my-host", time.Second)
	defer h.shutdown(t)

	// Register a second shared root so multi-root hierarchy is tested end-to-end.
	if _, err := h.indexer.RegisterAndScan(context.Background(), []string{mangaDir}); err != nil {
		t.Fatalf("RegisterAndScan second root: %v", err)
	}

	// 1. Verify GET /api/v1/files returns normalized root_id, root_name, rel_dir and zero OS paths.
	resp, err := http.Get(h.baseURL + "/api/v1/files")
	if err != nil {
		t.Fatalf("GET /api/v1/files: %v", err)
	}
	rawFiles, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/files status=%d body=%s", resp.StatusCode, string(rawFiles))
	}

	for _, forbidden := range []string{dir, filepath.ToSlash(dir), animeDir, mangaDir} {
		if strings.Contains(string(rawFiles), forbidden) {
			t.Fatalf("GET /api/v1/files leaked host path %q: %s", forbidden, string(rawFiles))
		}
	}

	var items []api.FileItemDTO
	if err := json.Unmarshal(rawFiles, &items); err != nil {
		t.Fatalf("decode files: %v", err)
	}
	if len(items) != 5 {
		t.Fatalf("expected 5 indexed files, got %d", len(items))
	}

	byName := make(map[string]api.FileItemDTO, len(items))
	for _, it := range items {
		byName[it.Name] = it
		if it.RootID <= 0 {
			t.Errorf("item %q missing positive root_id: %+v", it.Name, it)
		}
		if strings.Contains(it.RelDir, `\`) {
			t.Errorf("item %q rel_dir contains backslash: %q", it.Name, it.RelDir)
		}
	}

	if got := byName["Episode 2.mkv"]; got.RootName != "Anime" || got.RelDir != "Urusei Yatsura/OVAs" {
		t.Errorf("Episode 2.mkv metadata = (%q, %q), want (Anime, Urusei Yatsura/OVAs)", got.RootName, got.RelDir)
	}
	if got := byName["README.txt"]; got.RootName != "Manga" || got.RelDir != "" {
		t.Errorf("README.txt metadata = (%q, %q), want (Manga, \"\")", got.RootName, got.RelDir)
	}
	if got := byName["Chapter 2.pdf"]; got.RootName != "Manga" || got.RelDir != "Dragon Ball" {
		t.Errorf("Chapter 2.pdf metadata = (%q, %q), want (Manga, Dragon Ball)", got.RootName, got.RelDir)
	}

	// 2. Verify GET /api/v1/folders aggregates counts & sizes without exposing OS paths.
	fResp, err := http.Get(h.baseURL + "/api/v1/folders")
	if err != nil {
		t.Fatalf("GET /api/v1/folders: %v", err)
	}
	rawFolders, _ := io.ReadAll(fResp.Body)
	_ = fResp.Body.Close()
	if fResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/folders status=%d body=%s", fResp.StatusCode, string(rawFolders))
	}
	for _, forbidden := range []string{dir, filepath.ToSlash(dir), animeDir, mangaDir} {
		if strings.Contains(string(rawFolders), forbidden) {
			t.Fatalf("GET /api/v1/folders leaked host path %q: %s", forbidden, string(rawFolders))
		}
	}

	var folders []api.FolderSummaryDTO
	if err := json.Unmarshal(rawFolders, &folders); err != nil {
		t.Fatalf("decode folders: %v", err)
	}
	folderByKey := make(map[string]api.FolderSummaryDTO, len(folders))
	for _, f := range folders {
		folderByKey[f.RootName+"|"+f.RelDir] = f
	}
	if got := folderByKey["Anime|Urusei Yatsura"]; got.ItemCount != 2 {
		t.Errorf("Anime/Urusei Yatsura recursive count = %d, want 2 (%+v)", got.ItemCount, got)
	}
	if got := folderByKey["Manga|"]; got.ItemCount != 3 {
		t.Errorf("Manga root recursive count = %d, want 3 (%+v)", got.ItemCount, got)
	}
	if got := folderByKey["Manga|Dragon Ball"]; got.ItemCount != 2 {
		t.Errorf("Manga/Dragon Ball count = %d, want 2 (%+v)", got.ItemCount, got)
	}

	// 3. Verify nested files still serve strictly by UUID and reject raw folder paths/traversal.
	ep2 := byName["Episode 2.mkv"]
	okResp, err := http.Get(h.baseURL + "/api/v1/files/" + ep2.ID + "/content?download=1")
	if err != nil {
		t.Fatalf("GET nested file by UUID: %v", err)
	}
	ep2Body, _ := io.ReadAll(okResp.Body)
	_ = okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK || string(ep2Body) != "ep2-bytes" {
		t.Fatalf("GET nested UUID got status=%d body=%q", okResp.StatusCode, string(ep2Body))
	}

	badPaths := []string{
		"/api/v1/files/Dragon%20Ball/Chapter%202.pdf/content",
		"/api/v1/files/Urusei%20Yatsura%2FOVAs%2FEpisode%202.mkv/content",
		"/api/v1/files/..%2FAnime%2F..%2FManga%2FREADME.txt/content",
	}
	for _, bp := range badPaths {
		badResp, err := http.Get(h.baseURL + bp)
		if err != nil {
			t.Fatalf("GET %s: %v", bp, err)
		}
		_, _ = io.Copy(io.Discard, badResp.Body)
		_ = badResp.Body.Close()
		if badResp.StatusCode != http.StatusBadRequest && badResp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s status=%d, want 400 or 404", bp, badResp.StatusCode)
		}
	}
}
