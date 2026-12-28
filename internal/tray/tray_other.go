//go:build !windows

package tray

func newPlatformAdapter(initial State, cb Callbacks) Adapter {
	return newHeadlessAdapter(initial, cb)
}
