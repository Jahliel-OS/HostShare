//go:build windows

package tray

import (
	"context"
	"fmt"
	"log"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modUser32   = windows.NewLazySystemDLL("user32.dll")
	modShell32  = windows.NewLazySystemDLL("shell32.dll")
	modKernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW  = modUser32.NewProc("RegisterClassExW")
	procUnregisterClassW  = modUser32.NewProc("UnregisterClassW")
	procCreateWindowExW   = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow     = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW    = modUser32.NewProc("DefWindowProcW")
	procGetMessageW       = modUser32.NewProc("GetMessageW")
	procTranslateMessage  = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW  = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage   = modUser32.NewProc("PostQuitMessage")
	procPostMessageW      = modUser32.NewProc("PostMessageW")
	procLoadIconW         = modUser32.NewProc("LoadIconW")
	procCreatePopupMenu   = modUser32.NewProc("CreatePopupMenu")
	procDestroyMenu       = modUser32.NewProc("DestroyMenu")
	procAppendMenuW       = modUser32.NewProc("AppendMenuW")
	procTrackPopupMenu    = modUser32.NewProc("TrackPopupMenu")
	procSetForegroundWin  = modUser32.NewProc("SetForegroundWindow")
	procGetCursorPos      = modUser32.NewProc("GetCursorPos")
	procShellNotifyIconW  = modShell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW  = modKernel32.NewProc("GetModuleHandleW")
)

const (
	wmNull           = 0x0000
	wmDestroy        = 0x0002
	wmClose          = 0x0010
	wmCommand        = 0x0111
	wmApp            = 0x8000
	wmTrayCallback   = wmApp + 1
	wmTraySync       = wmApp + 2
	wmLButtonDblClk  = 0x0203
	wmRButtonUp      = 0x0205
	wmContextMenu    = 0x007B
	idiApplication   = 32512
	nimAdd           = 0x00000000
	nimModify        = 0x00000001
	nimDelete        = 0x00000002
	nifMessage       = 0x00000001
	nifIcon          = 0x00000002
	nifTip           = 0x00000004
	mfString         = 0x00000000
	mfSeparator      = 0x00000800
	mfChecked        = 0x00000008
	mfUnchecked      = 0x00000000
	tpmLeftAlign     = 0x0000
	tpmBottomAlign   = 0x0020
	tpmRightButton   = 0x0002
	tpmReturnCmd     = 0x0100
	tpmNonotify      = 0x0080
	cmdOpenConsole   = 1001
	cmdToggleAuto    = 1002
	cmdTogglePower   = 1003
	cmdQuit          = 1004
	trayIconUID      = 1
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct {
	x int32
	y int32
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type notifyIconDataW struct {
	cbSize           uint32
	hwnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uTimeoutOrVer    uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         windows.GUID
	hBalloonIcon     uintptr
}

var (
	winTrayMu        sync.RWMutex
	winTrayInstances = make(map[uintptr]*windowsTrayAdapter)
	winTrayWndProc   = syscall.NewCallback(trayWndProc)
)

type windowsTrayAdapter struct {
	mu      sync.Mutex
	state   State
	cb      Callbacks
	hwnd    uintptr
	hIcon   uintptr
	closed  bool
	closeCh chan struct{}
	once    sync.Once
}

func newPlatformAdapter(initial State, cb Callbacks) Adapter {
	return &windowsTrayAdapter{
		state:   initial,
		cb:      cb,
		closeCh: make(chan struct{}),
	}
}

func (t *windowsTrayAdapter) Run(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, err := windows.UTF16PtrFromString("HostShareTrayWindowClass")
	if err != nil {
		return fmt.Errorf("tray: class name utf16: %w", err)
	}
	hIcon, _, _ := procLoadIconW.Call(0, uintptr(idiApplication))

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   winTrayWndProc,
		hInstance:     hInst,
		hIcon:         hIcon,
		hIconSm:       hIcon,
		lpszClassName: className,
	}
	if atom, _, callErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		// Ignore ERROR_CLASS_ALREADY_EXISTS (1410) if recreated in same process.
		if callErr != syscall.Errno(1410) {
			return fmt.Errorf("tray: register window class: %w", callErr)
		}
	}
	defer func() {
		_, _, _ = procUnregisterClassW.Call(uintptr(unsafe.Pointer(className)), hInst)
	}()

	winTitle, _ := windows.UTF16PtrFromString("HostShare")
	hwnd, _, callErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(winTitle)),
		0, 0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("tray: create hidden window: %w", callErr)
	}

	t.mu.Lock()
	t.hwnd = hwnd
	t.hIcon = hIcon
	initialState := t.state
	t.mu.Unlock()

	winTrayMu.Lock()
	winTrayInstances[hwnd] = t
	winTrayMu.Unlock()
	defer func() {
		winTrayMu.Lock()
		delete(winTrayInstances, hwnd)
		winTrayMu.Unlock()
	}()

	t.applyIcon(nimAdd, initialState)
	defer t.deleteIcon()

	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			t.postClose()
		case <-t.closeCh:
			t.postClose()
		case <-stopWatch:
		}
	}()
	defer close(stopWatch)

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return nil
}

