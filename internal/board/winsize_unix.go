//go:build !windows

package board

import (
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

func terminalSize(fd uintptr) (width, height int, ok bool) {
	ws, err := unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 || ws.Row == 0 {
		return 0, 0, false
	}
	return int(ws.Col), int(ws.Row), true
}

func isTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	_, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	return err == nil
}

func watchResize() (<-chan struct{}, func()) {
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
