//go:build windows

package tui

import (
	"os"

	"golang.org/x/sys/windows"
)

// IsTerminal reports whether f is connected to a Windows console.
func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}

// TerminalSize returns the current column/row dimensions for fd.
func TerminalSize(fd uintptr) (width, height int, ok bool) {
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(fd), &info); err != nil {
		return 0, 0, false
	}
	w := int(info.Window.Right-info.Window.Left) + 1
	h := int(info.Window.Bottom-info.Window.Top) + 1
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

// EnableRawMode configures console input for key/mouse events and returns a restore function.
func EnableRawMode(fd uintptr) (func(), error) {
	h := windows.Handle(fd)
	var oldMode uint32
	if err := windows.GetConsoleMode(h, &oldMode); err != nil {
		return func() {}, err
	}
	const enableVirtualTerminalInput = 0x0200
	newMode := (oldMode &^ (windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT)) | enableVirtualTerminalInput
	if err := windows.SetConsoleMode(h, newMode); err != nil {
		return func() {}, err
	}
	restored := false
	return func() {
		if !restored {
			restored = true
			_ = windows.SetConsoleMode(h, oldMode)
		}
	}, nil
}

// WatchResize is a no-op on Windows.
func WatchResize() (<-chan struct{}, func()) {
	return nil, func() {}
}
