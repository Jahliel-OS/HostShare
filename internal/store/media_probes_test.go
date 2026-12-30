package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"hostshare/internal/store"
)

func TestMediaProbeCacheByFileAndETag(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "host.db")
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	root, err := st.EnsureSharedRoot(ctx, filepath.Clean(t.TempDir()), "videos")
	if err != nil {
		t.Fatalf("EnsureSharedRoot: %v", err)
	}
	if err := st.UpsertFile(ctx, store.FileRecord{
		ID:         "11111111-1111-1111-1111-111111111111",
		RootID:     root.ID,
		RelPath:    "clip.mkv",
		Name:       "clip.mkv",
		SizeBytes:  1024,
		MimeType:   "video/x-matroska",
		MediaType:  "video",
		ModifiedAt: time.Now().UTC(),
		ETag:       `"etag-v1"`,
	}); err != nil {
		t.Fatalf("UpsertFile: %v", err)
	}

	if err := st.UpsertMediaProbe(ctx, store.MediaProbeRecord{
		FileID:          "11111111-1111-1111-1111-111111111111",
		ETag:            `"etag-v1"`,
		DurationSeconds: 12.5,
		Width:           1920,
		Height:          1080,
		VideoCodec:      "h264",
		PixelFormat:     "yuv420p",
		AudioCodec:      "ac3",
		AudioChannels:   6,
		SubtitlesJSON:   `[{"index":0,"stream_index":2,"language":"eng","codec":"subrip"}]`,
	}); err != nil {
		t.Fatalf("UpsertMediaProbe: %v", err)
	}

	got, err := st.GetMediaProbe(ctx, "11111111-1111-1111-1111-111111111111", `"etag-v1"`)
	if err != nil {
		t.Fatalf("GetMediaProbe: %v", err)
	}
	if got.VideoCodec != "h264" || got.AudioCodec != "ac3" || got.Width != 1920 {
		t.Fatalf("unexpected cached probe: %+v", got)
	}

	if _, err := st.GetMediaProbe(ctx, "11111111-1111-1111-1111-111111111111", `"etag-v2"`); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on mismatched ETag, got %v", err)
	}
}
