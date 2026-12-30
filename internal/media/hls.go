package media

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hostshare/internal/store"
)

var safeSegmentPattern = regexp.MustCompile(`^seg_\d{5}\.ts$`)

type sessionKey struct {
	fileID  string
	etag    string
	quality QualityPreset
}

type hlsSession struct {
	key          sessionKey
	fileName     string
	tier         string
	encoder      string
	usingGPU     bool
	fallbackFrom string
	startedAt    time.Time
	dir          string
	proc         ProcessHandle
	doneCh       chan struct{}
	lastAccess   time.Time
	exited       bool
	exitErr      error
	closing      bool
}

// ResolveHLSFile ensures an active HLS session for (file, quality) and returns the requested
// playlist or segment file path safely.
func (s *Service) ResolveHLSFile(
	ctx context.Context,
	rec store.FileRecord,
	filePath, etag string,
	quality QualityPreset,
	assetName string,
) (string, error) {
	if !s.FFmpegAvailable() {
		return "", ErrUnavailable
	}
	if assetName != "index.m3u8" && !safeSegmentPattern.MatchString(assetName) {
		return "", os.ErrNotExist
	}

	sessDir, err := s.ensureHLSSession(ctx, rec, filePath, etag, quality)
	if err != nil {
		return "", err
	}

	target := filepath.Join(sessDir, assetName)
	if _, err := os.Stat(target); err != nil {
		return "", err
	}
	return target, nil
}

func (s *Service) ensureHLSSession(
	ctx context.Context,
	rec store.FileRecord,
	filePath, etag string,
	quality QualityPreset,
) (string, error) {
	key := sessionKey{fileID: rec.ID, etag: etag, quality: quality}

	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return "", ErrUnavailable
		}
		if existing, ok := s.sessions[key]; ok && !existing.closing {
			if !existing.exited || existing.exitErr == nil {
				existing.lastAccess = time.Now()
				dir := existing.dir
				s.mu.Unlock()
				return dir, nil
			}
			existing.closing = true
			delete(s.sessions, key)
			s.mu.Unlock()
			terminateSession(existing)
			continue
		}

		// Wait if another request is already starting this exact session key.
		if waitCh, inFlight := s.starting[key]; inFlight {
			s.mu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}

		if !s.hasCapacityLocked() {
			evictKey, evictSess := s.findEvictableLocked()
			if evictKey == nil {
				s.mu.Unlock()
				return "", ErrBusy
			}
			evictSess.closing = true
			delete(s.sessions, *evictKey)
			s.mu.Unlock()
			terminateSession(evictSess)
			continue
		}

		startCh := make(chan struct{})
		s.starting[key] = startCh
		s.mu.Unlock()

		dir, err := s.launchHLSSession(ctx, key, rec, filePath, etag, quality)

		s.mu.Lock()
		delete(s.starting, key)
		close(startCh)
		s.mu.Unlock()
		return dir, err
	}
}

func (s *Service) hasCapacityLocked() bool {
	active := 0
	for _, sess := range s.sessions {
		if !sess.closing {
			active++
		}
	}
	return active+len(s.starting) < s.maxConcurrent
}

func (s *Service) findEvictableLocked() (*sessionKey, *hlsSession) {
	now := time.Now()
	for k, sess := range s.sessions {
		if sess.closing {
			continue
		}
		if sess.exited || now.Sub(sess.lastAccess) >= s.idleTimeout {
			kCopy := k
			return &kCopy, sess
		}
	}
	return nil, nil
}

