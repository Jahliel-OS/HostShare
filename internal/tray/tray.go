package tray

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
)

// State represents the dynamic host state rendered in the system tray tooltip and menu.
type State struct {
	HostOnline       bool
	AutostartEnabled bool
	Domain           string
	AdminURL         string
}

// Callbacks handles user interactions with the system tray menu.
type Callbacks struct {
	OnOpenConsole     func()
	OnToggleAutostart func(next bool) error
	OnTogglePower     func(nextOnline bool) error
	OnQuit            func()
}

// Adapter abstracts the OS system tray lifecycle so headless servers/CI can use a no-op adapter.
type Adapter interface {
	Run(ctx context.Context) error
	UpdateState(state State)
	Close()
}

// New creates a platform system tray adapter or a headless no-op adapter when headless is true.
func New(headless bool, initial State, cb Callbacks) Adapter {
	if headless {
		return newHeadlessAdapter(initial, cb)
	}
	return newPlatformAdapter(initial, cb)
}

// TooltipText builds a concise human-readable tray tooltip string.
func TooltipText(st State) string {
	domain := strings.TrimSpace(st.Domain)
	if domain == "" {
		domain = "HostShare"
	}
	status := "Offline"
	if st.HostOnline {
		status = "Online"
	}
	return fmt.Sprintf("HostShare — %s (%s)", domain, status)
}

// PowerMenuLabel returns the tray toggle label reflecting the current online state.
func PowerMenuLabel(hostOnline bool) string {
	if hostOnline {
		return "Go Offline"
	}
	return "Come Online"
}

// OpenLocalConsoleURL opens a verified loopback HTTP URL in the OS default browser.
func OpenLocalConsoleURL(rawURL string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("tray: parse console url: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("tray: unsupported console url scheme %q", parsed.Scheme)
	}
	host := parsed.Hostname()
	if host != "127.0.0.1" && host != "::1" && host != "localhost" {
		return fmt.Errorf("tray: console url host %q must be loopback", host)
	}

	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", parsed.String())
	case "darwin":
		cmd = exec.Command("open", parsed.String())
	default:
		cmd = exec.Command("xdg-open", parsed.String())
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("tray: open browser: %w", err)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
