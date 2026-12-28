package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"hostshare/internal/api"
	"hostshare/internal/store"
	"hostshare/internal/thumbs"
)

func TestWatchedEndpointsPersistPerUsername(t *testing.T) {
	dir := t.TempDir()
	shareDir := filepath.Join(dir, "shared")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("mkdir share: %v", err)
	}
	if err := os.WriteFile(filepath.Join(shareDir, "clip.mp4"), []byte("video-bytes"), 0o644); err != nil {
		t.Fatalf("write clip: %v", err)
	}

	h := startTestHost(t, filepath.Join(dir, "host.db"), shareDir, filepath.Join(dir, "thumbs"), "my-host", time.Second)
	defer h.shutdown(t)

	filesResp, err := http.Get(h.baseURL + "/api/v1/files")
	if err != nil {
		t.Fatalf("GET /api/v1/files: %v", err)
	}
	var items []api.FileItemDTO
	if err := json.NewDecoder(filesResp.Body).Decode(&items); err != nil {
		_ = filesResp.Body.Close()
		t.Fatalf("decode files: %v", err)
	}
	_ = filesResp.Body.Close()
	fileID := items[0].ID

	// Upsert watched state for alex.
	putReq, _ := http.NewRequest(
		http.MethodPut,
		h.baseURL+"/api/v1/watched/"+fileID,
		strings.NewReader(`{"client_name":"alex","watched":true,"position_seconds":42.5}`),
	)
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil {
		t.Fatalf("PUT /api/v1/watched: %v", err)
	}
	_, _ = io.Copy(io.Discard, putResp.Body)
	_ = putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT watched status=%d, want 200", putResp.StatusCode)
	}

	// alex sees watched=true; sam sees empty list.
	alexResp, err := http.Get(h.baseURL + "/api/v1/watched?client_name=alex")
	if err != nil {
		t.Fatalf("GET watched alex: %v", err)
	}
	var alexList []api.WatchedStateDTO
	if err := json.NewDecoder(alexResp.Body).Decode(&alexList); err != nil {
		_ = alexResp.Body.Close()
		t.Fatalf("decode alex watched: %v", err)
	}
	_ = alexResp.Body.Close()
	if len(alexList) != 1 || alexList[0].FileID != fileID || !alexList[0].Watched || alexList[0].PositionSeconds != 42.5 {
		t.Fatalf("unexpected alex watched list: %+v", alexList)
	}

	samResp, err := http.Get(h.baseURL + "/api/v1/watched?client_name=sam")
	if err != nil {
		t.Fatalf("GET watched sam: %v", err)
	}
	samBody, _ := io.ReadAll(samResp.Body)
	_ = samResp.Body.Close()
	if strings.TrimSpace(string(samBody)) != "[]" {
		t.Fatalf("expected [] for sam, got %q", string(samBody))
	}
}

func TestEmbeddedSPAFallbackAndAPI404Isolation(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "host.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	thumbSvc, err := thumbs.NewService(filepath.Join(t.TempDir(), "thumbs"), "nonexistent-ffmpeg", 2)
	if err != nil {
		t.Fatalf("thumbs.NewService: %v", err)
	}

	fakeDist := fstest.MapFS{
		"index.html":        &fstest.MapFile{Data: []byte("<!doctype html><html><body>HostShare SPA</body></html>"), ModTime: time.Now()},
		"assets/app-123.js": &fstest.MapFile{Data: []byte("console.log('ok');"), ModTime: time.Now()},
	}
	srv := api.NewServer(api.ServerConfig{
		Domain: "my-host",
		WebFS:  fakeDist,
	}, st, thumbSvc)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Root serves index.html.
	rootResp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	rootBody, _ := io.ReadAll(rootResp.Body)
	_ = rootResp.Body.Close()
	if rootResp.StatusCode != http.StatusOK || !strings.Contains(string(rootBody), "HostShare SPA") {
		t.Fatalf("GET /: status=%d body=%s", rootResp.StatusCode, string(rootBody))
	}

	// Hashed asset serves with immutable cache header.
	assetResp, err := http.Get(ts.URL + "/assets/app-123.js")
	if err != nil {
		t.Fatalf("GET asset: %v", err)
	}
	_, _ = io.Copy(io.Discard, assetResp.Body)
	_ = assetResp.Body.Close()
	if assetResp.StatusCode != http.StatusOK || !strings.Contains(assetResp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("GET asset: status=%d cache=%q", assetResp.StatusCode, assetResp.Header.Get("Cache-Control"))
	}

	// Missing API route still returns 404 JSON, never index.html.
	apiResp, err := http.Get(ts.URL + "/api/v1/unknown-endpoint")
	if err != nil {
		t.Fatalf("GET unknown api: %v", err)
	}
	apiBody, _ := io.ReadAll(apiResp.Body)
	_ = apiResp.Body.Close()
	if apiResp.StatusCode != http.StatusNotFound || !strings.Contains(apiResp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("expected 404 JSON for unknown API, got status=%d ct=%q body=%s",
			apiResp.StatusCode, apiResp.Header.Get("Content-Type"), string(apiBody))
	}
}
