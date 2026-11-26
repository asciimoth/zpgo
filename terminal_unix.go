//go:build aix || solaris || linux || darwin || freebsd || openbsd || netbsd || dragonfly

package zpgo

import (
	"os"

	"golang.org/x/sys/unix"
)

func sameOutputFile(a, b *os.File, infoA, infoB os.FileInfo) bool {
	if os.SameFile(infoA, infoB) {
		return true
	}
	if infoA.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	group := foregroundGroup(a)
	return group > 0 && group == foregroundGroup(b)
}

// The controlling terminal can also be opened as /dev/tty, a different inode.
// A foreground process group belongs to a single session and controlling tty.
func foregroundGroup(f *os.File) int {
	var group int
	inspectDescriptor(f, func(fd uintptr) {
		group, _ = unix.IoctlGetInt(int(fd), unix.TIOCGPGRP)
	})
	return group
}
