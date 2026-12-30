package hwaccel

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// DefaultProbeTimeout bounds each synthetic single-frame hardware encoder probe.
const DefaultProbeTimeout = 3 * time.Second

// Runner executes an FFmpeg probe command and returns its stderr output and exit error.
type Runner interface {
	Run(ctx context.Context, binary string, args []string) (stderr string, err error)
}

// ExecRunner invokes the real OS FFmpeg binary.
type ExecRunner struct{}

// Run executes binary with args bounded by ctx and returns trimmed stderr output.
func (ExecRunner) Run(ctx context.Context, binary string, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	return trimStderrTail(stderr.String(), 320), err
}

// BuildProbeArgs constructs a single-frame synthetic lavfi encode probe for a candidate encoder.
// Never uses -hwaccel_output_format; verifies real encode-only GPU driver availability.
func BuildProbeArgs(id EncoderID, vaapiDevice string) []string {
	args := []string{
		"-hide_banner",
		"-loglevel", "error",
	}

	if id == EncoderVAAPI {
		dev := strings.TrimSpace(vaapiDevice)
		if dev == "" {
			dev = DefaultVAAPIDevice
		}
		args = append(args, "-vaapi_device", dev)
	}

	args = append(args,
		"-f", "lavfi",
		"-i", "testsrc2=size=256x256:rate=1",
		"-frames:v", "1",
	)

	switch id {
	case EncoderQSV:
		args = append(args, "-vf", "format=nv12")
	case EncoderVAAPI:
		args = append(args, "-vf", "format=nv12,hwupload")
	default:
		args = append(args, "-vf", "format=yuv420p")
	}

	args = append(args, "-c:v", string(id), "-f", "null", "-")
	return args
}

// ProberConfig configures the runtime hardware encoder prober.
type ProberConfig struct {
	FFmpegPath  string
	GOOS        string
	VAAPIDevice string
	Timeout     time.Duration
	Runner      Runner
}

// Prober caches synthetic FFmpeg hardware encoder availability and supports safe re-probing.
type Prober struct {
	ffmpegPath  string
	goos        string
	vaapiDevice string
	timeout     time.Duration
	runner      Runner

	mu       sync.Mutex
	report   ProbeReport
	probing  bool
	probeCh  chan struct{}
	hasProbe bool
}

// NewProber constructs a Prober with initial unprobed CPU-safe state.
func NewProber(cfg ProberConfig) *Prober {
	goos := strings.TrimSpace(cfg.GOOS)
	if goos == "" {
		goos = runtime.GOOS
	}
	vaapiDev := strings.TrimSpace(cfg.VAAPIDevice)
	if vaapiDev == "" {
		vaapiDev = DefaultVAAPIDevice
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultProbeTimeout
	}
	runner := cfg.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	ffmpegPath := strings.TrimSpace(cfg.FFmpegPath)

	p := &Prober{
		ffmpegPath:  ffmpegPath,
		goos:        goos,
		vaapiDevice: vaapiDev,
		timeout:     timeout,
		runner:      runner,
	}
	p.report = p.initialReport()
	return p
}

func (p *Prober) initialReport() ProbeReport {
	candidates := CandidatesForOS(p.goos)
	encoders := make([]ProbeStatus, 0, len(candidates)+1)
	ffmpegAvail := p.ffmpegPath != ""
	for _, mode := range candidates {
		id := EncoderForMode(mode)
		reason := "Not probed yet"
		if !ffmpegAvail {
			reason = "FFmpeg not installed"
		}
		encoders = append(encoders, ProbeStatus{
			ID:        id,
			Mode:      mode,
			Label:     LabelForEncoder(id),
			Available: false,
			Reason:    reason,
		})
	}
	cpuReason := ""
	if !ffmpegAvail {
		cpuReason = "FFmpeg not installed"
	}
	encoders = append(encoders, ProbeStatus{
		ID:        EncoderLibx264,
		Mode:      ModeCPU,
		Label:     LabelForEncoder(EncoderLibx264),
		Available: ffmpegAvail,
		Reason:    cpuReason,
	})
	return ProbeReport{
		OS:              p.goos,
		Probing:         false,
		FFmpegAvailable: ffmpegAvail,
		SelectedAuto:    EncoderLibx264,
		Encoders:        encoders,
	}
}

// ProbeAsync triggers a non-blocking background probe if one is not already running.
func (p *Prober) ProbeAsync(ctx context.Context) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.probing {
		p.mu.Unlock()
		return
	}
	p.probing = true
	p.report.Probing = true
	ch := make(chan struct{})
	p.probeCh = ch
	p.mu.Unlock()

	go func() {
		defer close(ch)
		p.executeProbe(ctx)
	}()
}

