package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"hostshare/internal/store"
)

const (
	defaultMaxConcurrent = 2
	defaultIdleTimeout   = 45 * time.Second
	defaultSegDuration   = 4 * time.Second
	hlsStartupTimeout    = 15 * time.Second
)

var safeSegmentPattern = regexp.MustCompile(`^seg_\d{5}\.ts$`)

type sessionKey struct {
	fileID  string
	etag    string
	quality QualityPreset
}

type hlsSession struct {
	key        sessionKey
	dir        string
	cmd        *exec.Cmd
	doneCh     chan struct{}
	lastAccess time.Time
	exited     bool
	exitErr    error
}

// Service manages cached media probing, on-demand HLS sessions, subtitles, and image previews.
type Service struct {
	cacheDir      string
	hlsDir        string
	previewDir    string
	subtitleDir   string
	ffmpegPath    string
	ffprobePath   string
	maxConcurrent int
	idleTimeout   time.Duration
	segDuration   time.Duration
	encoder       VideoEncoder
	store         *store.Store

	mu       sync.Mutex
	sessions map[sessionKey]*hlsSession
	closed   bool
	stopCh   chan struct{}
	wg       sync.WaitGroup
}

// NewService creates a media pipeline service rooted under cfg.CacheDir.
func NewService(cfg Config) (*Service, error) {
	ffmpegPath := strings.TrimSpace(cfg.FFmpegPath)
	ffprobePath := strings.TrimSpace(cfg.FFprobePath)
	if ffmpegPath == "" || ffprobePath == "" {
		detectedFFmpeg, detectedFFprobe := DetectFFmpeg(ffmpegPath)
		if ffmpegPath == "" {
			ffmpegPath = detectedFFmpeg
		}
		if ffprobePath == "" {
			ffprobePath = detectedFFprobe
		}
	}

	cacheDir := strings.TrimSpace(cfg.CacheDir)
	if cacheDir == "" {
		cacheDir = filepath.Join(os.TempDir(), "hostshare-media")
	}
	hlsDir := filepath.Join(cacheDir, "hls")
	previewDir := filepath.Join(cacheDir, "previews")
	subtitleDir := filepath.Join(cacheDir, "subtitles")
	for _, dir := range []string{hlsDir, previewDir, subtitleDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("media: create cache dir %q: %w", dir, err)
		}
	}

	maxConc := cfg.MaxConcurrentTranscodes
	if maxConc <= 0 {
		maxConc = defaultMaxConcurrent
	}
	idleTimeout := cfg.SessionIdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = defaultIdleTimeout
	}
	segDur := cfg.SegmentDuration
	if segDur <= 0 {
		segDur = defaultSegDuration
	}
	encoder := cfg.Encoder
	if encoder == nil {
		encoder = Libx264Encoder{}
	}

	s := &Service{
		cacheDir:      cacheDir,
		hlsDir:        hlsDir,
		previewDir:    previewDir,
		subtitleDir:   subtitleDir,
		ffmpegPath:    ffmpegPath,
		ffprobePath:   ffprobePath,
		maxConcurrent: maxConc,
		idleTimeout:   idleTimeout,
		segDuration:   segDur,
		encoder:       encoder,
		store:         cfg.Store,
		sessions:      make(map[sessionKey]*hlsSession),
		stopCh:        make(chan struct{}),
	}

	s.wg.Add(1)
	go s.reapLoop()
	return s, nil
}

// FFmpegAvailable reports whether ffmpeg is available for transcoding, previews, and subtitles.
func (s *Service) FFmpegAvailable() bool {
	return s != nil && s.ffmpegPath != ""
}

// Close terminates all active HLS FFmpeg processes and cleans up temporary HLS directories.
func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.stopCh)
	active := make([]*hlsSession, 0, len(s.sessions))
	for k, sess := range s.sessions {
		active = append(active, sess)
		delete(s.sessions, k)
	}
	s.mu.Unlock()

	s.wg.Wait()
	for _, sess := range active {
		terminateSession(sess)
	}
	_ = os.RemoveAll(s.hlsDir)
	return nil
}

