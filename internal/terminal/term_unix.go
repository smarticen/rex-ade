//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package terminal

import (
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), getAttrs)
	return err == nil
}

func TerminalSize(fd uintptr) (width, height int, ok bool) {
	size, err := unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ)
	if err != nil || size.Col == 0 || size.Row == 0 {
		return 0, 0, false
	}
	return int(size.Col), int(size.Row), true
}

func enableRawMode(fd uintptr) (func(), error) {
	orig, err := unix.IoctlGetTermios(int(fd), getAttrs)
	if err != nil {
		return nil, err
	}
	raw := *orig
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Cc[unix.VMIN], raw.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(int(fd), setAttrs, &raw); err != nil {
		return nil, err
	}
	return func() { _ = unix.IoctlSetTermios(int(fd), setAttrs, orig) }, nil
}

func enableOutput(*os.File) (func(), error) { return func() {}, nil }

func watchResize(_ *os.File) (<-chan struct{}, func()) {
	sig := make(chan os.Signal, 1)
	resize := make(chan struct{}, 1)
	done := make(chan struct{})
	signal.Notify(sig, syscall.SIGWINCH)
	go func() {
		defer close(resize)
		for {
			select {
			case <-done:
				return
			case <-sig:
				select {
				case resize <- struct{}{}:
				default:
				}
			}
		}
	}()
	return resize, func() { signal.Stop(sig); close(done) }
}

// Closing the write end wakes poll immediately. Idle screens never spin, and
// stopping a reader cannot change the flags of the shell's stdin descriptor.
func inputWaiter(f *os.File) (func() bool, func(<-chan struct{}), error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	poll := []unix.PollFd{
		{Fd: int32(f.Fd()), Events: unix.POLLIN},
		{Fd: int32(r.Fd()), Events: unix.POLLIN},
	}
	ready := func() bool {
		for {
			_, err := unix.Poll(poll, -1)
			if err != unix.EINTR {
				return err == nil && poll[1].Revents == 0 && poll[0].Revents&unix.POLLIN != 0
			}
		}
	}
	interrupt := func(stopped <-chan struct{}) {
		w.Close()
		<-stopped
		r.Close()
	}
	return ready, interrupt, nil
}
