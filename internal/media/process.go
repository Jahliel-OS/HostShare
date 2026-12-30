package media

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const maxStderrBytes = 8192

// ProcessHandle controls a running FFmpeg HLS process.
type ProcessHandle interface {
	Wait() error
	Kill() error
}

// ProcessLauncher spawns FFmpeg processes for HLS sessions (injectable for deterministic tests).
type ProcessLauncher interface {
	Start(binary string, args []string, stderr io.Writer) (ProcessHandle, error)
}

type execProcessLauncher struct{}

type execProcessHandle struct {
	cmd *exec.Cmd
}

func (execProcessLauncher) Start(binary string, args []string, stderr io.Writer) (ProcessHandle, error) {
	cmd := exec.Command(binary, args...)
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &execProcessHandle{cmd: cmd}, nil
}

func (h *execProcessHandle) Wait() error {
	return h.cmd.Wait()
}

func (h *execProcessHandle) Kill() error {
	if h.cmd == nil || h.cmd.Process == nil {
		return nil
	}
	return h.cmd.Process.Kill()
}

// lockedBuffer provides a concurrency-safe bounded stderr capture buffer.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buf.Len()+len(p) > maxStderrBytes {
		// Retain the tail so recent error lines are preserved without unbounded growth.
		combined := append(b.buf.Bytes(), p...)
		if len(combined) > maxStderrBytes {
			combined = combined[len(combined)-maxStderrBytes:]
		}
		b.buf.Reset()
		_, _ = b.buf.Write(combined)
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *lockedBuffer) Tail(maxChars int) string {
	b.mu.Lock()
	raw := strings.TrimSpace(b.buf.String())
	b.mu.Unlock()
	if raw == "" || maxChars <= 0 || len(raw) <= maxChars {
		return raw
	}
	return strings.TrimSpace(raw[len(raw)-maxChars:])
}

// removeDirWithRetry removes a session directory, tolerating brief OS file-handle release lag on Windows.
func removeDirWithRetry(dir string) {
	if dir == "" {
		return
	}
	for attempt := 0; attempt < 8; attempt++ {
		if err := os.RemoveAll(dir); err == nil {
			return
		}
		if _, statErr := os.Stat(dir); os.IsNotExist(statErr) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
}
