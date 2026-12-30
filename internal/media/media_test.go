package media_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"hostshare/internal/media"
	"hostshare/internal/store"
)

func TestClassifyPlaybackMode(t *testing.T) {
	cases := []struct {
		name      string
		fileName  string
		mimeType  string
		probe     *media.ProbeResult
		hasFFmpeg bool
		want      media.PlaybackMode
	}{
		{
			name:     "H264 AAC MP4 is direct play",
			fileName: "movie.mp4",
			mimeType: "video/mp4",
			probe: &media.ProbeResult{
				VideoCodec:    "h264",
				PixelFormat:   "yuv420p",
				AudioCodec:    "aac",
				AudioChannels: 2,
			},
			hasFFmpeg: true,
			want:      media.ModeDirect,
		},
		{
			name:     "H264 AC3 MKV is tier 2 remux",
			fileName: "episode.mkv",
			mimeType: "video/x-matroska",
			probe: &media.ProbeResult{
				VideoCodec:    "h264",
				PixelFormat:   "yuv420p",
				AudioCodec:    "ac3",
				AudioChannels: 6,
			},
			hasFFmpeg: true,
			want:      media.ModeRemux,
		},
		{
			name:     "H264 AAC MOV is tier 2 remux",
			fileName: "camera.mov",
			mimeType: "video/quicktime",
			probe: &media.ProbeResult{
				VideoCodec:    "h264",
				PixelFormat:   "yuv420p",
				AudioCodec:    "aac",
				AudioChannels: 2,
			},
			hasFFmpeg: true,
			want:      media.ModeRemux,
		},
		{
			name:     "10-bit H264 MKV is tier 3 transcode",
			fileName: "anime.mkv",
			mimeType: "video/x-matroska",
			probe: &media.ProbeResult{
				VideoCodec:    "h264",
				PixelFormat:   "yuv420p10le",
				AudioCodec:    "aac",
				AudioChannels: 2,
			},
			hasFFmpeg: true,
			want:      media.ModeTranscode,
		},
		{
			name:      "Missing FFmpeg degrades MP4 to direct",
			fileName:  "movie.mp4",
			mimeType:  "video/mp4",
			probe:     nil,
			hasFFmpeg: false,
			want:      media.ModeDirect,
		},
		{
			name:      "Missing FFmpeg degrades MKV to download",
			fileName:  "episode.mkv",
			mimeType:  "video/x-matroska",
			probe:     nil,
			hasFFmpeg: false,
			want:      media.ModeDownload,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := media.ClassifyPlaybackMode(tc.fileName, tc.mimeType, tc.probe, tc.hasFFmpeg)
			if got != tc.want {
				t.Fatalf("ClassifyPlaybackMode() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBuildHLSArgs(t *testing.T) {
	remuxArgs := media.BuildHLSArgs(
		"in.mkv",
		"out",
		media.QualityOriginal,
		media.ProbeResult{VideoCodec: "h264", PixelFormat: "yuv420p", AudioCodec: "ac3", AudioChannels: 6},
		media.Libx264Encoder{},
		4*time.Second,
	)
	if !containsPair(remuxArgs, "-c:v", "copy") {
		t.Fatalf("expected Tier 2 remux -c:v copy, got %v", remuxArgs)
	}
	if !containsPair(remuxArgs, "-c:a", "aac") {
		t.Fatalf("expected stereo AAC audio transcode, got %v", remuxArgs)
	}

	transcodeArgs := media.BuildHLSArgs(
		"in.mkv",
		"out",
		media.Quality720p,
		media.ProbeResult{VideoCodec: "h264", PixelFormat: "yuv420p10le", AudioCodec: "aac", AudioChannels: 2},
		media.Libx264Encoder{},
		4*time.Second,
	)
	if !containsPair(transcodeArgs, "-c:v", "libx264") {
		t.Fatalf("expected Tier 3 libx264 transcode, got %v", transcodeArgs)
	}
	if !containsPair(transcodeArgs, "-pix_fmt", "yuv420p") {
		t.Fatalf("expected 8-bit yuv420p pixel format, got %v", transcodeArgs)
	}
	if !containsPair(transcodeArgs, "-maxrate", "3000k") {
		t.Fatalf("expected 720p maxrate cap, got %v", transcodeArgs)
	}
}

func TestHLSSessionIdleCleanupAndPreviewWithFFmpeg(t *testing.T) {
	ffmpegPath, ffprobePath := media.DetectFFmpeg("")
	if ffmpegPath == "" || ffprobePath == "" {
		t.Skip("ffmpeg/ffprobe not installed; skipping live transcode integration test")
	}

	tmp := t.TempDir()
	mkvPath := filepath.Join(tmp, "sample.mkv")
	bmpPath := filepath.Join(tmp, "sample.bmp")

	// Synthesize a 2s 10-bit H.264 MKV and a BMP image via ffmpeg.
	mkCmd := exec.Command(
		ffmpegPath, "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24:duration=2",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p10le",
		"-c:a", "ac3",
		mkvPath,
	)
	if out, err := mkCmd.CombinedOutput(); err != nil {
		t.Fatalf("synthesize mkv: %v (%s)", err, string(out))
	}

	bmpCmd := exec.Command(
		ffmpegPath, "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=640x480:rate=1",
		"-frames:v", "1",
		bmpPath,
	)
	if out, err := bmpCmd.CombinedOutput(); err != nil {
		t.Fatalf("synthesize bmp: %v (%s)", err, string(out))
	}

	cacheDir := filepath.Join(tmp, "cache")
	svc, err := media.NewService(media.Config{
		CacheDir:                cacheDir,
		FFmpegPath:              ffmpegPath,
		FFprobePath:             ffprobePath,
		MaxConcurrentTranscodes: 2,
		SessionIdleTimeout:      250 * time.Millisecond,
		SegmentDuration:         1 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close()

	ctx := context.Background()
	videoRec := store.FileRecord{
		ID:        "22222222-2222-2222-2222-222222222222",
		Name:      "sample.mkv",
		MimeType:  "video/x-matroska",
		MediaType: "video",
	}
	info, err := svc.GetMediaInfo(ctx, videoRec, mkvPath, `"mkv-etag"`)
	if err != nil {
		t.Fatalf("GetMediaInfo: %v", err)
	}
	if info.Mode != media.ModeTranscode {
		t.Fatalf("expected ModeTranscode for 10-bit MKV, got %q", info.Mode)
	}

	playlistPath, err := svc.ResolveHLSFile(ctx, videoRec, mkvPath, `"mkv-etag"`, media.QualityOriginal, "index.m3u8")
	if err != nil {
		t.Fatalf("ResolveHLSFile(index.m3u8): %v", err)
	}
	if _, err := os.Stat(playlistPath); err != nil {
		t.Fatalf("expected playlist at %q: %v", playlistPath, err)
	}
	if svc.ActiveSessionCount() != 1 {
		t.Fatalf("expected 1 active HLS session, got %d", svc.ActiveSessionCount())
	}

	// Wait for idle reaper to clean up session and temp dir.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if svc.ActiveSessionCount() == 0 {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if svc.ActiveSessionCount() != 0 {
		t.Fatalf("expected idle HLS session to be reaped, still have %d", svc.ActiveSessionCount())
	}
	if _, err := os.Stat(filepath.Dir(playlistPath)); !os.IsNotExist(err) {
		t.Fatalf("expected session temp dir %q to be deleted", filepath.Dir(playlistPath))
	}

	// Verify cached WebP preview for BMP image.
	imgRec := store.FileRecord{
		ID:        "33333333-3333-3333-3333-333333333333",
		Name:      "sample.bmp",
		MimeType:  "image/bmp",
		MediaType: "image",
	}
	previewPath, err := svc.GetImagePreview(ctx, imgRec, bmpPath, `"bmp-etag"`)
	if err != nil {
		t.Fatalf("GetImagePreview: %v", err)
	}
	if !strings.HasSuffix(previewPath, ".webp") {
		t.Fatalf("expected .webp preview path, got %q", previewPath)
	}
	if st, err := os.Stat(previewPath); err != nil || st.Size() == 0 {
		t.Fatalf("expected non-empty webp preview at %q: %v", previewPath, err)
	}
}

func containsPair(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return slices.Contains(args, flag) && slices.Contains(args, value) && false
}