func (s *Service) launchHLSSession(
	ctx context.Context,
	key sessionKey,
	rec store.FileRecord,
	filePath, etag string,
	quality QualityPreset,
) (string, error) {
	probe, err := s.ProbeFile(ctx, rec.ID, etag, filePath)
	if err != nil {
		probe = ProbeResult{}
	}

	remux := IsRemuxEligible(quality, probe)
	var encoder VideoEncoder
	if !remux {
		encoder = s.resolveTier3Encoder(ctx)
	}

	sess, stderrTail, err := s.startHLSAttempt(ctx, key, rec, filePath, quality, probe, remux, encoder, "")
	if err != nil && !remux && encoder != nil && encoder.IsHardware() && ctx.Err() == nil {
		// Transparent per-stream CPU fallback: failed temp dir & process are already cleaned up.
		log.Printf(
			"media: hardware encoder %s failed before segment 0 for %q (%s); falling back to libx264: %v",
			encoder.Name(), rec.Name, stderrTail, err,
		)
		sess, _, err = s.startHLSAttempt(ctx, key, rec, filePath, quality, probe, false, Libx264Encoder{}, encoder.Name())
	}
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		terminateSession(sess)
		return "", ErrUnavailable
	}
	s.sessions[key] = sess
	s.mu.Unlock()
	return sess.dir, nil
}

func (s *Service) startHLSAttempt(
	ctx context.Context,
	key sessionKey,
	rec store.FileRecord,
	filePath string,
	quality QualityPreset,
	probe ProbeResult,
	remux bool,
	encoder VideoEncoder,
	fallbackFrom string,
) (*hlsSession, string, error) {
	sessDir, err := os.MkdirTemp(s.hlsDir, "sess-*")
	if err != nil {
		return nil, "", fmt.Errorf("media: create hls session dir: %w", err)
	}

	args := BuildHLSArgs(filePath, sessDir, quality, probe, encoder, s.segDuration)
	stderrBuf := &lockedBuffer{}
	proc, err := s.launcher.Start(s.ffmpegPath, args, stderrBuf)
	if err != nil {
		removeDirWithRetry(sessDir)
		return nil, stderrBuf.Tail(320), fmt.Errorf("media: start ffmpeg hls: %w", err)
	}

	tier := "transcode"
	encName := "libx264"
	usingGPU := false
	if remux {
		tier = "remux"
		encName = "copy"
	} else if encoder != nil {
		encName = encoder.Name()
		usingGPU = encoder.IsHardware()
	}

	now := time.Now()
	sess := &hlsSession{
		key:          key,
		fileName:     rec.Name,
		tier:         tier,
		encoder:      encName,
		usingGPU:     usingGPU,
		fallbackFrom: fallbackFrom,
		startedAt:    now,
		dir:          sessDir,
		proc:         proc,
		doneCh:       make(chan struct{}),
		lastAccess:   now,
	}

	go func() {
		waitErr := proc.Wait()
		s.mu.Lock()
		sess.exited = true
		sess.exitErr = waitErr
		s.mu.Unlock()
		close(sess.doneCh)
	}()

	if err := s.waitForHLSReady(ctx, sess, stderrBuf); err != nil {
		terminateSession(sess)
		return nil, stderrBuf.Tail(320), err
	}
	return sess, "", nil
}

// BuildHLSArgs constructs FFmpeg arguments for Tier 2 remux or Tier 3 transcode HLS output.
func BuildHLSArgs(
	inputPath, outDir string,
	quality QualityPreset,
	probe ProbeResult,
	encoder VideoEncoder,
	segDuration time.Duration,
) []string {
	if encoder == nil {
		encoder = Libx264Encoder{}
	}
	segSec := int(segDuration.Seconds())
	if segSec <= 0 {
		segSec = 4
	}

	remux := IsRemuxEligible(quality, probe)
	args := []string{
		"-hide_banner",
		"-loglevel", "error",
		"-y",
	}
	if !remux {
		if preArgs := encoder.PreInputArgs(); len(preArgs) > 0 {
			args = append(args, preArgs...)
		}
	}

	args = append(args, "-i", inputPath, "-map", "0:v:0")
	if probe.AudioCodec != "" {
		args = append(args, "-map", "0:a:0?")
	} else {
		args = append(args, "-an")
	}

	if remux {
		args = append(args, "-c:v", "copy")
	} else {
		args = append(args, encoder.BuildVideoArgs(quality, probe)...)
	}

	if probe.AudioCodec != "" {
		aCodec := strings.ToLower(strings.TrimSpace(probe.AudioCodec))
		if aCodec == "aac" && probe.AudioChannels > 0 && probe.AudioChannels <= 2 {
			args = append(args, "-c:a", "copy")
		} else {
			args = append(args, "-c:a", "aac", "-ac", "2", "-b:a", "128k")
		}
	}

	args = append(args,
		"-sn",
		"-f", "hls",
		"-hls_time", strconv.Itoa(segSec),
		"-hls_list_size", "0",
		"-hls_playlist_type", "event",
		"-hls_segment_filename", filepath.Join(outDir, "seg_%05d.ts"),
		filepath.Join(outDir, "index.m3u8"),
	)
	return args
}

