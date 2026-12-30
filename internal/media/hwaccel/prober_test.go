package hwaccel_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"hostshare/internal/media/hwaccel"
)

type stubRunner struct {
	mu      sync.Mutex
	calls   [][]string
	handler func(args []string) (string, error)
}

func (r *stubRunner) Run(_ context.Context, _ string, args []string) (string, error) {
	r.mu.Lock()
	cp := append([]string(nil), args...)
	r.calls = append(r.calls, cp)
	fn := r.handler
	r.mu.Unlock()
	if fn != nil {
		return fn(cp)
	}
	return "", nil
}

func (r *stubRunner) CallCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *stubRunner) Calls() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([][]string, len(r.calls))
	copy(out, r.calls)
	return out
}

func encoderFromArgs(args []string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-c:v" {
			return args[i+1]
		}
	}
	return ""
}

func TestProberWindowsOrderingAndSkipFailure(t *testing.T) {
	runner := &stubRunner{
		handler: func(args []string) (string, error) {
			enc := encoderFromArgs(args)
			if enc == "h264_nvenc" {
				return "Cannot load nvcuda.dll", errors.New("exit status 1")
			}
			if enc == "h264_qsv" {
				return "", nil
			}
			return "unexpected encoder", errors.New("exit status 1")
		},
	}

	prober := hwaccel.NewProber(hwaccel.ProberConfig{
		FFmpegPath: "/usr/bin/ffmpeg",
		GOOS:       "windows",
		Timeout:    time.Second,
		Runner:     runner,
	})

	report := prober.Probe(context.Background())
	if report.OS != "windows" {
		t.Fatalf("OS = %q, want windows", report.OS)
	}
	if report.SelectedAuto != hwaccel.EncoderQSV {
		t.Fatalf("SelectedAuto = %q, want %q", report.SelectedAuto, hwaccel.EncoderQSV)
	}

	calls := runner.Calls()
	if len(calls) != 2 {
		t.Fatalf("expected 2 probe invocations on windows, got %d", len(calls))
	}
	if got := encoderFromArgs(calls[0]); got != "h264_nvenc" {
		t.Fatalf("first probed encoder = %q, want h264_nvenc", got)
	}
	if got := encoderFromArgs(calls[1]); got != "h264_qsv" {
		t.Fatalf("second probed encoder = %q, want h264_qsv", got)
	}
	if !slices.Contains(calls[1], "format=nv12") {
		t.Fatalf("expected QSV probe to use format=nv12, got %v", calls[1])
	}

	// Verify cached Report() does not trigger extra probe calls.
	cached := prober.Report()
	if runner.CallCount() != 2 {
		t.Fatalf("Report() triggered unexpected runner call; count=%d", runner.CallCount())
	}
	if len(cached.Encoders) != 3 {
		t.Fatalf("expected 3 encoder rows (nvenc, qsv, libx264), got %d", len(cached.Encoders))
	}
	if cached.Encoders[0].Available || !strings.Contains(cached.Encoders[0].Reason, "nvcuda.dll") {
		t.Fatalf("expected nvenc unavailable with stderr reason, got %+v", cached.Encoders[0])
	}
	if !cached.Encoders[1].Available {
		t.Fatalf("expected qsv available, got %+v", cached.Encoders[1])
	}

	// Verify ResolveEncoder behavior for auto, cpu, available GPU, and unavailable GPU.
	if got := prober.ResolveEncoder(hwaccel.ModeAuto); got != hwaccel.EncoderQSV {
		t.Fatalf("ResolveEncoder(auto) = %q, want h264_qsv", got)
	}
	if got := prober.ResolveEncoder(hwaccel.ModeCPU); got != hwaccel.EncoderLibx264 {
		t.Fatalf("ResolveEncoder(cpu) = %q, want libx264", got)
	}
	if got := prober.ResolveEncoder(hwaccel.ModeQSV); got != hwaccel.EncoderQSV {
		t.Fatalf("ResolveEncoder(qsv) = %q, want h264_qsv", got)
	}
	if got := prober.ResolveEncoder(hwaccel.ModeNVENC); got != hwaccel.EncoderLibx264 {
		t.Fatalf("ResolveEncoder(unavailable nvenc) = %q, want libx264", got)
	}
}

