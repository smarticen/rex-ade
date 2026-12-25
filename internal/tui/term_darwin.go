//go:build darwin || freebsd || openbsd || netbsd || dragonfly

package tui

import (
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

// IsTerminal reports whether f is connected to a terminal.
func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	_, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	return err == nil
}

// TerminalSize returns the current column/row dimensions for fd.
func TerminalSize(fd uintptr) (width, height int, ok bool) {
	ws, err := unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 || ws.Row == 0 {
		return 0, 0, false
	}
	return int(ws.Col), int(ws.Row), true
}

// EnableRawMode switches fd into raw input mode and returns a restore function.
func EnableRawMode(fd uintptr) (func(), error) {
	oldState, err := unix.IoctlGetTermios(int(fd), unix.TIOCGETA)
	if err != nil {
		return func() {}, err
	}
	raw := *oldState
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(int(fd), unix.TIOCSETA, &raw); err != nil {
		return func() {}, err
	}
	restored := false
	return func() {
		if !restored {
			restored = true
			_ = unix.IoctlSetTermios(int(fd), unix.TIOCSETA, oldState)
		}
	}, nil
}

// WatchResize emits on SIGWINCH until the returned stop function is called.
func WatchResize() (<-chan struct{}, func()) {
	sigCh := make(chan os.Signal, 1)
	outCh := make(chan struct{}, 1)
	signal.Notify(sigCh, syscall.SIGWINCH)
	done := make(chan struct{})
	go func() {
		defer close(outCh)
		for {
			select {
			case <-done:
				return
			case <-sigCh:
				select {
				case outCh <- struct{}{}:
				default:
				}
			}
		}
	}()
	return outCh, func() {
		signal.Stop(sigCh)
		close(done)
	}
}
