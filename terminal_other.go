//go:build !windows && !aix && !solaris && !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package zpgo

import "os"

func sameOutputFile(_, _ *os.File, infoA, infoB os.FileInfo) bool {
	return os.SameFile(infoA, infoB)
}
