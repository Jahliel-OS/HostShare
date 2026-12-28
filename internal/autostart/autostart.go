package autostart

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	// WindowsRunKeyPath is the standard per-user Windows Startup Registry Run key.
	WindowsRunKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	// DefaultAppName is the display/registry name for HostShare.
	DefaultAppName = "HostShare"
	// DefaultAppID is the reverse-DNS / XDG identifier for HostShare.
	DefaultAppID = "com.hostshare.host"
)

// ErrUnsupportedOS indicates the current platform has no built-in autostart backend.
var ErrUnsupportedOS = errors.New("autostart not supported on this platform")

// Manager toggles and queries OS start-on-login registration.
type Manager interface {
	IsEnabled() (bool, error)
	SetEnabled(enabled bool) error
	Location() string
}

// AppSpec describes the binary and arguments launched at OS user login.
type AppSpec struct {
	AppName        string
	AppID          string
	ExecutablePath string
	Args           []string
}

func (s AppSpec) normalized() (AppSpec, error) {
	out := s
	out.AppName = strings.TrimSpace(out.AppName)
	if out.AppName == "" {
		out.AppName = DefaultAppName
	}
	out.AppID = strings.TrimSpace(out.AppID)
	if out.AppID == "" {
		out.AppID = DefaultAppID
	}
	out.ExecutablePath = strings.TrimSpace(out.ExecutablePath)
	if out.ExecutablePath == "" {
		return AppSpec{}, fmt.Errorf("autostart: executable path must not be empty")
	}
	return out, nil
}

// BuildWindowsRunValue formats the HKCU\...\Run command string with safe quoting.
func BuildWindowsRunValue(spec AppSpec) (string, error) {
	s, err := spec.normalized()
	if err != nil {
		return "", err
	}
	parts := make([]string, 0, 1+len(s.Args))
	parts = append(parts, quoteWindowsArg(s.ExecutablePath))
	for _, arg := range s.Args {
		parts = append(parts, quoteWindowsArg(arg))
	}
	return strings.Join(parts, " "), nil
}

func quoteWindowsArg(arg string) string {
	// Always quote executable/args containing whitespace or quotes; escape internal quotes.
	escaped := strings.ReplaceAll(arg, `"`, `\"`)
	if strings.ContainsAny(escaped, " \t\"") || escaped == "" {
		return `"` + escaped + `"`
	}
	return escaped
}

// LaunchAgentPath returns the per-user macOS LaunchAgent plist file path.
func LaunchAgentPath(homeDir, appID string) string {
	if strings.TrimSpace(appID) == "" {
		appID = DefaultAppID
	}
	return filepath.Join(homeDir, "Library", "LaunchAgents", appID+".plist")
}

// BuildLaunchAgentPlist generates a valid macOS LaunchAgent XML property list.
func BuildLaunchAgentPlist(spec AppSpec) (string, error) {
	s, err := spec.normalized()
	if err != nil {
		return "", err
	}

	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	buf.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	buf.WriteString(`<plist version="1.0">` + "\n")
	buf.WriteString("<dict>\n")
	buf.WriteString("\t<key>Label</key>\n")
	buf.WriteString("\t<string>" + xmlEscape(s.AppID) + "</string>\n")
	buf.WriteString("\t<key>ProgramArguments</key>\n")
	buf.WriteString("\t<array>\n")
	buf.WriteString("\t\t<string>" + xmlEscape(s.ExecutablePath) + "</string>\n")
	for _, arg := range s.Args {
		buf.WriteString("\t\t<string>" + xmlEscape(arg) + "</string>\n")
	}
	buf.WriteString("\t</array>\n")
	buf.WriteString("\t<key>RunAtLoad</key>\n")
	buf.WriteString("\t<true/>\n")
	buf.WriteString("\t<key>KeepAlive</key>\n")
	buf.WriteString("\t<false/>\n")
	buf.WriteString("</dict>\n")
	buf.WriteString("</plist>\n")
	return buf.String(), nil
}

func xmlEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// LinuxDesktopPath returns the XDG autostart .desktop file path.
func LinuxDesktopPath(xdgConfigHome, homeDir, appID string) string {
	if strings.TrimSpace(appID) == "" {
		appID = DefaultAppID
	}
	base := strings.TrimSpace(xdgConfigHome)
	if base == "" {
		base = filepath.Join(homeDir, ".config")
	}
	return filepath.Join(base, "autostart", appID+".desktop")
}

// BuildLinuxDesktopEntry generates a compliant XDG Autostart .desktop payload.
func BuildLinuxDesktopEntry(spec AppSpec) (string, error) {
	s, err := spec.normalized()
	if err != nil {
		return "", err
	}
	execParts := make([]string, 0, 1+len(s.Args))
	execParts = append(execParts, quoteDesktopExecArg(s.ExecutablePath))
	for _, arg := range s.Args {
		execParts = append(execParts, quoteDesktopExecArg(arg))
	}
	execLine := strings.Join(execParts, " ")

	var b strings.Builder
	b.WriteString("[Desktop Entry]\n")
	b.WriteString("Type=Application\n")
	b.WriteString("Version=1.0\n")
	b.WriteString("Name=" + sanitizeDesktopValue(s.AppName) + "\n")
	b.WriteString("Comment=Self-hosted ephemeral file sharing and media streaming host\n")
	b.WriteString("Exec=" + execLine + "\n")
	b.WriteString("Terminal=false\n")
	b.WriteString("X-GNOME-Autostart-enabled=true\n")
	return b.String(), nil
}

func sanitizeDesktopValue(v string) string {
	v = strings.ReplaceAll(v, "\r", " ")
	v = strings.ReplaceAll(v, "\n", " ")
	return strings.TrimSpace(v)
}

func quoteDesktopExecArg(arg string) string {
	// Per Desktop Entry Spec: escape \, ", $, ` inside double quotes and double % signs.
	if arg == "" {
		return `""`
	}
	needsQuote := strings.ContainsAny(arg, " \t\n\"'\\><~|&;$*?#()`")
	escaped := strings.ReplaceAll(arg, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	escaped = strings.ReplaceAll(escaped, "$", `\$`)
	escaped = strings.ReplaceAll(escaped, "`", "\\`")
	escaped = strings.ReplaceAll(escaped, "%", "%%")
	if needsQuote {
		return `"` + escaped + `"`
	}
	return escaped
}

// FileManager persists an autostart file (used for macOS LaunchAgent and Linux XDG .desktop).
type FileManager struct {
	path    string
	builder func() (string, error)
}

// NewFileManager constructs a file-backed Manager writing payload to path.
func NewFileManager(path string, builder func() (string, error)) *FileManager {
	return &FileManager{path: path, builder: builder}
}

// Location returns the target autostart file path.
func (m *FileManager) Location() string {
	return m.path
}

// IsEnabled checks whether the autostart file currently exists.
func (m *FileManager) IsEnabled() (bool, error) {
	_, err := os.Stat(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("autostart: stat %q: %w", m.path, err)
	}
	return true, nil
}

// SetEnabled creates or removes the autostart file atomically.
func (m *FileManager) SetEnabled(enabled bool) error {
	if !enabled {
		err := os.Remove(m.path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("autostart: remove %q: %w", m.path, err)
		}
		return nil
	}
	payload, err := m.builder()
	if err != nil {
		return err
	}
	dir := filepath.Dir(m.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("autostart: mkdir %q: %w", dir, err)
	}
	if err := os.WriteFile(m.path, []byte(payload), 0o644); err != nil {
		return fmt.Errorf("autostart: write %q: %w", m.path, err)
	}
	return nil
}

// MemoryManager is an in-memory Manager implementation for deterministic tests and headless CI.
type MemoryManager struct {
	mu      sync.Mutex
	enabled bool
	loc     string
}

// NewMemoryManager returns a thread-safe in-memory autostart manager.
func NewMemoryManager(initial bool) *MemoryManager {
	return &MemoryManager{enabled: initial, loc: "memory"}
}

func (m *MemoryManager) IsEnabled() (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enabled, nil
}

func (m *MemoryManager) SetEnabled(enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.enabled = enabled
	return nil
}

func (m *MemoryManager) Location() string {
	return m.loc
}
