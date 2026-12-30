package media

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"hostshare/internal/media/hwaccel"
	"hostshare/internal/store"
)

var (
	// ErrUnavailable indicates FFmpeg/FFprobe is missing or cannot process the file.
	ErrUnavailable = errors.New("media: service unavailable")
	// ErrInvalidQuality indicates an unsupported quality preset was requested.
	ErrInvalidQuality = errors.New("media: invalid quality preset")
	// ErrInvalidHWAccel indicates an unsupported transcode_hwaccel mode was requested.
	ErrInvalidHWAccel = errors.New("media: invalid hardware acceleration mode")
	// ErrSubtitleNotFound indicates the requested subtitle track index does not exist.
	ErrSubtitleNotFound = errors.New("media: subtitle track not found")
	// ErrBusy indicates the maximum concurrent transcode limit has been reached.
	ErrBusy = errors.New("media: transcode capacity reached")
)

// PlaybackMode classifies how the client should play a video file.
type PlaybackMode string

const (
	ModeDirect    PlaybackMode = "direct"
	ModeRemux     PlaybackMode = "remux"
	ModeTranscode PlaybackMode = "transcode"
	ModeDownload  PlaybackMode = "download"
)

// QualityPreset selects the HLS output resolution / data-saver tier.
type QualityPreset string

const (
	QualityOriginal QualityPreset = "original"
	Quality720p     QualityPreset = "720p"
	Quality480p     QualityPreset = "480p"
)

// ParseQualityPreset validates and normalizes a quality preset string.
func ParseQualityPreset(raw string) (QualityPreset, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "original", "auto":
		return QualityOriginal, true
	case "720p":
		return Quality720p, true
	case "480p":
		return Quality480p, true
	default:
		return "", false
	}
}

// SubtitleTrack describes an embedded text subtitle stream in a media file.
type SubtitleTrack struct {
	Index       int    `json:"index"`
	StreamIndex int    `json:"stream_index"`
	Language    string `json:"language,omitempty"`
	Title       string `json:"title,omitempty"`
	Codec       string `json:"codec"`
}

// ProbeResult holds normalized ffprobe metadata for a media file.
type ProbeResult struct {
	DurationSeconds float64         `json:"duration_seconds"`
	Width           int             `json:"width"`
	Height          int             `json:"height"`
	VideoCodec      string          `json:"video_codec"`
	VideoProfile    string          `json:"video_profile,omitempty"`
	VideoLevel      int             `json:"video_level,omitempty"`
	PixelFormat     string          `json:"pixel_format,omitempty"`
	AudioCodec      string          `json:"audio_codec,omitempty"`
	AudioChannels   int             `json:"audio_channels,omitempty"`
	Subtitles       []SubtitleTrack `json:"subtitles"`
}

// MediaInfo is returned by GET /api/v1/files/{id}/media-info.
type MediaInfo struct {
	Mode            PlaybackMode    `json:"mode"`
	DurationSeconds float64         `json:"duration_seconds"`
	Qualities       []QualityPreset `json:"qualities"`
	Subtitles       []SubtitleTrack `json:"subtitles"`
	Width           int             `json:"width,omitempty"`
	Height          int             `json:"height,omitempty"`
	VideoCodec      string          `json:"video_codec,omitempty"`
	AudioCodec      string          `json:"audio_codec,omitempty"`
	FFmpegAvailable bool            `json:"ffmpeg_available"`
}

// ActiveSessionInfo describes a currently running HLS remux or transcode session for Host telemetry.
type ActiveSessionInfo struct {
	FileID       string        `json:"file_id"`
	FileName     string        `json:"file_name"`
	Quality      QualityPreset `json:"quality"`
	Tier         string        `json:"tier"`
	Encoder      string        `json:"encoder"`
	UsingGPU     bool          `json:"using_gpu"`
	FallbackFrom string        `json:"fallback_from,omitempty"`
	StartedAt    string        `json:"started_at"`
}

// TranscodeStatus summarizes Host hardware acceleration capabilities, preference, and live streams.
type TranscodeStatus struct {
	Mode             hwaccel.Mode        `json:"mode"`
	EffectiveEncoder hwaccel.EncoderID   `json:"effective_encoder"`
	UsingGPUDefault  bool                `json:"using_gpu_default"`
	Probe            hwaccel.ProbeReport `json:"probe"`
	ActiveSessions   []ActiveSessionInfo `json:"active_sessions"`
}

// Config configures the media probe, HLS transcoder, subtitle, and preview service.
type Config struct {
	CacheDir                string
	FFmpegPath              string
	FFprobePath             string
	MaxConcurrentTranscodes int
	SessionIdleTimeout      time.Duration
	SegmentDuration         time.Duration
	StartupTimeout          time.Duration
	HWAccelMode             hwaccel.Mode
	VAAPIDevice             string
	Prober                  *hwaccel.Prober
	DisableStartupProbe     bool
	Encoder                 VideoEncoder
	ProcessLauncher         ProcessLauncher
	Store                   *store.Store
}

// DetectFFmpeg locates ffmpeg and ffprobe binaries from config or PATH.
func DetectFFmpeg(configuredFFmpeg string) (string, string) {
	var ffmpegPath string
	trimmed := strings.TrimSpace(configuredFFmpeg)
	if trimmed != "" {
		if info, err := os.Stat(trimmed); err == nil && !info.IsDir() {
			ffmpegPath = trimmed
		} else if found, err := exec.LookPath(trimmed); err == nil {
			ffmpegPath = found
		}
	}
	if ffmpegPath == "" {
		if found, err := exec.LookPath("ffmpeg"); err == nil {
			ffmpegPath = found
		}
	}

	var ffprobePath string
	if ffmpegPath != "" {
		probeName := "ffprobe"
		if runtime.GOOS == "windows" {
			probeName = "ffprobe.exe"
		}
		sibling := filepath.Join(filepath.Dir(ffmpegPath), probeName)
		if info, err := os.Stat(sibling); err == nil && !info.IsDir() {
			ffprobePath = sibling
		}
	}
	if ffprobePath == "" {
		if found, err := exec.LookPath("ffprobe"); err == nil {
			ffprobePath = found
		}
	}
	return ffmpegPath, ffprobePath
}
