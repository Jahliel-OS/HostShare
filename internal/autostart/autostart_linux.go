//go:build linux

package autostart

import (
	"os"
)

// NewOSManager returns the Linux XDG autostart .desktop manager.
func NewOSManager(spec AppSpec) Manager {
	home, _ := os.UserHomeDir()
	xdg := os.Getenv("XDG_CONFIG_HOME")
	path := LinuxDesktopPath(xdg, home, spec.AppID)
	return NewFileManager(path, func() (string, error) {
		return BuildLinuxDesktopEntry(spec)
	})
}
