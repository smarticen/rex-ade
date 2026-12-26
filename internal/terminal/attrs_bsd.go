//go:build darwin || freebsd || openbsd || netbsd || dragonfly

package terminal

import "golang.org/x/sys/unix"

const getAttrs = unix.TIOCGETA
const setAttrs = unix.TIOCSETA
