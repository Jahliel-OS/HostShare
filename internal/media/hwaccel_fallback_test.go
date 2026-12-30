package media_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hostshare/internal/media"
	"hostshare/internal/media/hwaccel"
	"hostshare/internal/store"
)

func TestEncoderArgumentBuilders(t *testing.T) {
	probe10Bit := media.ProbeResult{
		VideoCodec:    "h264",
		PixelFormat:   "yuv420p10le",
		AudioCodec:    "aac",
		AudioChannels: 2,
	}

	cases := []struct {
		name            string
		encoder         media.VideoEncoder
		preset          media.QualityPreset
		wantCodec       string
		wantVFContains  string
		wantPixFmt      string
		wantMaxrate     string
		wantBufsize     string
		wantVAAPIDevice bool
	}{
		{
			name:           "libx264 720p",
			encoder:        media.Libx264Encoder{},
			preset:         media.Quality720p,
			wantCodec:      "libx264",
			wantVFContains: "scale=-2:min(720\\,ih),format=yuv420p",
			wantPixFmt:     "yuv420p",
			wantMaxrate:    "3000k",
			wantBufsize:    "6000k",
		},
		{
			name:           "nvenc original",
			encoder:        media.NVENCEncoder{},
			preset:         media.QualityOriginal,
			wantCodec:      "h264_nvenc",
			wantVFContains: "format=yuv420p",
			wantPixFmt:     "yuv420p",
			wantMaxrate:    "8000k",
			wantBufsize:    "16000k",
		},
		{
			name:           "qsv 720p uses nv12",
			encoder:        media.QSVEncoder{},
			preset:         media.Quality720p,
			wantCodec:      "h264_qsv",
			wantVFContains: "scale=-2:min(720\\,ih),format=nv12",
			wantPixFmt:     "nv12",
			wantMaxrate:    "3000k",
			wantBufsize:    "6000k",
		},
		{
			name:           "videotoolbox 480p uses yuv420p",
			encoder:        media.VideoToolboxEncoder{},
			preset:         media.Quality480p,
			wantCodec:      "h264_videotoolbox",
			wantVFContains: "scale=-2:min(480\\,ih),format=yuv420p",
			wantPixFmt:     "yuv420p",
			wantMaxrate:    "1500k",
			wantBufsize:    "3000k",
		},
		{
			name:            "vaapi 720p uses nv12 hwupload and pre-input device",
			encoder:         media.VAAPIEncoder{},
			preset:          media.Quality720p,
			wantCodec:       "h264_vaapi",
			wantVFContains:  "scale=-2:min(720\\,ih),format=nv12,hwupload",
			wantMaxrate:     "3000k",
			wantBufsize:     "6000k",
			wantVAAPIDevice: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := media.BuildHLSArgs("in.mkv", "out", tc.preset, probe10Bit, tc.encoder, 4*time.Second)

			if slices.Contains(args, "-hwaccel_output_format") {
				t.Fatalf("must never use -hwaccel_output_format, got %v", args)
			}
			if !containsPair(args, "-c:v", tc.wantCodec) {
				t.Fatalf("expected -c:v %s, got %v", tc.wantCodec, args)
			}
			if !containsPair(args, "-vf", tc.wantVFContains) {
				t.Fatalf("expected -vf %q, got %v", tc.wantVFContains, args)
			}
			if tc.wantPixFmt != "" && !containsPair(args, "-pix_fmt", tc.wantPixFmt) {
				t.Fatalf("expected -pix_fmt %s, got %v", tc.wantPixFmt, args)
			}
			if !containsPair(args, "-maxrate", tc.wantMaxrate) || !containsPair(args, "-bufsize", tc.wantBufsize) {
				t.Fatalf("expected bitrate caps %s/%s, got %v", tc.wantMaxrate, tc.wantBufsize, args)
			}

			vaapiIdx := slices.Index(args, "-vaapi_device")
			inputIdx := slices.Index(args, "-i")
			if tc.wantVAAPIDevice {
				if vaapiIdx < 0 || vaapiIdx > inputIdx || args[vaapiIdx+1] != hwaccel.DefaultVAAPIDevice {
					t.Fatalf("expected -vaapi_device %s before -i, got %v", hwaccel.DefaultVAAPIDevice, args)
				}
			} else if vaapiIdx >= 0 {
				t.Fatalf("unexpected -vaapi_device in non-VAAPI args: %v", args)
			}
		})
	}

	// Tier 2 remux must stay untouched (-c:v copy, zero VAAPI pre-input flags).
	remuxArgs := media.BuildHLSArgs(
		"in.mkv",
		"out",
		media.QualityOriginal,
		media.ProbeResult{VideoCodec: "h264", PixelFormat: "yuv420p", AudioCodec: "ac3", AudioChannels: 6},
		media.VAAPIEncoder{},
		4*time.Second,
	)
	if !containsPair(remuxArgs, "-c:v", "copy") {
		t.Fatalf("expected Tier 2 remux -c:v copy, got %v", remuxArgs)
	}
	if slices.Contains(remuxArgs, "-vaapi_device") {
		t.Fatalf("Tier 2 remux must not include -vaapi_device, got %v", remuxArgs)
	}
}

