package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hostshare/internal/api"
	"hostshare/internal/auth"
	"hostshare/internal/catalog"
	"hostshare/internal/media"
	"hostshare/internal/store"
	"hostshare/internal/thumbs"
)

func TestMediaEndpointsAndAuditDeduplication(t *testing.T) {
	ffmpegPath, ffprobePath := media.DetectFFmpeg("")
	if ffmpegPath == "" || ffprobePath == "" {
		t.Skip("ffmpeg/ffprobe not installed; skipping API media integration test")
	}

	ctx := context.Background()
	tmp := t.TempDir()
	shareDir := filepath.Join(tmp, "share")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	mkvPath := filepath.Join(shareDir, "clip.mkv")
	bmpPath := filepath.Join(shareDir, "shot.bmp")
	pdfPath := filepath.Join(shareDir, "manual.pdf")

	if out, err := exec.Command(
		ffmpegPath, "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24:duration=2",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p",
		"-c:a", "ac3",
		mkvPath,
	).CombinedOutput(); err != nil {
		t.Fatalf("synthesize mkv: %v (%s)", err, string(out))
	}

	if out, err := exec.Command(
		ffmpegPath, "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=640x480:rate=1",
		"-frames:v", "1",
		bmpPath,
	).CombinedOutput(); err != nil {
		t.Fatalf("synthesize bmp: %v (%s)", err, string(out))
	}

	if err := os.WriteFile(pdfPath, []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\ntrailer\n<<>>\n%%EOF\n"), 0o644); err != nil {
		t.Fatalf("write pdf: %v", err)
	}

	st, err := store.Open(ctx, filepath.Join(tmp, "host.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	authSvc, err := auth.NewService(ctx, st, auth.Config{InitialMode: auth.ModeOpen})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}

	thumbSvc, err := thumbs.NewService(filepath.Join(tmp, "thumbs"), ffmpegPath, 1)
	if err != nil {
		t.Fatalf("thumbs.NewService: %v", err)
	}

	mediaSvc, err := media.NewService(media.Config{
		CacheDir:           filepath.Join(tmp, "media"),
		FFmpegPath:         ffmpegPath,
		FFprobePath:        ffprobePath,
		SessionIdleTimeout: 30 * time.Second,
		SegmentDuration:    1 * time.Second,
		Store:              st,
	})
	if err != nil {
		t.Fatalf("media.NewService: %v", err)
	}
	defer mediaSvc.Close()

	indexer := catalog.NewIndexer(st, true)
	if _, err := indexer.RegisterAndScan(ctx, []string{shareDir}); err != nil {
		t.Fatalf("RegisterAndScan: %v", err)
	}

	items, err := st.ListFiles(ctx)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	byName := make(map[string]store.FileRecord, len(items))
	for _, it := range items {
		byName[it.Name] = it
	}

	srv := api.NewServer(api.ServerConfig{
		Domain: "test.local",
		Auth:   authSvc,
		Media:  mediaSvc,
	}, st, thumbSvc)

	// Open-mode login to obtain a session cookie.
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"viewer"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login status = %d: %s", loginRec.Code, loginRec.Body.String())
	}
	cookies := loginRec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected session cookie from login")
	}
	sessCookie := cookies[0]

	// 1. /media-info for H.264 + AC3 MKV -> mode=remux
	mkvItem := byName["clip.mkv"]
	infoReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+mkvItem.ID+"/media-info", nil)
	infoReq.AddCookie(sessCookie)
	infoRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(infoRec, infoReq)
	if infoRec.Code != http.StatusOK {
		t.Fatalf("media-info status = %d: %s", infoRec.Code, infoRec.Body.String())
	}
	var info media.MediaInfo
	if err := json.Unmarshal(infoRec.Body.Bytes(), &info); err != nil {
		t.Fatalf("unmarshal media-info: %v", err)
	}
	if info.Mode != media.ModeRemux {
		t.Fatalf("expected mode=remux for H264+AC3 MKV, got %q", info.Mode)
	}

	// 2. Fetch HLS playlist + seg_00000.ts twice -> only 1 STREAM audit log row
	for _, target := range []string{
		"/api/v1/files/" + mkvItem.ID + "/hls/original/index.m3u8",
		"/api/v1/files/" + mkvItem.ID + "/hls/original/seg_00000.ts",
		"/api/v1/files/" + mkvItem.ID + "/hls/original/index.m3u8",
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.AddCookie(sessCookie)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d: %s", target, rec.Code, rec.Body.String())
		}
	}

	logs, err := st.ListAuditLogs(ctx, 50)
	if err != nil {
		t.Fatalf("ListAuditLogs: %v", err)
	}
	streamCount := 0
	for _, l := range logs {
		if l.EventType == "stream" && l.Detail == "clip.mkv" {
			streamCount++
		}
	}
	if streamCount != 1 {
		t.Fatalf("expected exactly 1 deduplicated stream audit entry for HLS, got %d", streamCount)
	}

	// 3. /preview for BMP -> image/webp
	bmpItem := byName["shot.bmp"]
	prevReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+bmpItem.ID+"/preview", nil)
	prevReq.AddCookie(sessCookie)
	prevRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(prevRec, prevReq)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("preview status = %d: %s", prevRec.Code, prevRec.Body.String())
	}
	if ct := prevRec.Header().Get("Content-Type"); ct != "image/webp" {
		t.Fatalf("expected image/webp preview Content-Type, got %q", ct)
	}

	// 4. PDF ?intent=preview -> inline, ?download=1 -> attachment
	pdfItem := byName["manual.pdf"]
	pdfPrevReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+pdfItem.ID+"/content?intent=preview", nil)
	pdfPrevReq.AddCookie(sessCookie)
	pdfPrevRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(pdfPrevRec, pdfPrevReq)
	if pdfPrevRec.Code != http.StatusOK {
		t.Fatalf("pdf preview status = %d", pdfPrevRec.Code)
	}
	if cd := pdfPrevRec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "inline;") {
		t.Fatalf("expected inline Content-Disposition for pdf preview, got %q", cd)
	}

	pdfDlReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+pdfItem.ID+"/content?download=1", nil)
	pdfDlReq.AddCookie(sessCookie)
	pdfDlRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(pdfDlRec, pdfDlReq)
	if cd := pdfDlRec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") {
		t.Fatalf("expected attachment Content-Disposition for pdf download, got %q", cd)
	}
}