func TestProberDarwinAndLinuxOrdering(t *testing.T) {
	t.Run("darwin probes videotoolbox only", func(t *testing.T) {
		runner := &stubRunner{
			handler: func(_ []string) (string, error) { return "", nil },
		}
		prober := hwaccel.NewProber(hwaccel.ProberConfig{
			FFmpegPath: "ffmpeg",
			GOOS:       "darwin",
			Runner:     runner,
		})
		rep := prober.Probe(context.Background())
		if rep.SelectedAuto != hwaccel.EncoderVideoToolbox {
			t.Fatalf("SelectedAuto = %q, want h264_videotoolbox", rep.SelectedAuto)
		}
		if runner.CallCount() != 1 || encoderFromArgs(runner.Calls()[0]) != "h264_videotoolbox" {
			t.Fatalf("unexpected darwin probe calls: %v", runner.Calls())
		}
	})

	t.Run("linux probes nvenc then qsv then vaapi with renderD128", func(t *testing.T) {
		runner := &stubRunner{
			handler: func(args []string) (string, error) {
				if encoderFromArgs(args) == "h264_vaapi" {
					return "", nil
				}
				return "not present", errors.New("exit status 1")
			},
		}
		prober := hwaccel.NewProber(hwaccel.ProberConfig{
			FFmpegPath: "ffmpeg",
			GOOS:       "linux",
			Runner:     runner,
		})
		rep := prober.Probe(context.Background())
		if rep.SelectedAuto != hwaccel.EncoderVAAPI {
			t.Fatalf("SelectedAuto = %q, want h264_vaapi", rep.SelectedAuto)
		}
		calls := runner.Calls()
		if len(calls) != 3 {
			t.Fatalf("expected 3 linux probe calls, got %d", len(calls))
		}
		wantOrder := []string{"h264_nvenc", "h264_qsv", "h264_vaapi"}
		for i, want := range wantOrder {
			if got := encoderFromArgs(calls[i]); got != want {
				t.Fatalf("linux call[%d] = %q, want %q", i, got, want)
			}
		}
		vaapiArgs := calls[2]
		devIdx := slices.Index(vaapiArgs, "-vaapi_device")
		inIdx := slices.Index(vaapiArgs, "-i")
		if devIdx < 0 || inIdx < 0 || devIdx > inIdx || vaapiArgs[devIdx+1] != hwaccel.DefaultVAAPIDevice {
			t.Fatalf("expected -vaapi_device %s before -i, got %v", hwaccel.DefaultVAAPIDevice, vaapiArgs)
		}
		if !slices.Contains(vaapiArgs, "format=nv12,hwupload") {
			t.Fatalf("expected format=nv12,hwupload in vaapi probe, got %v", vaapiArgs)
		}
	})
}

func TestProberMissingFFmpegAndManualReprobe(t *testing.T) {
	runner := &stubRunner{}
	noFFmpeg := hwaccel.NewProber(hwaccel.ProberConfig{
		FFmpegPath: "",
		GOOS:       "windows",
		Runner:     runner,
	})
	rep := noFFmpeg.Probe(context.Background())
	if runner.CallCount() != 0 {
		t.Fatalf("expected 0 runner calls when ffmpeg is absent, got %d", runner.CallCount())
	}
	if rep.FFmpegAvailable || rep.SelectedAuto != hwaccel.EncoderLibx264 {
		t.Fatalf("unexpected report when ffmpeg missing: %+v", rep)
	}

	// Re-probing updates cached capability when a driver becomes available.
	var allowNVENC bool
	dynRunner := &stubRunner{
		handler: func(args []string) (string, error) {
			if encoderFromArgs(args) == "h264_nvenc" && allowNVENC {
				return "", nil
			}
			return "driver busy", errors.New("exit status 1")
		},
	}
	prober := hwaccel.NewProber(hwaccel.ProberConfig{
		FFmpegPath: "ffmpeg",
		GOOS:       "windows",
		Runner:     dynRunner,
	})
	first := prober.Probe(context.Background())
	if first.SelectedAuto != hwaccel.EncoderLibx264 {
		t.Fatalf("first probe SelectedAuto = %q, want libx264", first.SelectedAuto)
	}
	allowNVENC = true
	second := prober.Probe(context.Background())
	if second.SelectedAuto != hwaccel.EncoderNVENC {
		t.Fatalf("re-probe SelectedAuto = %q, want h264_nvenc", second.SelectedAuto)
	}
}
