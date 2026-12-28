package autostart

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildWindowsRunValue(t *testing.T) {
	val, err := BuildWindowsRunValue(AppSpec{
		AppName:        "HostShare",
		ExecutablePath: `C:\Program Files\HostShare\host.exe`,
		Args:           []string{"--addr", "127.0.0.1:8080", "--db", `C:\Users\Alice Smith\hostshare.db`},
	})
	if err != nil {
		t.Fatalf("BuildWindowsRunValue failed: %v", err)
	}
	want := `"C:\Program Files\HostShare\host.exe" --addr 127.0.0.1:8080 --db "C:\Users\Alice Smith\hostshare.db"`
	if val != want {
		t.Fatalf("unexpected Windows Run value:\ngot:  %s\nwant: %s", val, want)
	}

	if _, err := BuildWindowsRunValue(AppSpec{}); err == nil {
		t.Fatalf("expected error for empty executable path")
	}
}

func TestBuildLaunchAgentPlist(t *testing.T) {
	spec := AppSpec{
		AppName:        "HostShare",
		AppID:          "com.hostshare.host",
		ExecutablePath: "/Applications/HostShare & Media/host",
		Args:           []string{"--addr", "127.0.0.1:8080", "--domain", "nerv<hq>"},
	}
	plist, err := BuildLaunchAgentPlist(spec)
	if err != nil {
		t.Fatalf("BuildLaunchAgentPlist failed: %v", err)
	}

	// Verify well-formed XML via standard decoder.
	dec := xml.NewDecoder(strings.NewReader(plist))
	for {
		if _, err := dec.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("generated plist is not valid XML: %v\n%s", err, plist)
		}
	}

	for _, want := range []string{
		"<key>Label</key>",
		"<string>com.hostshare.host</string>",
		"<string>/Applications/HostShare &amp; Media/host</string>",
		"<string>nerv&lt;hq&gt;</string>",
		"<key>RunAtLoad</key>",
		"<true/>",
		"<key>KeepAlive</key>",
		"<false/>",
	} {
		if !strings.Contains(plist, want) {
			t.Fatalf("plist missing expected fragment %q:\n%s", want, plist)
		}
	}

	gotPath := LaunchAgentPath("/Users/alice", spec.AppID)
	wantPath := filepath.Join("/Users/alice", "Library", "LaunchAgents", "com.hostshare.host.plist")
	if gotPath != wantPath {
		t.Fatalf("LaunchAgentPath=%q want %q", gotPath, wantPath)
	}
}

func TestBuildLinuxDesktopEntry(t *testing.T) {
	spec := AppSpec{
		AppName:        "HostShare",
		AppID:          "com.hostshare.host",
		ExecutablePath: "/opt/host share/host",
		Args:           []string{"--addr", "127.0.0.1:8080", "--domain", "team%1$s"},
	}
	entry, err := BuildLinuxDesktopEntry(spec)
	if err != nil {
		t.Fatalf("BuildLinuxDesktopEntry failed: %v", err)
	}

	for _, want := range []string{
		"[Desktop Entry]",
		"Type=Application",
		"Name=HostShare",
		`Exec="/opt/host share/host" --addr 127.0.0.1:8080 --domain "team%%1\$s"`,
		"Terminal=false",
		"X-GNOME-Autostart-enabled=true",
	} {
		if !strings.Contains(entry, want) {
			t.Fatalf("desktop entry missing %q:\n%s", want, entry)
		}
	}

	withXDG := LinuxDesktopPath("/tmp/xdg", "/home/alice", spec.AppID)
	if withXDG != filepath.Join("/tmp/xdg", "autostart", "com.hostshare.host.desktop") {
		t.Fatalf("unexpected XDG path: %q", withXDG)
	}
	withoutXDG := LinuxDesktopPath("", "/home/alice", spec.AppID)
	if withoutXDG != filepath.Join("/home/alice", ".config", "autostart", "com.hostshare.host.desktop") {
		t.Fatalf("unexpected fallback XDG path: %q", withoutXDG)
	}
}

func TestFileManagerLifecycleInTempDir(t *testing.T) {
	target := filepath.Join(t.TempDir(), "autostart", "com.hostshare.host.desktop")
	spec := AppSpec{
		AppName:        "HostShare",
		AppID:          "com.hostshare.host",
		ExecutablePath: "/usr/local/bin/hostshare",
		Args:           []string{"--addr", "127.0.0.1:8080"},
	}
	mgr := NewFileManager(target, func() (string, error) {
		return BuildLinuxDesktopEntry(spec)
	})

	enabled, err := mgr.IsEnabled()
	if err != nil || enabled {
		t.Fatalf("expected initially disabled, got enabled=%v err=%v", enabled, err)
	}

	if err := mgr.SetEnabled(true); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	enabled, err = mgr.IsEnabled()
	if err != nil || !enabled {
		t.Fatalf("expected enabled after SetEnabled(true), got enabled=%v err=%v", enabled, err)
	}

	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read written autostart file: %v", err)
	}
	if !strings.Contains(string(raw), "Name=HostShare") {
		t.Fatalf("unexpected autostart file contents: %s", string(raw))
	}

	if err := mgr.SetEnabled(false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	// Idempotent second disable should not fail.
	if err := mgr.SetEnabled(false); err != nil {
		t.Fatalf("second SetEnabled(false): %v", err)
	}
	enabled, err = mgr.IsEnabled()
	if err != nil || enabled {
		t.Fatalf("expected disabled after SetEnabled(false), got enabled=%v err=%v", enabled, err)
	}
}

func TestMemoryManagerLifecycle(t *testing.T) {
	mgr := NewMemoryManager(false)
	if on, err := mgr.IsEnabled(); err != nil || on {
		t.Fatalf("expected false, got %v %v", on, err)
	}
	if err := mgr.SetEnabled(true); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	if on, err := mgr.IsEnabled(); err != nil || !on {
		t.Fatalf("expected true, got %v %v", on, err)
	}
}
