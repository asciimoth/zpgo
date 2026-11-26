package zpgo

import (
	"os"

	"golang.org/x/sys/windows"
	"golang.org/x/term"
)

var compareObjectHandles = windows.NewLazySystemDLL("kernelbase.dll").NewProc("CompareObjectHandles")

func sameOutputFile(a, b *os.File, infoA, infoB os.FileInfo) bool {
	mode := infoA.Mode()
	if mode&(os.ModeNamedPipe|os.ModeCharDevice) == 0 {
		return os.SameFile(infoA, infoB)
	}
	// Windows file IDs do not distinguish pipes or character devices.
	// Separate console handles can still write to the same screen.
	shared := true
	inspectDescriptor(a, func(first uintptr) {
		inspectDescriptor(b, func(second uintptr) {
			if mode&os.ModeCharDevice != 0 && term.IsTerminal(int(first)) && term.IsTerminal(int(second)) {
				return
			}
			if compareObjectHandles.Find() == nil {
				same, _, _ := compareObjectHandles.Call(first, second)
				shared = same != 0
			}
		})
	})
	return shared
}
