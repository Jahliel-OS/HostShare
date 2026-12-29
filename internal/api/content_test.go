package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hostshare/internal/api"
	"hostshare/internal/catalog"
)

func TestPathTraversalAndUnknownUUIDRejection(t *testing.T) {
	dir := t.TempDir()
	shareDir := filepath.Join(dir, "shared")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("mkdir share: %v", err)
	}
	if err := os.WriteFile(filepath.Join(shareDir, "hello.txt"), []byte("public"), 0o644); err != nil {
		t.Fatalf("write hello.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("private"), 0o644); err != nil {
		t.Fatalf("write secret.txt: %v", err)
	}

	h := startTestHost(t, filepath.Join(dir, "host.db"), shareDir, filepath.Join(dir, "thumbs"), "my-host", time.Second)
	defer h.shutdown(t)

	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	cases := []struct {
		name       string
		path       string
		wantStatus int
	}{
		{"unknown valid UUID returns 404", "/api/v1/files/550e8400-e29b-41d4-a716-446655440000/content", http.StatusNotFound},
		{"non-UUID filename rejected with 400", "/api/v1/files/hello.txt/content", http.StatusBadRequest},
		{"raw dot-dot traversal rejected with 400", "/api/v1/files/../../secret.txt/content", http.StatusBadRequest},
		{"percent-encoded traversal rejected with 400", "/api/v1/files/..%2F..%2Fsecret.txt/content", http.StatusBadRequest},
		{"encoded dot-dot segment rejected with 400", "/api/v1/files/%2e%2e/secret.txt/content", http.StatusBadRequest},
		{"backslash traversal rejected with 400", "/api/v1/files/..%5Csecret.txt/content", http.StatusBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := client.Get(h.baseURL + tc.path)
			if err != nil {
				t.Fatalf("GET %s: %v", tc.path, err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()

			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("GET %s: got status %d (body=%s), want %d", tc.path, resp.StatusCode, string(body), tc.wantStatus)
			}
			if bytes.Contains(body, []byte("private")) {
				t.Fatalf("response leaked outside file content")
			}
		})
	}
}