func (t *windowsTrayAdapter) UpdateState(state State) {
	t.mu.Lock()
	t.state = state
	hwnd := t.hwnd
	closed := t.closed
	t.mu.Unlock()
	if hwnd != 0 && !closed {
		_, _, _ = procPostMessageW.Call(hwnd, wmTraySync, 0, 0)
	}
}

func (t *windowsTrayAdapter) Close() {
	t.once.Do(func() {
		t.mu.Lock()
		t.closed = true
		t.mu.Unlock()
		close(t.closeCh)
		t.postClose()
	})
}

func (t *windowsTrayAdapter) postClose() {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}
}

func (t *windowsTrayAdapter) applyIcon(action uint32, st State) {
	t.mu.Lock()
	hwnd := t.hwnd
	hIcon := t.hIcon
	t.mu.Unlock()
	if hwnd == 0 {
		return
	}

	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hwnd = hwnd
	nid.uID = trayIconUID
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayCallback
	nid.hIcon = hIcon
	copyUTF16(nid.szTip[:], TooltipText(st))
	_, _, _ = procShellNotifyIconW.Call(uintptr(action), uintptr(unsafe.Pointer(&nid)))
}

func (t *windowsTrayAdapter) deleteIcon() {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd == 0 {
		return
	}
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hwnd = hwnd
	nid.uID = trayIconUID
	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func (t *windowsTrayAdapter) showContextMenu() {
	t.mu.Lock()
	hwnd := t.hwnd
	st := t.state
	t.mu.Unlock()
	if hwnd == 0 {
		return
	}

	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer func() {
		_, _, _ = procDestroyMenu.Call(hMenu)
	}()

	appendMenuItem(hMenu, mfString, cmdOpenConsole, "Open Host Console")
	autoFlags := uintptr(mfString | mfUnchecked)
	if st.AutostartEnabled {
		autoFlags = mfString | mfChecked
	}
	appendMenuItem(hMenu, autoFlags, cmdToggleAuto, "Start on OS Login")
	appendMenuItem(hMenu, mfString, cmdTogglePower, PowerMenuLabel(st.HostOnline))
	appendMenuItem(hMenu, mfSeparator, 0, "")
	appendMenuItem(hMenu, mfString, cmdQuit, "Quit")

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWin.Call(hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(
		hMenu,
		tpmLeftAlign|tpmBottomAlign|tpmRightButton|tpmReturnCmd|tpmNonotify,
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		hwnd,
		0,
	)
	_, _, _ = procPostMessageW.Call(hwnd, wmNull, 0, 0)
	if cmd != 0 {
		t.dispatchCommand(uint32(cmd), st)
	}
}

func (t *windowsTrayAdapter) dispatchCommand(cmd uint32, st State) {
	switch cmd {
	case cmdOpenConsole:
		if t.cb.OnOpenConsole != nil {
			go t.cb.OnOpenConsole()
		}
	case cmdToggleAuto:
		if t.cb.OnToggleAutostart != nil {
			next := !st.AutostartEnabled
			go func() {
				if err := t.cb.OnToggleAutostart(next); err != nil {
					log.Printf("tray: toggle autostart failed: %v", err)
				}
			}()
		}
	case cmdTogglePower:
		if t.cb.OnTogglePower != nil {
			nextOnline := !st.HostOnline
			go func() {
				if err := t.cb.OnTogglePower(nextOnline); err != nil {
					log.Printf("tray: toggle host power failed: %v", err)
				}
			}()
		}
	case cmdQuit:
		if t.cb.OnQuit != nil {
			go t.cb.OnQuit()
		}
	}
}

func trayWndProc(hwnd, uMsg, wParam, lParam uintptr) uintptr {
	winTrayMu.RLock()
	inst := winTrayInstances[hwnd]
	winTrayMu.RUnlock()

	switch uMsg {
	case wmTrayCallback:
		if inst != nil {
			switch lParam & 0xFFFF {
			case wmLButtonDblClk:
				if inst.cb.OnOpenConsole != nil {
					go inst.cb.OnOpenConsole()
				}
			case wmRButtonUp, wmContextMenu:
				inst.showContextMenu()
			}
		}
		return 0
	case wmTraySync:
		if inst != nil {
			inst.mu.Lock()
			st := inst.state
			inst.mu.Unlock()
			inst.applyIcon(nimModify, st)
		}
		return 0
	case wmCommand:
		if inst != nil {
			inst.mu.Lock()
			st := inst.state
			inst.mu.Unlock()
			inst.dispatchCommand(uint32(wParam&0xFFFF), st)
		}
		return 0
	case wmClose:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uMsg, wParam, lParam)
	return ret
}

func appendMenuItem(hMenu, flags, id uintptr, label string) {
	if label == "" {
		_, _, _ = procAppendMenuW.Call(hMenu, flags, id, 0)
		return
	}
	ptr, err := windows.UTF16PtrFromString(label)
	if err != nil {
		return
	}
	_, _, _ = procAppendMenuW.Call(hMenu, flags, id, uintptr(unsafe.Pointer(ptr)))
}

func copyUTF16(dst []uint16, s string) {
	encoded, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	if len(encoded) > len(dst) {
		encoded = encoded[:len(dst)]
		encoded[len(dst)-1] = 0
	}
	copy(dst, encoded)
}
