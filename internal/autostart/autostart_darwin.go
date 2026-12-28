//go:build darwin

package autostart

import (
	"os"
)

// NewOSManager returns the macOS LaunchAgent autostart manager.
func NewOSManager(spec AppSpec) Manager {
	home, _ := os.UserHomeDir()
	path := LaunchAgentPath(home, spec.AppID)
	return NewFileManager(path, func() (string, error) {
		return BuildLaunchAgentPlist(spec)
	})
}
