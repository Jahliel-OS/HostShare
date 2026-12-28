package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBandwidthThrottlingAccuracyAndRangeIntegrity(t *testing.T) {
	// 192 KiB payload throttled to 128 KiB/s -> theoretical ~1.4s after initial ~100ms burst.
	const payloadSize = 192 * 1024
	const limitBPS = 128 * 1024

	data := make([]byte, payloadSize)
	for i := range data {
		data[i] = byte((i*31 + 17) & 0xff)
	}
	wantSum := sha256.Sum256(data)
	wantHex := hex.EncodeToString(wantSum[:])

	env := newAdminTestEnv(t, false)
	binPath := filepath.Join(env.shareDir, "stream_sample.bin")
	if err := os.WriteFile(binPath, data, 0o644); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	if _, err := env.indexer.ScanAll(t.Context()); err != nil {
		t.Fatalf("scan payload: %v", err)
	}

	files, err := env.store.ListFiles(t.Context())
	if err != nil {
		t.Fatalf("list files: %v", err)
	}
	var targetID, targetETag string
	for _, f := range files {
		if f.Name == "stream_sample.bin" {
			targetID = f.ID
			targetETag = f.ETag
			break
		}
	}
	if targetID == "" {
		t.Fatalf("stream_sample.bin not indexed")
	}

	env.hostCtrl.Limiter().SetLimitBPS(limitBPS)

	// 1. Full throttled transfer: verify SHA-256 parity and elapsed duration accuracy.
	start := time.Now()
	resp, err := env.client.Get(env.hostCtrl.PublicURL() + "/api/v1/files/" + targetID + "/content")
	if err != nil {
		t.Fatalf("GET throttled content: %v", err)
	}
	got, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("read throttled body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	gotSum := sha256.Sum256(got)
	if hex.EncodeToString(gotSum[:]) != wantHex {
		t.Fatalf("SHA-256 mismatch on throttled transfer")
	}
	// Expected duration: (192 KiB - ~12.8 KiB burst) / 128 KiB/s ≈ 1.40s.
	// Allow generous CI scheduling bounds [0.95s, 3.0s] while strictly proving throttling occurred.
	if elapsed < 950*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("throttled duration %v outside expected accuracy window [0.95s, 3.0s]", elapsed)
	}
	if bps := env.hostCtrl.Limiter().CurrentUploadBPS(); bps <= 0 {
		t.Fatalf("expected CurrentUploadBPS > 0 after transfer, got %d", bps)
	}

	// 2. Range + If-Range partial transfer under throttling must preserve exact 206 semantics.
	req, _ := http.NewRequest(http.MethodGet, env.hostCtrl.PublicURL()+"/api/v1/files/"+targetID+"/content", nil)
	req.Header.Set("Range", "bytes=1024-17407")
	req.Header.Set("If-Range", targetETag)
	rangeResp, err := env.client.Do(req)
	if err != nil {
		t.Fatalf("GET throttled Range: %v", err)
	}
	sliceBytes, err := io.ReadAll(rangeResp.Body)
	_ = rangeResp.Body.Close()
	if err != nil {
		t.Fatalf("read Range body: %v", err)
	}
	if rangeResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("Range status = %d, want 206", rangeResp.StatusCode)
	}
	if rangeResp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("missing Accept-Ranges: bytes")
	}
	if !bytes.Equal(sliceBytes, data[1024:17408]) {
		t.Fatalf("Range byte content mismatch under throttling")
	}

	// 3. Max concurrent stream cap enforces 503 when saturated.
	env.hostCtrl.Limiter().SetLimitBPS(32 * 1024)
	env.hostCtrl.Limiter().SetMaxStreams(1)

	slowDone := make(chan error, 1)
	go func() {
		r, err := env.client.Get(env.hostCtrl.PublicURL() + "/api/v1/files/" + targetID + "/content")
		if err != nil {
			slowDone <- err
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		slowDone <- nil
	}()

	// Wait until the first stream occupies the single active slot.
	deadline := time.Now().Add(2 * time.Second)
	for env.hostCtrl.Limiter().ActiveStreams() == 0 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if env.hostCtrl.Limiter().ActiveStreams() == 0 {
		t.Fatalf("first stream never became active")
	}

	secondResp, err := env.client.Get(env.hostCtrl.PublicURL() + "/api/v1/files/" + targetID + "/content")
	if err != nil {
		t.Fatalf("second concurrent GET: %v", err)
	}
	_, _ = io.Copy(io.Discard, secondResp.Body)
	_ = secondResp.Body.Close()
	if secondResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("second concurrent stream status = %d, want 503", secondResp.StatusCode)
	}
	if secondResp.Header.Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 503 too_many_streams")
	}

	// Remove bandwidth cap so the first stream drains instantaneously.
	env.hostCtrl.Limiter().SetLimitBPS(0)
	if err := <-slowDone; err != nil {
		t.Fatalf("first stream failed: %v", err)
	}
}
