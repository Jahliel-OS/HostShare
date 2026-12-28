package api_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"hostshare/internal/api"
)

func TestMidDownloadServerRestartAndResumedSHA256Parity(t *testing.T) {
	dir := t.TempDir()
	shareDir := filepath.Join(dir, "shared")
	dbPath := filepath.Join(dir, "host.db")
	thumbDir := filepath.Join(dir, "thumbs")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("mkdir share: %v", err)
	}

	const totalSize = 512 * 1024
	original := make([]byte, totalSize)
	for i := range original {
		original[i] = byte((i*31 + (i >> 8)*17 + 7) & 0xff)
	}
	origSum := sha256.Sum256(original)
	origSHA256 := hex.EncodeToString(origSum[:])

	if err := os.WriteFile(filepath.Join(shareDir, "feature_film.mp4"), original, 0o644); err != nil {
		t.Fatalf("write feature_film.mp4: %v", err)
	}

	// Phase 1: Start Host #1 and download first 256 KiB in 64 KiB Range chunks.
	host1 := startTestHost(t, dbPath, shareDir, thumbDir, "my-host", time.Second)
	filesResp, err := http.Get(host1.baseURL + "/api/v1/files")
	if err != nil {
		t.Fatalf("host1 list files: %v", err)
	}
	var items []api.FileItemDTO
	if err := json.NewDecoder(filesResp.Body).Decode(&items); err != nil {
		_ = filesResp.Body.Close()
		t.Fatalf("decode host1 files: %v", err)
	}
	_ = filesResp.Body.Close()
	if len(items) != 1 {
		t.Fatalf("expected 1 file, got %d", len(items))
	}
	fileID := items[0].ID
	fileETag := items[0].ETag
	fileSize := items[0].SizeBytes

	const chunkSize int64 = 64 * 1024
	var downloaded bytes.Buffer
	var offset int64

	for i := 0; i < 4; i++ {
		end := min(offset+chunkSize-1, fileSize-1)
		chunk, status, gotETag := fetchRange(t, host1.baseURL+"/api/v1/files/"+fileID+"/content", offset, end, fileETag)
		if status != http.StatusPartialContent || gotETag != fileETag {
			t.Fatalf("host1 chunk %d: status=%d etag=%q", i, status, gotETag)
		}
		downloaded.Write(chunk)
		offset += int64(len(chunk))
	}
	if offset != 256*1024 {
		t.Fatalf("expected offset 262144 before restart, got %d", offset)
	}

	// Simulate Host shutdown mid-download.
	host1.shutdown(t)
	if _, err := http.Get(host1.baseURL + "/api/v1/files"); err == nil {
		t.Fatalf("expected host1 unreachable after shutdown")
	}

	// Phase 2: Restart Host #2 on same DB/folder and resume from exact byte offset.
	host2 := startTestHost(t, dbPath, shareDir, thumbDir, "my-host", time.Second)
	defer host2.shutdown(t)

	for offset < fileSize {
		end := min(offset+chunkSize-1, fileSize-1)
		chunk, status, gotETag := fetchRange(t, host2.baseURL+"/api/v1/files/"+fileID+"/content", offset, end, fileETag)
		if status != http.StatusPartialContent || gotETag != fileETag {
			t.Fatalf("host2 resumed chunk at offset %d: status=%d etag=%q", offset, status, gotETag)
		}
		downloaded.Write(chunk)
		offset += int64(len(chunk))
	}

	if int64(downloaded.Len()) != fileSize {
		t.Fatalf("reassembled length=%d, want %d", downloaded.Len(), fileSize)
	}
	resumedSum := sha256.Sum256(downloaded.Bytes())
	resumedSHA256 := hex.EncodeToString(resumedSum[:])
	if resumedSHA256 != origSHA256 {
		t.Fatalf("SHA-256 mismatch after mid-download restart: got %s, want %s", resumedSHA256, origSHA256)
	}
}