type stubHWRunner struct {
	available map[string]bool
}

func (r stubHWRunner) Run(_ context.Context, _ string, args []string) (string, error) {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-c:v" {
			if r.available[args[i+1]] {
				return "", nil
			}
			return "encoder unavailable", errors.New("exit status 1")
		}
	}
	return "unknown", errors.New("exit status 1")
}

type fakeProcess struct {
	doneCh   chan struct{}
	exitErr  error
	killOnce sync.Once
	killed   *atomic.Int32
	alive    *atomic.Int32
	holdOpen bool
}

func (p *fakeProcess) Wait() error {
	<-p.doneCh
	p.alive.Add(-1)
	return p.exitErr
}

func (p *fakeProcess) Kill() error {
	p.killOnce.Do(func() {
		p.killed.Add(1)
		if p.holdOpen {
			close(p.doneCh)
		}
	})
	return nil
}

type fallbackTestLauncher struct {
	mu           sync.Mutex
	attempts     [][]string
	failedDir    string
	succeededDir string
	aliveCount   atomic.Int32
	killedCount  atomic.Int32
}

func (l *fallbackTestLauncher) Start(_ string, args []string, stderr io.Writer) (media.ProcessHandle, error) {
	l.mu.Lock()
	cp := append([]string(nil), args...)
	l.attempts = append(l.attempts, cp)
	l.mu.Unlock()

	playlistPath := args[len(args)-1]
	sessDir := filepath.Dir(playlistPath)

	codec := ""
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-c:v" {
			codec = args[i+1]
			break
		}
	}

	l.aliveCount.Add(1)
	if codec == "h264_nvenc" {
		// Leave a partial file in the failed session dir to verify full cleanup on fallback.
		_ = os.WriteFile(filepath.Join(sessDir, "partial.tmp"), []byte("broken"), 0o644)
		_, _ = io.WriteString(stderr, "h264_nvenc: OpenEncodeSessionEx failed: out of memory (10)\n")
		l.mu.Lock()
		l.failedDir = sessDir
		l.mu.Unlock()

		doneCh := make(chan struct{})
		close(doneCh)
		return &fakeProcess{
			doneCh:  doneCh,
			exitErr: errors.New("exit status 1"),
			killed:  &l.killedCount,
			alive:   &l.aliveCount,
		}, nil
	}

	// Simulate healthy CPU libx264 fallback producing index.m3u8 + seg_00000.ts and staying running.
	if err := os.WriteFile(filepath.Join(sessDir, "seg_00000.ts"), []byte("fake-ts-segment-bytes"), 0o644); err != nil {
		l.aliveCount.Add(-1)
		return nil, err
	}
	playlist := "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:4\n#EXTINF:4.0,\nseg_00000.ts\n"
	if err := os.WriteFile(playlistPath, []byte(playlist), 0o644); err != nil {
		l.aliveCount.Add(-1)
		return nil, err
	}
	l.mu.Lock()
	l.succeededDir = sessDir
	l.mu.Unlock()

	return &fakeProcess{
		doneCh:   make(chan struct{}),
		killed:   &l.killedCount,
		alive:    &l.aliveCount,
		holdOpen: true,
	}, nil
}

