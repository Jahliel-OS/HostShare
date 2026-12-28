package thumbs_test

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"hostshare/internal/store"
	"hostshare/internal/thumbs"
)

func TestPureGoImageThumbnailAndCache(t *testing.T) {
	ctx := context.Background()
	shareDir := t.TempDir()
	cacheDir := filepath.Join(t.TempDir(), "thumbs")

	srcPath := filepath.Join(shareDir, "landscape.png")
	writeTestPNG(t, srcPath, 1200, 600)

	svc, err := thumbs.NewService(cacheDir, "nonexistent-ffmpeg-binary-xyz", 2)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	if svc.FFmpegAvailable() {
		t.Fatalf("expected ffmpeg unavailable with nonexistent binary")
	}

	rec := store.FileRecord{
		ID:        "550e8400-e29b-41d4-a716-446655440000",
		RootPath:  shareDir,
		RelPath:   "landscape.png",
		Name:      "landscape.png",
		MimeType:  "image/png",
		MediaType: "image",
	}

	thumbPath, err := svc.GetOrCreate(ctx, rec, srcPath, `"etag-img-1"`)
	if err != nil {
		t.Fatalf("GetOrCreate image: %v", err)
	}

	f, err := os.Open(thumbPath)
	if err != nil {
		t.Fatalf("open thumb: %v", err)
	}
	defer f.Close()

	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		t.Fatalf("DecodeConfig thumb: %v", err)
	}
	if format != "jpeg" {
		t.Fatalf("expected jpeg thumbnail, got %q", format)
	}
	if cfg.Width != 480 || cfg.Height != 240 {
		t.Fatalf("expected 480x240 scaled thumbnail, got %dx%d", cfg.Width, cfg.Height)
	}

	// Second call hits disk cache cleanly.
	cachedPath, err := svc.GetOrCreate(ctx, rec, srcPath, `"etag-img-1"`)
	if err != nil || cachedPath != thumbPath {
		t.Fatalf("expected cache hit %q, got (%q, %v)", thumbPath, cachedPath, err)
	}
}

func TestVideoThumbnailFallbackAndSidecarPoster(t *testing.T) {
	ctx := context.Background()
	shareDir := t.TempDir()
	cacheDir := filepath.Join(t.TempDir(), "thumbs")

	videoPath := filepath.Join(shareDir, "clip.mp4")
	if err := os.WriteFile(videoPath, []byte("not-a-real-mp4"), 0o644); err != nil {
		t.Fatalf("write video: %v", err)
	}

	svc, err := thumbs.NewService(cacheDir, "nonexistent-ffmpeg-binary-xyz", 2)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// Without ffmpeg or sidecar poster, returns ErrUnavailable cleanly.
	noPosterRec := store.FileRecord{
		ID:        "550e8400-e29b-41d4-a716-446655440001",
		RootPath:  shareDir,
		RelPath:   "clip.mp4",
		Name:      "clip.mp4",
		MimeType:  "video/mp4",
		MediaType: "video",
	}
	if _, err := svc.GetOrCreate(ctx, noPosterRec, videoPath, `"etag-vid-1"`); !errors.Is(err, thumbs.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable without ffmpeg/poster, got %v", err)
	}

	// With sidecar poster, generates thumbnail in pure Go even without ffmpeg.
	posterPath := filepath.Join(shareDir, "clip.png")
	writeTestPNG(t, posterPath, 640, 640)

	withPosterRec := noPosterRec
	withPosterRec.PosterRelPath = "clip.png"
	thumbPath, err := svc.GetOrCreate(ctx, withPosterRec, videoPath, `"etag-vid-2"`)
	if err != nil {
		t.Fatalf("expected sidecar poster thumbnail, got %v", err)
	}
	if info, err := os.Stat(thumbPath); err != nil || info.Size() == 0 {
		t.Fatalf("expected non-empty cached sidecar thumb, got (%v, %v)", info, err)
	}
}

func writeTestPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 120, A: 255})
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
