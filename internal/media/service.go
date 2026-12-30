package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"hostshare/internal/media/hwaccel"
	"hostshare/internal/store"
)

const (
	defaultMaxConcurrent = 2
	defaultIdleTimeout   = 45 * time.Second
	defaultSegDuration   = 4 * time.Second
	hlsStartupTimeout    = 15 * time.Second
)

// Service manages cached media probing, on-demand HLS sessions, hardware acceleration,
// subtitle extraction, and WebP image previews.
type Service struct {
	cacheDir       string
	hlsDir         string
	previewDir     string
	subtitleDir    string
	ffmpegPath     string
	ffprobePath    string
	maxConcurrent  int
	idleTimeout    time.Duration
	segDuration    time.Duration
	startupTimeout time.Duration
	vaapiDevice    string
	fixedEncoder   VideoEncoder
	prober         *hwaccel.Prober
	launcher       ProcessLauncher
	store          *store.Store

	probeCtx    context.Context
	probeCancel context.CancelFunc

	mu       sync.Mutex
	hwMode   hwaccel.Mode
	sessions map[sessionKey]*hlsSession
	starting map[sessionKey]chan struct{}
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
	startupTimeout := cfg.StartupTimeout
	if startupTimeout <= 0 {
		startupTimeout = hlsStartupTimeout
	}
	vaapiDevice := strings.TrimSpace(cfg.VAAPIDevice)
	if vaapiDevice == "" {
		vaapiDevice = hwaccel.DefaultVAAPIDevice
	}
	hwMode, ok := hwaccel.ParseMode(string(cfg.HWAccelMode))
	if !ok {
		hwMode = hwaccel.ModeAuto
	}
	launcher := cfg.ProcessLauncher
	if launcher == nil {
		launcher = execProcessLauncher{}
	}
	prober := cfg.Prober
	if prober == nil {
		prober = hwaccel.NewProber(hwaccel.ProberConfig{
			FFmpegPath:  ffmpegPath,
			VAAPIDevice: vaapiDevice,
		})
	}

	probeCtx, probeCancel := context.WithCancel(context.Background())

	s := &Service{
		cacheDir:       cacheDir,
		hlsDir:         hlsDir,
		previewDir:     previewDir,
		subtitleDir:    subtitleDir,
		ffmpegPath:     ffmpegPath,
		ffprobePath:    ffprobePath,
		maxConcurrent:  maxConc,
		idleTimeout:    idleTimeout,
		segDuration:    segDur,
		startupTimeout: startupTimeout,
		vaapiDevice:    vaapiDevice,
		fixedEncoder:   cfg.Encoder,
		prober:         prober,
		launcher:       launcher,
		store:          cfg.Store,
		probeCtx:       probeCtx,
		probeCancel:    probeCancel,
		hwMode:         hwMode,
		sessions:       make(map[sessionKey]*hlsSession),
		starting:       make(map[sessionKey]chan struct{}),
		stopCh:         make(chan struct{}),
	}

	if !cfg.DisableStartupProbe {
		s.prober.ProbeAsync(probeCtx)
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
	s.probeCancel()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.stopCh)
	active := make([]*hlsSession, 0, len(s.sessions))
	for k, sess := range s.sessions {
		sess.closing = true
		active = append(active, sess)
		delete(s.sessions, k)
	}
	s.mu.Unlock()

	s.wg.Wait()
	for _, sess := range active {
		terminateSession(sess)
	}
	removeDirWithRetry(s.hlsDir)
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

// HWAccelMode returns the currently active hardware acceleration mode preference.
func (s *Service) HWAccelMode() hwaccel.Mode {
	if s == nil {
		return hwaccel.ModeAuto
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hwMode
}

// SetHWAccelMode updates the live hardware acceleration preference for new Tier 3 transcodes.
func (s *Service) SetHWAccelMode(mode hwaccel.Mode) error {
	parsed, ok := hwaccel.ParseMode(string(mode))
	if !ok {
		return fmt.Errorf("%w: %q", ErrInvalidHWAccel, mode)
	}
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.hwMode = parsed
	s.mu.Unlock()
	return nil
}

// ReprobeHardware triggers a fresh synchronous hardware encoder probe and returns updated status.
func (s *Service) ReprobeHardware(ctx context.Context) TranscodeStatus {
	if s == nil {
		return TranscodeStatus{
			Mode:             hwaccel.ModeAuto,
			EffectiveEncoder: hwaccel.EncoderLibx264,
			ActiveSessions:   []ActiveSessionInfo{},
		}
	}
	s.prober.Probe(ctx)
	return s.TranscodeStatus()
}

// TranscodeStatus returns detected hardware encoders, selected mode, and active HLS stream telemetry.
func (s *Service) TranscodeStatus() TranscodeStatus {
	if s == nil {
		return TranscodeStatus{
			Mode:             hwaccel.ModeAuto,
			EffectiveEncoder: hwaccel.EncoderLibx264,
			ActiveSessions:   []ActiveSessionInfo{},
		}
	}

	s.mu.Lock()
	mode := s.hwMode
	sessions := make([]ActiveSessionInfo, 0, len(s.sessions))
	for _, sess := range s.sessions {
		if sess.closing {
			continue
		}
		sessions = append(sessions, ActiveSessionInfo{
			FileID:       sess.key.fileID,
			FileName:     sess.fileName,
			Quality:      sess.key.quality,
			Tier:         sess.tier,
			Encoder:      sess.encoder,
			UsingGPU:     sess.usingGPU,
			FallbackFrom: sess.fallbackFrom,
			StartedAt:    sess.startedAt.UTC().Format(time.RFC3339),
		})
	}
	s.mu.Unlock()

	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].StartedAt != sessions[j].StartedAt {
			return sessions[i].StartedAt > sessions[j].StartedAt
		}
		return sessions[i].FileName < sessions[j].FileName
	})

	report := s.prober.Report()
	effective := s.prober.ResolveEncoder(mode)
	if s.fixedEncoder != nil {
		effective = hwaccel.EncoderID(s.fixedEncoder.Name())
	}

	return TranscodeStatus{
		Mode:             mode,
		EffectiveEncoder: effective,
		UsingGPUDefault:  hwaccel.IsHardwareEncoder(effective),
		Probe:            report,
		ActiveSessions:   sessions,
	}
}

func (s *Service) resolveTier3Encoder(ctx context.Context) VideoEncoder {
	if s.fixedEncoder != nil {
		return s.fixedEncoder
	}
	waitCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	s.prober.WaitInitialProbe(waitCtx)
	cancel()

	s.mu.Lock()
	mode := s.hwMode
	s.mu.Unlock()

	encID := s.prober.ResolveEncoder(mode)
	return EncoderForID(encID, s.vaapiDevice)
}

// ActiveSessionCount returns the number of currently tracked active HLS sessions.
func (s *Service) ActiveSessionCount() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

func cacheHash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