// GetMediaInfo inspects the media item and returns playback tier, qualities, and subtitle tracks.
func (s *Service) GetMediaInfo(ctx context.Context, rec store.FileRecord, filePath, etag string) (MediaInfo, error) {
	ffmpegAvail := s != nil && s.ffmpegPath != ""
	var probe *ProbeResult
	if s != nil {
		if p, err := s.ProbeFile(ctx, rec.ID, etag, filePath); err == nil {
			probe = &p
		}
	}

	mode := ClassifyPlaybackMode(rec.Name, rec.MimeType, probe, ffmpegAvail)
	info := MediaInfo{
		Mode:            mode,
		Qualities:       AvailableQualities(mode, ffmpegAvail),
		Subtitles:       make([]SubtitleTrack, 0),
		FFmpegAvailable: ffmpegAvail,
	}
	if probe != nil {
		info.DurationSeconds = probe.DurationSeconds
		info.Width = probe.Width
		info.Height = probe.Height
		info.VideoCodec = probe.VideoCodec
		info.AudioCodec = probe.AudioCodec
		info.Subtitles = probe.Subtitles
	}
	return info, nil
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

// ActiveSessionCount returns the number of currently tracked HLS sessions.
func (s *Service) ActiveSessionCount() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

func (s *Service) ensureHLSSession(
	ctx context.Context,
	rec store.FileRecord,
	filePath, etag string,
	quality QualityPreset,
) (string, error) {
	key := sessionKey{fileID: rec.ID, etag: etag, quality: quality}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return "", ErrUnavailable
	}
	if existing, ok := s.sessions[key]; ok {
		if !existing.exited || existing.exitErr == nil {
			existing.lastAccess = time.Now()
			dir := existing.dir
			s.mu.Unlock()
			return dir, nil
		}
		delete(s.sessions, key)
		s.mu.Unlock()
		terminateSession(existing)
		s.mu.Lock()
	}

	// Reclaim finished or stale sessions if at concurrency limit.
	if len(s.sessions) >= s.maxConcurrent {
		var evictKey *sessionKey
		var evictSess *hlsSession
		now := time.Now()
		for k, sess := range s.sessions {
			if sess.exited || now.Sub(sess.lastAccess) >= s.idleTimeout {
				kCopy := k
				evictKey = &kCopy
				evictSess = sess
				break
			}
		}
		if evictKey != nil {
			delete(s.sessions, *evictKey)
			s.mu.Unlock()
			terminateSession(evictSess)
		} else {
			s.mu.Unlock()
			return "", ErrBusy
		}
	} else {
		s.mu.Unlock()
	}

	probe, err := s.ProbeFile(ctx, rec.ID, etag, filePath)
	if err != nil {
		probe = ProbeResult{}
	}

	sessDir, err := os.MkdirTemp(s.hlsDir, "sess-*")
	if err != nil {
		return "", fmt.Errorf("media: create hls session dir: %w", err)
	}

	args := BuildHLSArgs(filePath, sessDir, quality, probe, s.encoder, s.segDuration)
	cmd := exec.Command(s.ffmpegPath, args...)
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(sessDir)
		return "", fmt.Errorf("media: start ffmpeg hls: %w", err)
	}

	sess := &hlsSession{
		key:        key,
		dir:        sessDir,
		cmd:        cmd,
		doneCh:     make(chan struct{}),
		lastAccess: time.Now(),
	}

	go func() {
		waitErr := cmd.Wait()
		s.mu.Lock()
		sess.exited = true
		sess.exitErr = waitErr
		s.mu.Unlock()
		close(sess.doneCh)
	}()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		terminateSession(sess)
		return "", ErrUnavailable
	}
	s.sessions[key] = sess
	s.mu.Unlock()

	if err := waitForHLSReady(ctx, sess, &stderrBuf); err != nil {
		s.mu.Lock()
		if cur, ok := s.sessions[key]; ok && cur == sess {
			delete(s.sessions, key)
		}
		s.mu.Unlock()
		terminateSession(sess)
		return "", err
	}
	return sessDir, nil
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

	args := []string{
		"-hide_banner",
		"-loglevel", "error",
		"-y",
		"-i", inputPath,
		"-map", "0:v:0",
	}

	if probe.AudioCodec != "" {
		args = append(args, "-map", "0:a:0?")
	} else {
		args = append(args, "-an")
	}

	// Tier 2 remux when original quality is requested and video is already browser-safe 8-bit H.264.
	vCodec := strings.ToLower(strings.TrimSpace(probe.VideoCodec))
	pixFmt := strings.ToLower(strings.TrimSpace(probe.PixelFormat))
	isH264Safe := vCodec == "h264" && (pixFmt == "" || pixFmt == "yuv420p" || pixFmt == "yuvj420p")

	if quality == QualityOriginal && isH264Safe {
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

func waitForHLSReady(ctx context.Context, sess *hlsSession, stderrBuf *bytes.Buffer) error {
	playlistPath := filepath.Join(sess.dir, "index.m3u8")
	firstSegPath := filepath.Join(sess.dir, "seg_00000.ts")
	deadline := time.NewTimer(hlsStartupTimeout)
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
			if sess.exitErr == nil {
				if _, err := os.Stat(playlistPath); err == nil {
					return nil
				}
			}
			return fmt.Errorf("media: ffmpeg hls exited early (%s): %w", strings.TrimSpace(stderrBuf.String()), sess.exitErr)
		case <-deadline.C:
			return fmt.Errorf("media: timed out waiting for hls playlist")
		case <-ticker.C:
		}
	}
}

func (s *Service) reapLoop() {
	defer s.wg.Done()
	interval := s.idleTimeout / 3
	if interval < time.Second {
		interval = time.Second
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
	var expired []*hlsSession

	s.mu.Lock()
	for k, sess := range s.sessions {
		if now.Sub(sess.lastAccess) >= s.idleTimeout {
			expired = append(expired, sess)
			delete(s.sessions, k)
		}
	}
	s.mu.Unlock()

	for _, sess := range expired {
		terminateSession(sess)
	}
}

func terminateSession(sess *hlsSession) {
	if sess == nil {
		return
	}
	if sess.cmd != nil && sess.cmd.Process != nil {
		select {
		case <-sess.doneCh:
		default:
			_ = sess.cmd.Process.Kill()
			<-sess.doneCh
		}
	}
	if sess.dir != "" {
		_ = os.RemoveAll(sess.dir)
	}
}

func cacheHash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
