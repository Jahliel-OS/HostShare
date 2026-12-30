package media

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hostshare/internal/store"
)

const subtitleTimeout = 20 * time.Second

// GetSubtitleVTT extracts an embedded text subtitle track as WebVTT and caches it on disk.
func (s *Service) GetSubtitleVTT(
	ctx context.Context,
	rec store.FileRecord,
	filePath, etag string,
	trackIndex int,
) (string, error) {
	if !s.FFmpegAvailable() {
		return "", ErrUnavailable
	}
	if trackIndex < 0 {
		return "", ErrSubtitleNotFound
	}

	probe, err := s.ProbeFile(ctx, rec.ID, etag, filePath)
	if err != nil {
		return "", err
	}

	found := false
	for _, sub := range probe.Subtitles {
		if sub.Index == trackIndex {
			found = true
			break
		}
	}
	if !found {
		return "", ErrSubtitleNotFound
	}

	outPath := filepath.Join(
		s.subtitleDir,
		cacheHash(rec.ID, etag, strconv.Itoa(trackIndex))+".vtt",
	)
	if info, err := os.Stat(outPath); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		return outPath, nil
	}

	tmpPath := outPath + ".tmp"
	extractCtx, cancel := context.WithTimeout(ctx, subtitleTimeout)
	defer cancel()

	cmd := exec.CommandContext(
		extractCtx,
		s.ffmpegPath,
		"-hide_banner",
		"-loglevel", "error",
		"-y",
		"-i", filePath,
		"-map", fmt.Sprintf("0:s:%d", trackIndex),
		"-f", "webvtt",
		tmpPath,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("media: extract subtitle %d (%s): %w", trackIndex, strings.TrimSpace(stderr.String()), err)
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("media: finalize subtitle %d: %w", trackIndex, err)
	}
	return outPath, nil
}
