package thumbs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"hostshare/internal/catalog"
	"hostshare/internal/store"
)

const (
	maxThumbDim    = 480
	jpegQuality    = 82
	ffmpegTimeout  = 15 * time.Second
)

// ErrUnavailable indicates a file cannot produce a thumbnail (e.g., non-media or no ffmpeg).
var ErrUnavailable = errors.New("thumbnail unavailable")

// Service generates and disk-caches thumbnails with bounded concurrency.
type Service struct {
	cacheDir   string
	ffmpegPath string
	sem        chan struct{}
}

// NewService constructs a thumbnail generator with bounded workers and optional ffmpeg detection.
func NewService(cacheDir, configuredFFmpeg string, workers int) (*Service, error) {
	if workers <= 0 {
		workers = 2
	}
	if cacheDir != "" {
		if err := os.MkdirAll(cacheDir, 0o755); err != nil {
			return nil, fmt.Errorf("thumbs: create cache dir %q: %w", cacheDir, err)
		}
	}
	ffmpegPath := detectFFmpeg(configuredFFmpeg)
	return &Service{
		cacheDir:   cacheDir,
		ffmpegPath: ffmpegPath,
		sem:        make(chan struct{}, workers),
	}, nil
}

// FFmpegAvailable reports whether ffmpeg was detected or configured.
func (s *Service) FFmpegAvailable() bool {
	return s != nil && s.ffmpegPath != ""
}

// GetOrCreate returns the cached JPEG thumbnail file path for rec, generating it lazily if absent.
func (s *Service) GetOrCreate(ctx context.Context, rec store.FileRecord, filePath, etag string) (string, error) {
	if s == nil || s.cacheDir == "" {
		return "", ErrUnavailable
	}
	cachePath := s.cachePathForETag(etag)
	if info, err := os.Stat(cachePath); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		return cachePath, nil
	}

	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-ctx.Done():
		return "", ctx.Err()
	}

	// Double-check after acquiring worker slot in case a concurrent caller generated it.
	if info, err := os.Stat(cachePath); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		return cachePath, nil
	}

	switch rec.MediaType {
	case "image":
		if !catalog.IsPureGoThumbImage(rec.MimeType) {
			return "", ErrUnavailable
		}
		if err := s.renderImageThumb(filePath, cachePath); err != nil {
			return "", err
		}
		return cachePath, nil

	case "video":
		if rec.PosterRelPath != "" {
			if posterPath, _, err := catalog.ResolveSafePath(rec.RootPath, rec.PosterRelPath); err == nil {
				if err := s.renderImageThumb(posterPath, cachePath); err == nil {
					return cachePath, nil
				}
			}
		}
		if s.ffmpegPath == "" {
			return "", ErrUnavailable
		}
		if err := s.renderVideoThumb(ctx, filePath, cachePath); err != nil {
			return "", err
		}
		return cachePath, nil

	default:
		return "", ErrUnavailable
	}
}

func (s *Service) cachePathForETag(etag string) string {
	sum := sha256.Sum256([]byte(etag))
	return filepath.Join(s.cacheDir, hex.EncodeToString(sum[:])+".jpg")
}

func (s *Service) renderImageThumb(srcPath, destPath string) error {
	f, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("thumbs: open image: %w", err)
	}
	defer f.Close()

	src, _, err := image.Decode(f)
	if err != nil {
		return fmt.Errorf("thumbs: decode image: %w", err)
	}

	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return fmt.Errorf("thumbs: invalid image dimensions %dx%d", w, h)
	}

	dstW, dstH := fitBounds(w, h, maxThumbDim)
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)

	return writeJPEGAtomically(destPath, dst)
}

func (s *Service) renderVideoThumb(ctx context.Context, srcPath, destPath string) error {
	tmpFile, err := os.CreateTemp(s.cacheDir, "vthumb-*.jpg")
	if err != nil {
		return fmt.Errorf("thumbs: create temp video thumb: %w", err)
	}
	tmpPath := tmpFile.Name()
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("thumbs: close temp video thumb: %w", err)
	}
	defer func() { _ = os.Remove(tmpPath) }()

	for _, seek := range []string{"00:00:01", "00:00:00"} {
		runCtx, cancel := context.WithTimeout(ctx, ffmpegTimeout)
		cmd := exec.CommandContext(
			runCtx,
			s.ffmpegPath,
			"-hide_banner",
			"-loglevel", "error",
			"-ss", seek,
			"-i", srcPath,
			"-frames:v", "1",
			"-vf", fmt.Sprintf("scale='min(%d,iw)':-2", maxThumbDim),
			"-q:v", "4",
			"-f", "image2",
			"-y", tmpPath,
		)
		err := cmd.Run()
		cancel()
		if err == nil {
			if info, statErr := os.Stat(tmpPath); statErr == nil && info.Size() > 0 {
				if renameErr := os.Rename(tmpPath, destPath); renameErr != nil {
					return fmt.Errorf("thumbs: commit video thumb: %w", renameErr)
				}
				return nil
			}
		}
	}
	return fmt.Errorf("thumbs: ffmpeg frame extraction failed: %w", ErrUnavailable)
}

func writeJPEGAtomically(destPath string, img image.Image) error {
	dir := filepath.Dir(destPath)
	tmp, err := os.CreateTemp(dir, "thumb-*.jpg")
	if err != nil {
		return fmt.Errorf("thumbs: create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := jpeg.Encode(tmp, img, &jpeg.Options{Quality: jpegQuality}); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("thumbs: encode jpeg: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("thumbs: close temp jpeg: %w", err)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return fmt.Errorf("thumbs: rename thumb cache file: %w", err)
	}
	cleanup = false
	return nil
}

func fitBounds(w, h, maxDim int) (int, int) {
	if w <= maxDim && h <= maxDim {
		return w, h
	}
	if w >= h {
		dstH := max(1, (h*maxDim)/w)
		return maxDim, dstH
	}
	dstW := max(1, (w*maxDim)/h)
	return dstW, maxDim
}

func detectFFmpeg(configured string) string {
	trimmed := strings.TrimSpace(configured)
	if trimmed != "" {
		if resolved, err := exec.LookPath(trimmed); err == nil {
			return resolved
		}
		return ""
	}
	resolved, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ""
	}
	return resolved
}
