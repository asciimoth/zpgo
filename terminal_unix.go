//go:build aix || solaris || linux || darwin || freebsd || openbsd || netbsd || dragonfly

package zpgo

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

func isOutputTerminal(fd uintptr) bool {
	if !term.IsTerminal(int(fd)) {
		return false
	}
	// A terminal opened for input or ioctl calls also passes IsTerminal.
	flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
	mode := flags & unix.O_ACCMODE
	return err == nil && (mode == unix.O_WRONLY || mode == unix.O_RDWR)
}

func sameOutputFile(a, b *os.File, infoA, infoB os.FileInfo) bool {
	// OpenBSD and NetBSD leave both identity fields zero for anonymous
	// pipes. SameFile would match every such pipe. sharesOutput already
	// handles writes through the same *os.File.
	if infoA.Mode()&os.ModeNamedPipe != 0 {
		stat := infoA.Sys().(*syscall.Stat_t)
		if stat.Dev == 0 && stat.Ino == 0 {
			return false
		}
	}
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