func TestFilesContractRangeIfRangeAndHeaders(t *testing.T) {
	dir := t.TempDir()
	shareDir := filepath.Join(dir, "shared")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("mkdir share: %v", err)
	}

	videoPath := filepath.Join(shareDir, "movie_night.mp4")
	videoData := bytes.Repeat([]byte("0123456789abcdef"), 1024)
	if err := os.WriteFile(videoPath, videoData, 0o644); err != nil {
		t.Fatalf("write movie: %v", err)
	}
	createSmallPNG(t, filepath.Join(shareDir, "still.png"))
	if err := os.WriteFile(filepath.Join(shareDir, "page.html"), []byte("<html><script>alert(1)</script></html>"), 0o644); err != nil {
		t.Fatalf("write html: %v", err)
	}
	if err := os.WriteFile(filepath.Join(shareDir, "empty.bin"), nil, 0o644); err != nil {
		t.Fatalf("write empty: %v", err)
	}

	h := startTestHost(t, filepath.Join(dir, "host.db"), shareDir, filepath.Join(dir, "thumbs"), "my-host", time.Second)
	defer h.shutdown(t)

	resp, err := http.Get(h.baseURL + "/api/v1/files")
	if err != nil {
		t.Fatalf("GET /api/v1/files: %v", err)
	}
	rawJSON, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/files status=%d body=%s", resp.StatusCode, string(rawJSON))
	}
	if strings.Contains(string(rawJSON), filepath.ToSlash(shareDir)) || strings.Contains(string(rawJSON), shareDir) {
		t.Fatalf("GET /api/v1/files leaked filesystem path: %s", string(rawJSON))
	}

	var items []api.FileItemDTO
	if err := json.Unmarshal(rawJSON, &items); err != nil {
		t.Fatalf("unmarshal files: %v", err)
	}
	if len(items) != 4 {
		t.Fatalf("expected 4 indexed files, got %d", len(items))
	}

	byName := make(map[string]api.FileItemDTO, len(items))
	for _, it := range items {
		byName[it.Name] = it
		if !catalog.IsValidUUID(it.ID) {
			t.Errorf("item %q invalid UUID %q", it.Name, it.ID)
		}
		if !strings.HasPrefix(it.ETag, `"`) || !strings.HasSuffix(it.ETag, `"`) {
			t.Errorf("item %q non-quoted ETag %q", it.Name, it.ETag)
		}
		if _, err := time.Parse(time.RFC3339, it.ModifiedAt); err != nil {
			t.Errorf("item %q invalid modified_at %q: %v", it.Name, it.ModifiedAt, err)
		}
	}

	movie := byName["movie_night.mp4"]
	if movie.MediaType != "video" || movie.MimeType != "video/mp4" || movie.SizeBytes != int64(len(videoData)) {
		t.Fatalf("unexpected movie metadata: %+v", movie)
	}
	still := byName["still.png"]
	if still.MediaType != "image" || !still.HasThumbnail {
		t.Fatalf("unexpected image metadata: %+v", still)
	}

	// Range + matching If-Range returns 206 Partial Content with inline media headers.
	req, _ := http.NewRequest(http.MethodGet, h.baseURL+"/api/v1/files/"+movie.ID+"/content", nil)
	req.Header.Set("Range", "bytes=100-199")
	req.Header.Set("If-Range", movie.ETag)
	partResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("range request: %v", err)
	}
	partBody, _ := io.ReadAll(partResp.Body)
	_ = partResp.Body.Close()
	if partResp.StatusCode != http.StatusPartialContent || !bytes.Equal(partBody, videoData[100:200]) {
		t.Fatalf("expected 206 + exact 100 bytes, got status=%d len=%d", partResp.StatusCode, len(partBody))
	}
	if partResp.Header.Get("Accept-Ranges") != "bytes" || partResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("missing streaming/security headers: Accept-Ranges=%q XCTO=%q",
			partResp.Header.Get("Accept-Ranges"), partResp.Header.Get("X-Content-Type-Options"))
	}
	if !strings.HasPrefix(partResp.Header.Get("Content-Disposition"), "inline") {
		t.Errorf("expected inline Content-Disposition for video/mp4, got %q", partResp.Header.Get("Content-Disposition"))
	}
	if want := fmt.Sprintf("bytes 100-199/%d", len(videoData)); partResp.Header.Get("Content-Range") != want {
		t.Errorf("Content-Range=%q, want %q", partResp.Header.Get("Content-Range"), want)
	}

	// Mismatched If-Range returns 200 OK with full file body.
	staleReq, _ := http.NewRequest(http.MethodGet, h.baseURL+"/api/v1/files/"+movie.ID+"/content", nil)
	staleReq.Header.Set("Range", "bytes=100-199")
	staleReq.Header.Set("If-Range", `"stale-etag-mismatch"`)
	staleResp, err := http.DefaultClient.Do(staleReq)
	if err != nil {
		t.Fatalf("stale If-Range request: %v", err)
	}
	staleBody, _ := io.ReadAll(staleResp.Body)
	_ = staleResp.Body.Close()
	if staleResp.StatusCode != http.StatusOK || !bytes.Equal(staleBody, videoData) {
		t.Fatalf("expected 200 OK + full file on mismatched If-Range, got status=%d len=%d", staleResp.StatusCode, len(staleBody))
	}

	// Out-of-bounds Range returns 416 Range Not Satisfiable.
	oobReq, _ := http.NewRequest(http.MethodGet, h.baseURL+"/api/v1/files/"+movie.ID+"/content", nil)
	oobReq.Header.Set("Range", "bytes=999999-1000000")
	oobResp, err := http.DefaultClient.Do(oobReq)
	if err != nil {
		t.Fatalf("oob range request: %v", err)
	}
	_, _ = io.Copy(io.Discard, oobResp.Body)
	_ = oobResp.Body.Close()
	if oobResp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("expected 416, got %d", oobResp.StatusCode)
	}

	// HTML served as attachment with nosniff; 0-byte file serves cleanly.
	htmlResp, err := http.Get(h.baseURL + "/api/v1/files/" + byName["page.html"].ID + "/content")
	if err != nil {
		t.Fatalf("GET html: %v", err)
	}
	_, _ = io.Copy(io.Discard, htmlResp.Body)
	_ = htmlResp.Body.Close()
	if !strings.HasPrefix(htmlResp.Header.Get("Content-Disposition"), "attachment") || htmlResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("unsafe HTML headers: CD=%q XCTO=%q", htmlResp.Header.Get("Content-Disposition"), htmlResp.Header.Get("X-Content-Type-Options"))
	}

	emptyResp, err := http.Get(h.baseURL + "/api/v1/files/" + byName["empty.bin"].ID + "/content")
	if err != nil {
		t.Fatalf("GET empty: %v", err)
	}
	emptyBody, _ := io.ReadAll(emptyResp.Body)
	_ = emptyResp.Body.Close()
	if emptyResp.StatusCode != http.StatusOK || len(emptyBody) != 0 {
		t.Fatalf("expected 200 + 0 bytes for empty.bin, got status=%d len=%d", emptyResp.StatusCode, len(emptyBody))
	}

	// Thumbnail endpoint returns cached JPEG.
	thumbResp, err := http.Get(h.baseURL + "/api/v1/files/" + still.ID + "/thumb")
	if err != nil {
		t.Fatalf("GET thumb: %v", err)
	}
	thumbBytes, _ := io.ReadAll(thumbResp.Body)
	_ = thumbResp.Body.Close()
	if thumbResp.StatusCode != http.StatusOK || thumbResp.Header.Get("Content-Type") != "image/jpeg" || len(thumbBytes) == 0 {
		t.Fatalf("unexpected thumb response: status=%d ct=%q len=%d", thumbResp.StatusCode, thumbResp.Header.Get("Content-Type"), len(thumbBytes))
	}

	// In-place disk edit invalidates stale If-Range immediately without rescan.
	mutatedData := bytes.Repeat([]byte("fedcba9876543210"), 1024)
	if err := os.WriteFile(videoPath, mutatedData, 0o644); err != nil {
		t.Fatalf("mutate video: %v", err)
	}
	mutReq, _ := http.NewRequest(http.MethodGet, h.baseURL+"/api/v1/files/"+movie.ID+"/content", nil)
	mutReq.Header.Set("Range", "bytes=0-127")
	mutReq.Header.Set("If-Range", movie.ETag)
	mutResp, err := http.DefaultClient.Do(mutReq)
	if err != nil {
		t.Fatalf("mutated If-Range: %v", err)
	}
	mutBody, _ := io.ReadAll(mutResp.Body)
	_ = mutResp.Body.Close()
	if mutResp.StatusCode != http.StatusOK || mutResp.Header.Get("ETag") == movie.ETag || !bytes.Equal(mutBody, mutatedData) {
		t.Fatalf("expected 200 + new ETag + mutated body after disk edit, got status=%d etag=%q", mutResp.StatusCode, mutResp.Header.Get("ETag"))
	}
}

