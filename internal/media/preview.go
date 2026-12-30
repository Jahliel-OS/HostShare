package media

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"hostshare/internal/store"
)

const (
	previewMaxWidth = 1920
	previewTimeout  = 20 * time.Second
)

// GetImagePreview returns a cached WebP preview (max width 1920px, quality 82) for an image file.
func (s *Service) GetImagePreview(
	ctx context.Context,
	rec store.FileRecord,
	filePath, etag string,
) (string, error) {
	if !s.FFmpegAvailable() {
		return "", ErrUnavailable
	}
	if rec.MediaType != "image" {
		return "", ErrUnavailable
	}

	outPath := filepath.Join(s.previewDir, cacheHash(rec.ID, etag)+".webp")
	if info, err := os.Stat(outPath); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		return outPath, nil
	}

	tmpPath := strings.TrimSuffix(outPath, ".webp") + ".tmp.webp"
	renderCtx, cancel := context.WithTimeout(ctx, previewTimeout)
	defer cancel()

	scaleFilter := fmt.Sprintf("scale='min(%d,iw)':-2", previewMaxWidth)
	cmd := exec.CommandContext(
		renderCtx,
		s.ffmpegPath,
		"-hide_banner",
		"-loglevel", "error",
		"-y",
		"-i", filePath,
		"-vf", scaleFilter,
		"-c:v", "libwebp",
		"-quality", "82",
		"-frames:v", "1",
		"-f", "webp",
		tmpPath,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("media: render webp preview (%s): %w", strings.TrimSpace(stderr.String()), err)
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("media: finalize webp preview: %w", err)
	}
	return outPath, nil
}
