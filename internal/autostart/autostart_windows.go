//go:build windows

package autostart

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows/registry"
)

type windowsRegistryManager struct {
	spec AppSpec
}

// NewOSManager returns the Windows HKCU\...\Run autostart manager.
func NewOSManager(spec AppSpec) Manager {
	return &windowsRegistryManager{spec: spec}
}

func (m *windowsRegistryManager) valueName() string {
	if m.spec.AppName != "" {
		return m.spec.AppName
	}
	return DefaultAppName
}

func (m *windowsRegistryManager) Location() string {
	return `HKCU\` + WindowsRunKeyPath + `\` + m.valueName()
}

func (m *windowsRegistryManager) IsEnabled() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, WindowsRunKeyPath, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("autostart: open windows run key: %w", err)
	}
	defer key.Close()

	_, _, err = key.GetStringValue(m.valueName())
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("autostart: query windows run value: %w", err)
	}
	return true, nil
}

func (m *windowsRegistryManager) SetEnabled(enabled bool) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, WindowsRunKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("autostart: open/create windows run key: %w", err)
	}
	defer key.Close()

	if !enabled {
		err := key.DeleteValue(m.valueName())
		if err != nil && !errors.Is(err, registry.ErrNotExist) {
			return fmt.Errorf("autostart: delete windows run value: %w", err)
		}
		return nil
	}

	cmd, err := BuildWindowsRunValue(m.spec)
	if err != nil {
		return err
	}
	if err := key.SetStringValue(m.valueName(), cmd); err != nil {
		return fmt.Errorf("autostart: set windows run value: %w", err)
	}
	return nil
}