// IsRemuxEligible reports whether an HLS session can copy the video stream untouched (Tier 2).
func IsRemuxEligible(quality QualityPreset, probe ProbeResult) bool {
	if quality != QualityOriginal {
		return false
	}
	vCodec := strings.ToLower(strings.TrimSpace(probe.VideoCodec))
	pixFmt := strings.ToLower(strings.TrimSpace(probe.PixelFormat))
	return vCodec == "h264" && (pixFmt == "" || pixFmt == "yuv420p" || pixFmt == "yuvj420p")
}

func (s *Service) waitForHLSReady(ctx context.Context, sess *hlsSession, stderrBuf *lockedBuffer) error {
	playlistPath := filepath.Join(sess.dir, "index.m3u8")
	firstSegPath := filepath.Join(sess.dir, "seg_00000.ts")
	deadline := time.NewTimer(s.startupTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()

	for {
		if data, err := os.ReadFile(playlistPath); err == nil {
			content := string(data)
			if strings.Contains(content, "seg_00000.ts") || strings.Contains(content, "#EXT-X-ENDLIST") {
				if info, segErr := os.Stat(firstSegPath); segErr == nil && info.Size() > 0 {
					return nil
				}
				if strings.Contains(content, "#EXT-X-ENDLIST") {
					return nil
				}
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-sess.doneCh:
			s.mu.Lock()
			exitErr := sess.exitErr
			s.mu.Unlock()
			if exitErr == nil {
				if _, err := os.Stat(playlistPath); err == nil {
					return nil
				}
			}
			return fmt.Errorf("media: ffmpeg hls exited early (%s): %w", stderrBuf.Tail(320), exitErr)
		case <-deadline.C:
			return fmt.Errorf("media: timed out waiting for hls playlist (%s)", stderrBuf.Tail(320))
		case <-ticker.C:
		}
	}
}

func (s *Service) reapLoop() {
	defer s.wg.Done()
	interval := s.idleTimeout / 3
	if interval < 100*time.Millisecond {
		interval = 100 * time.Millisecond
	}
	if interval > 15*time.Second {
		interval = 15 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.reapIdleSessions()
		}
	}
}

func (s *Service) reapIdleSessions() {
	now := time.Now()
	type expiredEntry struct {
		key  sessionKey
		sess *hlsSession
	}
	var expired []expiredEntry

	s.mu.Lock()
	for k, sess := range s.sessions {
		if !sess.closing && now.Sub(sess.lastAccess) >= s.idleTimeout {
			sess.closing = true
			expired = append(expired, expiredEntry{key: k, sess: sess})
		}
	}
	s.mu.Unlock()

	for _, entry := range expired {
		terminateSession(entry.sess)
		s.mu.Lock()
		if cur, ok := s.sessions[entry.key]; ok && cur == entry.sess {
			delete(s.sessions, entry.key)
		}
		s.mu.Unlock()
	}
}

func terminateSession(sess *hlsSession) {
	if sess == nil {
		return
	}
	if sess.proc != nil {
		select {
		case <-sess.doneCh:
		default:
			_ = sess.proc.Kill()
			<-sess.doneCh
		}
	}
	removeDirWithRetry(sess.dir)
}