func TestTier3HardwareFallbackToCPU(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	prober := hwaccel.NewProber(hwaccel.ProberConfig{
		FFmpegPath: "/fake/ffmpeg",
		GOOS:       "windows",
		Runner:     stubHWRunner{available: map[string]bool{"h264_nvenc": true}},
	})
	rep := prober.Probe(ctx)
	if rep.SelectedAuto != hwaccel.EncoderNVENC {
		t.Fatalf("expected NVENC selected in stub probe, got %q", rep.SelectedAuto)
	}

	launcher := &fallbackTestLauncher{}
	svc, err := media.NewService(media.Config{
		CacheDir:                filepath.Join(tmp, "cache"),
		FFmpegPath:              "/fake/ffmpeg",
		FFprobePath:             "",
		MaxConcurrentTranscodes: 2,
		SessionIdleTimeout:      30 * time.Second,
		SegmentDuration:         4 * time.Second,
		HWAccelMode:             hwaccel.ModeAuto,
		Prober:                  prober,
		DisableStartupProbe:     true,
		ProcessLauncher:         launcher,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	rec := store.FileRecord{
		ID:        "44444444-4444-4444-4444-444444444444",
		Name:      "anime-10bit.mkv",
		MimeType:  "video/x-matroska",
		MediaType: "video",
	}

	playlistPath, err := svc.ResolveHLSFile(ctx, rec, filepath.Join(tmp, "anime-10bit.mkv"), `"etag-1"`, media.Quality720p, "index.m3u8")
	if err != nil {
		t.Fatalf("expected transparent CPU fallback without error, got: %v", err)
	}
	if _, err := os.Stat(playlistPath); err != nil {
		t.Fatalf("expected valid fallback playlist at %q: %v", playlistPath, err)
	}

	launcher.mu.Lock()
	attempts := len(launcher.attempts)
	firstArgs := launcher.attempts[0]
	secondArgs := launcher.attempts[1]
	failedDir := launcher.failedDir
	succeededDir := launcher.succeededDir
	launcher.mu.Unlock()

	if attempts != 2 {
		t.Fatalf("expected exactly 2 launch attempts (NVENC -> libx264), got %d", attempts)
	}
	if !containsPair(firstArgs, "-c:v", "h264_nvenc") {
		t.Fatalf("expected first attempt to use h264_nvenc, got %v", firstArgs)
	}
	if !containsPair(secondArgs, "-c:v", "libx264") {
		t.Fatalf("expected second attempt to fall back to libx264, got %v", secondArgs)
	}

	// Verify failed GPU session directory was completely deleted.
	if failedDir == "" {
		t.Fatalf("expected non-empty failed GPU session dir")
	}
	if _, err := os.Stat(failedDir); !os.IsNotExist(err) {
		t.Fatalf("expected failed GPU temp dir %q to be deleted, stat err=%v", failedDir, err)
	}

	// Verify active session telemetry accurately reports transparent CPU fallback.
	status := svc.TranscodeStatus()
	if len(status.ActiveSessions) != 1 {
		t.Fatalf("expected 1 active session, got %d", len(status.ActiveSessions))
	}
	active := status.ActiveSessions[0]
	if active.Encoder != "libx264" || active.UsingGPU || active.FallbackFrom != "h264_nvenc" {
		t.Fatalf("unexpected fallback session metadata: %+v", active)
	}

	// Close service and verify zero leaked processes and complete temp-dir cleanup.
	if err := svc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := launcher.aliveCount.Load(); got != 0 {
		t.Fatalf("expected 0 leaked processes after Close, got %d", got)
	}
	if got := launcher.killedCount.Load(); got != 1 {
		t.Fatalf("expected 1 live fallback process killed on Close, got %d", got)
	}
	if _, err := os.Stat(succeededDir); !os.IsNotExist(err) {
		t.Fatalf("expected active session temp dir %q to be removed on Close", succeededDir)
	}
}
