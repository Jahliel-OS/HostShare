//go:build !windows && !darwin && !linux

package autostart

type unsupportedManager struct{}

// NewOSManager returns a stub manager on unsupported platforms.
func NewOSManager(_ AppSpec) Manager {
	return unsupportedManager{}
}

func (unsupportedManager) IsEnabled() (bool, error) { return false, nil }
func (unsupportedManager) SetEnabled(bool) error    { return ErrUnsupportedOS }
func (unsupportedManager) Location() string         { return "unsupported" }
