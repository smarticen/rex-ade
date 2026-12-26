package terminal

import "golang.org/x/sys/unix"

const getAttrs = unix.TCGETS
const setAttrs = unix.TCSETS