// Probe runs a synchronous hardware encoder probe (coalescing with any in-flight probe).
func (p *Prober) Probe(ctx context.Context) ProbeReport {
	if p == nil {
		return ProbeReport{SelectedAuto: EncoderLibx264}
	}
	p.mu.Lock()
	if p.probing && p.probeCh != nil {
		ch := p.probeCh
		p.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
		}
		return p.Report()
	}
	p.probing = true
	p.report.Probing = true
	ch := make(chan struct{})
	p.probeCh = ch
	p.mu.Unlock()

	defer close(ch)
	return p.executeProbe(ctx)
}

// WaitInitialProbe waits for an in-flight startup probe (if any) without re-triggering a probe.
func (p *Prober) WaitInitialProbe(ctx context.Context) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if !p.probing || p.probeCh == nil {
		p.mu.Unlock()
		return
	}
	ch := p.probeCh
	p.mu.Unlock()

	select {
	case <-ch:
	case <-ctx.Done():
	}
}

func (p *Prober) executeProbe(ctx context.Context) ProbeReport {
	candidates := CandidatesForOS(p.goos)
	ffmpegAvail := p.ffmpegPath != ""
	statuses := make([]ProbeStatus, 0, len(candidates)+1)
	selectedAuto := EncoderLibx264

	for _, mode := range candidates {
		id := EncoderForMode(mode)
		st := ProbeStatus{
			ID:    id,
			Mode:  mode,
			Label: LabelForEncoder(id),
		}
		if !ffmpegAvail {
			st.Reason = "FFmpeg not installed"
			statuses = append(statuses, st)
			continue
		}

		candCtx, cancel := context.WithTimeout(ctx, p.timeout)
		stderr, err := p.runner.Run(candCtx, p.ffmpegPath, BuildProbeArgs(id, p.vaapiDevice))
		cancel()

		if err == nil {
			st.Available = true
			if selectedAuto == EncoderLibx264 {
				selectedAuto = id
			}
		} else {
			st.Available = false
			st.Reason = formatProbeFailure(stderr, err)
		}
		statuses = append(statuses, st)
	}

	cpuStatus := ProbeStatus{
		ID:        EncoderLibx264,
		Mode:      ModeCPU,
		Label:     LabelForEncoder(EncoderLibx264),
		Available: ffmpegAvail,
	}
	if !ffmpegAvail {
		cpuStatus.Reason = "FFmpeg not installed"
	}
	statuses = append(statuses, cpuStatus)

	next := ProbeReport{
		OS:              p.goos,
		ProbedAt:        time.Now().UTC().Format(time.RFC3339),
		Probing:         false,
		FFmpegAvailable: ffmpegAvail,
		SelectedAuto:    selectedAuto,
		Encoders:        statuses,
	}

	p.mu.Lock()
	p.report = next
	p.probing = false
	p.hasProbe = true
	p.probeCh = nil
	p.mu.Unlock()
	return cloneReport(next)
}

// Report returns a safe copy of the latest cached hardware probe report.
func (p *Prober) Report() ProbeReport {
	if p == nil {
		return ProbeReport{SelectedAuto: EncoderLibx264}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return cloneReport(p.report)
}

// ResolveEncoder selects the effective encoder ID for the requested Mode using cached probe data.
func (p *Prober) ResolveEncoder(mode Mode) EncoderID {
	if mode == ModeCPU || p == nil {
		return EncoderLibx264
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.report.FFmpegAvailable {
		return EncoderLibx264
	}
	if mode == ModeAuto || mode == "" {
		if p.report.SelectedAuto != "" {
			return p.report.SelectedAuto
		}
		return EncoderLibx264
	}

	want := EncoderForMode(mode)
	for _, st := range p.report.Encoders {
		if st.ID == want {
			if st.Available {
				return want
			}
			return EncoderLibx264
		}
	}
	return EncoderLibx264
}

func cloneReport(in ProbeReport) ProbeReport {
	out := in
	if len(in.Encoders) > 0 {
		out.Encoders = make([]ProbeStatus, len(in.Encoders))
		copy(out.Encoders, in.Encoders)
	}
	return out
}

func formatProbeFailure(stderr string, err error) string {
	trimmed := trimStderrTail(stderr, 180)
	if trimmed != "" {
		return trimmed
	}
	if err != nil {
		return fmt.Sprintf("probe failed: %v", err)
	}
	return "unavailable"
}

func trimStderrTail(raw string, maxChars int) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	lines := strings.Split(clean, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" {
			if len(line) > maxChars {
				return line[len(line)-maxChars:]
			}
			return line
		}
	}
	return ""
}
