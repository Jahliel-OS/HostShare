package api_test

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"hostshare/internal/api"
	"hostshare/internal/catalog"
	"hostshare/internal/store"
	"hostshare/internal/thumbs"
)

type testHost struct {
	server   *api.Server
	store    *store.Store
	indexer  *catalog.Indexer
	baseURL  string
	wsURL    string
	listener net.Listener
	errCh    chan error
}

func startTestHost(t *testing.T, dbPath, shareDir, thumbDir, domain string, heartbeat time.Duration) *testHost {
	t.Helper()
	ctx := context.Background()

	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	thumbSvc, err := thumbs.NewService(thumbDir, "nonexistent-ffmpeg-binary-xyz", 2)
	if err != nil {
		_ = st.Close()
		t.Fatalf("thumbs.NewService: %v", err)
	}
	idx := catalog.NewIndexer(st, thumbSvc.FFmpegAvailable())
	if _, err := idx.RegisterAndScan(ctx, []string{shareDir}); err != nil {
		_ = st.Close()
		t.Fatalf("RegisterAndScan: %v", err)
	}

	srv := api.NewServer(api.ServerConfig{
		ListenAddr:        "127.0.0.1:0",
		Domain:            domain,
		HeartbeatInterval: heartbeat,
	}, st, thumbSvc)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = st.Close()
		t.Fatalf("net.Listen: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	addr := ln.Addr().String()
	return &testHost{
		server:   srv,
		store:    st,
		indexer:  idx,
		baseURL:  "http://" + addr,
		wsURL:    "ws://" + addr + "/api/v1/ws",
		listener: ln,
		errCh:    errCh,
	}
}

func (h *testHost) shutdown(t *testing.T) {
	t.Helper()
	defer func() {
		if err := h.store.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.server.Shutdown(ctx); err != nil {
		t.Fatalf("server.Shutdown: %v", err)
	}
	if err := <-h.errCh; err != nil {
		t.Fatalf("server Serve returned error: %v", err)
	}
}

func fetchRange(t *testing.T, url string, start, end int64, ifRange string) ([]byte, int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	req.Header.Set("If-Range", ifRange)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do range request: %v", err)
	}
	data, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatalf("read range body: %v", err)
	}
	return data, resp.StatusCode, resp.Header.Get("ETag")
}

func createSmallPNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{R: 50, G: 120, B: 200, A: 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create png: %v", err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatalf("encode png: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close png: %v", err)
	}
}
