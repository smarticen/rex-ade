package terminal

import (
	"os"
	"time"

	"golang.org/x/sys/windows"
)

func IsTerminal(f *os.File) bool {
	var mode uint32
	return f != nil && windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}

func TerminalSize(fd uintptr) (width, height int, ok bool) {
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(fd), &info); err != nil {
		return 0, 0, false
	}
	w, h := int(info.Window.Right-info.Window.Left)+1, int(info.Window.Bottom-info.Window.Top)+1
	return w, h, w > 0 && h > 0
}

func setMode(fd uintptr, enable, disable uint32) (func(), error) {
	h := windows.Handle(fd)
	var old uint32
	if err := windows.GetConsoleMode(h, &old); err != nil {
		return nil, err
	}
	if err := windows.SetConsoleMode(h, old&^disable|enable); err != nil {
		return nil, err
	}
	return func() { _ = windows.SetConsoleMode(h, old) }, nil
}

func enableRawMode(fd uintptr) (func(), error) {
	return setMode(fd, windows.ENABLE_VIRTUAL_TERMINAL_INPUT|windows.ENABLE_EXTENDED_FLAGS, windows.ENABLE_QUICK_EDIT_MODE|windows.ENABLE_ECHO_INPUT|windows.ENABLE_LINE_INPUT|windows.ENABLE_PROCESSED_INPUT)
}

func enableOutput(out *os.File) (func(), error) {
	// Defer wrapping until a printable character arrives. Positioning the
	// cursor after a full bottom row must not scroll the console.
	return setMode(out.Fd(), windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.ENABLE_PROCESSED_OUTPUT|windows.DISABLE_NEWLINE_AUTO_RETURN, 0)
}

func watchResize(out *os.File) (<-chan struct{}, func()) {
	resize := make(chan struct{}, 1)
	done := make(chan struct{})
	w, h, _ := TerminalSize(out.Fd())
	go func() {
		defer close(resize)
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				if nw, nh, ok := TerminalSize(out.Fd()); ok && (nw != w || nh != h) {
					w, h = nw, nh
					select {
					case resize <- struct{}{}:
					default:
					}
				}
			}
		}
	}()
	return resize, func() { close(done) }
}

func inputWaiter(f *os.File) (func() bool, func(<-chan struct{}), error) {
	wake, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, nil, err
	}
	input := windows.Handle(f.Fd())
	ready := func() bool {
		event, err := windows.WaitForMultipleObjects([]windows.Handle{wake, input}, false, windows.INFINITE)
		return err == nil && event == windows.WAIT_OBJECT_0+1
	}
	interrupt := func(stopped <-chan struct{}) {
		_ = windows.SetEvent(wake)
		_ = windows.CancelIoEx(input, nil)
		select {
		case <-stopped:
		case <-time.After(100 * time.Millisecond):
		}
		_ = windows.CloseHandle(wake)
	}
	return ready, interrupt, nil
}
