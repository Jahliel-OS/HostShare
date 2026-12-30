package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hostshare/internal/store"
)

const ffprobeTimeout = 10 * time.Second

type ffprobeOutput struct {
	Streams []ffprobeStream `json:"streams"`
	Format  ffprobeFormat   `json:"format"`
}

type ffprobeStream struct {
	Index       int               `json:"index"`
	CodecType   string            `json:"codec_type"`
	CodecName   string            `json:"codec_name"`
	Profile     string            `json:"profile"`
	Level       int               `json:"level"`
	PixFmt      string            `json:"pix_fmt"`
	Width       int               `json:"width"`
	Height      int               `json:"height"`
	Channels    int               `json:"channels"`
	Tags        map[string]string `json:"tags"`
	Disposition map[string]int    `json:"disposition"`
}

type ffprobeFormat struct {
	Duration string `json:"duration"`
}

var browserNativeVideoExts = map[string]bool{
	".mp4":  true,
	".m4v":  true,
	".webm": true,
	".ogv":  true,
	".mov":  true,
}

var browserNativeVideoMimes = map[string]bool{
	"video/mp4":       true,
	"video/webm":      true,
	"video/ogg":       true,
	"video/quicktime": true,
}

var textSubtitleCodecs = map[string]bool{
	"subrip":   true,
	"srt":      true,
	"ass":      true,
	"ssa":      true,
	"webvtt":   true,
	"mov_text": true,
	"text":     true,
}

// ClassifyPlaybackMode determines Tier 1 (direct), Tier 2 (remux), Tier 3 (transcode),
// or download fallback based on container, codecs, and FFmpeg availability.
func ClassifyPlaybackMode(fileName, mimeType string, probe *ProbeResult, ffmpegAvailable bool) PlaybackMode {
	ext := strings.ToLower(filepath.Ext(fileName))
	mime := strings.ToLower(strings.TrimSpace(mimeType))
	nativeContainer := browserNativeVideoExts[ext] || browserNativeVideoMimes[mime]

	if !ffmpegAvailable {
		if nativeContainer {
			return ModeDirect
		}
		return ModeDownload
	}
	if probe == nil {
		if nativeContainer {
			return ModeDirect
		}
		return ModeTranscode
	}

	vCodec := strings.ToLower(strings.TrimSpace(probe.VideoCodec))
	pixFmt := strings.ToLower(strings.TrimSpace(probe.PixelFormat))
	aCodec := strings.ToLower(strings.TrimSpace(probe.AudioCodec))

	is8Bit420 := pixFmt == "" || pixFmt == "yuv420p" || pixFmt == "yuvj420p"
	isH264Safe := vCodec == "h264" && is8Bit420
	isWebDirectVideo := isH264Safe || (nativeContainer && is8Bit420 && (vCodec == "vp8" || vCodec == "vp9" || vCodec == "av1" || vCodec == "theora"))
	isAudioDirectSafe := (aCodec == "" || aCodec == "aac" || aCodec == "mp3" || aCodec == "opus" || aCodec == "vorbis") && probe.AudioChannels <= 2

	if nativeContainer && isWebDirectVideo && isAudioDirectSafe {
		return ModeDirect
	}
	if isH264Safe {
		return ModeRemux
	}
	return ModeTranscode
}

// AvailableQualities returns the quality presets offered for a given playback mode.
func AvailableQualities(mode PlaybackMode, ffmpegAvailable bool) []QualityPreset {
	if mode == ModeDownload {
		return []QualityPreset{}
	}
	if !ffmpegAvailable {
		return []QualityPreset{QualityOriginal}
	}
	return []QualityPreset{QualityOriginal, Quality720p, Quality480p}
}