func TestEmptyCatalogReturnsJSONArrayNotNull(t *testing.T) {
	dir := t.TempDir()
	shareDir := filepath.Join(dir, "empty-shared")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("mkdir empty-shared: %v", err)
	}
	h := startTestHost(t, filepath.Join(dir, "host.db"), shareDir, filepath.Join(dir, "thumbs"), "my-host", time.Second)
	defer h.shutdown(t)

	resp, err := http.Get(h.baseURL + "/api/v1/files")
	if err != nil {
		t.Fatalf("GET /api/v1/files: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("expected 200 + [], got status=%d body=%q", resp.StatusCode, string(body))
	}
}

func TestDownloadQueryParamAndRFC5987ContentDisposition(t *testing.T) {
	dir := t.TempDir()
	shareDir := filepath.Join(dir, "shared")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("mkdir share: %v", err)
	}

	samples := map[string][]byte{
		"Dragon Ball 346.pdf":                                  []byte("%PDF-1.4\n%fake pdf bytes\n"),
		"Urusei Yatsura Ova 06.mkv":                            []byte("\x1a\x45\xdf\xa3fake-mkv-bytes"),
		"Avengers.Endgame.2019.1080p.BluRay.x264-[YTS.LT].mp4": bytes.Repeat([]byte("mp4data"), 64),
	}
	for name, content := range samples {
		if err := os.WriteFile(filepath.Join(shareDir, name), content, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	h := startTestHost(t, filepath.Join(dir, "host.db"), shareDir, filepath.Join(dir, "thumbs"), "my-host", time.Second)
	defer h.shutdown(t)

	resp, err := http.Get(h.baseURL + "/api/v1/files")
	if err != nil {
		t.Fatalf("GET /api/v1/files: %v", err)
	}
	var items []api.FileItemDTO
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		_ = resp.Body.Close()
		t.Fatalf("decode files: %v", err)
	}
	_ = resp.Body.Close()

	byName := make(map[string]api.FileItemDTO, len(items))
	for _, it := range items {
		byName[it.Name] = it
	}

	checks := []struct {
		fileName       string
		query          string
		wantPrefix     string
		wantEncodedSub string
	}{
		{"Dragon Ball 346.pdf", "?download=1", "attachment;", "filename*=UTF-8''Dragon%20Ball%20346.pdf"},
		{"Urusei Yatsura Ova 06.mkv", "?download=1", "attachment;", "filename*=UTF-8''Urusei%20Yatsura%20Ova%2006.mkv"},
		{"Urusei Yatsura Ova 06.mkv", "?intent=stream", "attachment;", "filename*=UTF-8''Urusei%20Yatsura%20Ova%2006.mkv"},
		{
			"Avengers.Endgame.2019.1080p.BluRay.x264-[YTS.LT].mp4",
			"?download=1",
			"attachment;",
			"filename*=UTF-8''Avengers.Endgame.2019.1080p.BluRay.x264-%5BYTS.LT%5D.mp4",
		},
		{
			"Avengers.Endgame.2019.1080p.BluRay.x264-[YTS.LT].mp4",
			"?intent=download",
			"attachment;",
			"filename*=UTF-8''Avengers.Endgame.2019.1080p.BluRay.x264-%5BYTS.LT%5D.mp4",
		},
		{
			"Avengers.Endgame.2019.1080p.BluRay.x264-[YTS.LT].mp4",
			"?intent=stream",
			"inline;",
			"filename*=UTF-8''Avengers.Endgame.2019.1080p.BluRay.x264-%5BYTS.LT%5D.mp4",
		},
	}

	for _, tc := range checks {
		item, ok := byName[tc.fileName]
		if !ok {
			t.Fatalf("file %q not indexed", tc.fileName)
		}
		r, err := http.Get(h.baseURL + "/api/v1/files/" + item.ID + "/content" + tc.query)
		if err != nil {
			t.Fatalf("GET %s%s: %v", tc.fileName, tc.query, err)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()

		cd := r.Header.Get("Content-Disposition")
		if !strings.HasPrefix(cd, tc.wantPrefix) || !strings.Contains(cd, tc.wantEncodedSub) {
			t.Errorf("GET %s%s Content-Disposition = %q, want prefix %q and %q",
				tc.fileName, tc.query, cd, tc.wantPrefix, tc.wantEncodedSub)
		}
		if r.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("GET %s%s missing X-Content-Type-Options: nosniff", tc.fileName, tc.query)
		}
	}
}