// ProbeFile returns cached or freshly-probed metadata for a media item.
func (s *Service) ProbeFile(ctx context.Context, fileID, etag, filePath string) (ProbeResult, error) {
	if s.store != nil && fileID != "" && etag != "" {
		cached, err := s.store.GetMediaProbe(ctx, fileID, etag)
		if err == nil {
			var subs []SubtitleTrack
			if cached.SubtitlesJSON != "" {
				_ = json.Unmarshal([]byte(cached.SubtitlesJSON), &subs)
			}
			if subs == nil {
				subs = []SubtitleTrack{}
			}
			return ProbeResult{
				DurationSeconds: cached.DurationSeconds,
				Width:           cached.Width,
				Height:          cached.Height,
				VideoCodec:      cached.VideoCodec,
				VideoProfile:    cached.VideoProfile,
				VideoLevel:      cached.VideoLevel,
				PixelFormat:     cached.PixelFormat,
				AudioCodec:      cached.AudioCodec,
				AudioChannels:   cached.AudioChannels,
				Subtitles:       subs,
			}, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return ProbeResult{}, err
		}
	}

	if s.ffprobePath == "" {
		return ProbeResult{Subtitles: []SubtitleTrack{}}, ErrUnavailable
	}

	res, err := runFFprobe(ctx, s.ffprobePath, filePath)
	if err != nil {
		return ProbeResult{}, err
	}

	if s.store != nil && fileID != "" && etag != "" {
		subsBytes, _ := json.Marshal(res.Subtitles)
		_ = s.store.UpsertMediaProbe(ctx, store.MediaProbeRecord{
			FileID:          fileID,
			ETag:            etag,
			DurationSeconds: res.DurationSeconds,
			Width:           res.Width,
			Height:          res.Height,
			VideoCodec:      res.VideoCodec,
			VideoProfile:    res.VideoProfile,
			VideoLevel:      res.VideoLevel,
			PixelFormat:     res.PixelFormat,
			AudioCodec:      res.AudioCodec,
			AudioChannels:   res.AudioChannels,
			SubtitlesJSON:   string(subsBytes),
		})
	}
	return res, nil
}

func runFFprobe(ctx context.Context, ffprobePath, filePath string) (ProbeResult, error) {
	probeCtx, cancel := context.WithTimeout(ctx, ffprobeTimeout)
	defer cancel()

	cmd := exec.CommandContext(
		probeCtx,
		ffprobePath,
		"-v", "error",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		filePath,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return ProbeResult{}, fmt.Errorf("media: ffprobe failed (%s): %w", strings.TrimSpace(stderr.String()), err)
	}

	return ParseFFprobeJSON(stdout.Bytes())
}

// ParseFFprobeJSON parses raw ffprobe JSON output into a normalized ProbeResult.
func ParseFFprobeJSON(raw []byte) (ProbeResult, error) {
	var parsed ffprobeOutput
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return ProbeResult{}, fmt.Errorf("media: parse ffprobe json: %w", err)
	}

	res := ProbeResult{
		Subtitles: make([]SubtitleTrack, 0),
	}
	if parsed.Format.Duration != "" {
		if d, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64); err == nil && d > 0 {
			res.DurationSeconds = d
		}
	}

	subIdx := 0
	for _, st := range parsed.Streams {
		switch st.CodecType {
		case "video":
			// Skip attached album art / cover images.
			if st.Disposition["attached_pic"] == 1 {
				continue
			}
			if res.VideoCodec == "" {
				res.VideoCodec = strings.ToLower(strings.TrimSpace(st.CodecName))
				res.VideoProfile = strings.TrimSpace(st.Profile)
				res.VideoLevel = st.Level
				res.PixelFormat = strings.ToLower(strings.TrimSpace(st.PixFmt))
				res.Width = st.Width
				res.Height = st.Height
			}
		case "audio":
			if res.AudioCodec == "" {
				res.AudioCodec = strings.ToLower(strings.TrimSpace(st.CodecName))
				res.AudioChannels = st.Channels
			}
		case "subtitle":
			codec := strings.ToLower(strings.TrimSpace(st.CodecName))
			if textSubtitleCodecs[codec] {
				res.Subtitles = append(res.Subtitles, SubtitleTrack{
					Index:       subIdx,
					StreamIndex: st.Index,
					Language:    strings.TrimSpace(st.Tags["language"]),
					Title:       strings.TrimSpace(st.Tags["title"]),
					Codec:       codec,
				})
			}
			subIdx++
		}
	}
	return res, nil
}
