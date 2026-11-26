package zpgo

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var compareObjectHandles = windows.NewLazySystemDLL("kernelbase.dll").NewProc("CompareObjectHandles")
var ntQueryObject = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryObject")

func isOutputTerminal(fd uintptr) bool {
	var mode uint32
	const ansi = windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING
	handle := windows.Handle(fd)
	if windows.GetConsoleMode(handle, &mode) != nil || mode&ansi != ansi {
		return false
	}
	// Input handles can have the same mode bits as output handles.
	var screen windows.ConsoleScreenBufferInfo
	if windows.GetConsoleScreenBufferInfo(handle, &screen) != nil {
		return false
	}
	// An empty console write can succeed on a read-only handle. Query the
	// access granted to this handle without changing the screen buffer.
	const objectBasicInformation = 0
	var info struct { // PUBLIC_OBJECT_BASIC_INFORMATION
		attributes, grantedAccess, handleCount, pointerCount uint32
		reserved                                             [10]uint32
	}
	status, _, _ := ntQueryObject.Call(fd, objectBasicInformation,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), 0)
	return status == 0 && info.grantedAccess&windows.FILE_WRITE_DATA != 0
}

func sameOutputFile(a, b *os.File, infoA, infoB os.FileInfo) bool {
	mode := infoA.Mode()
	if mode&(os.ModeNamedPipe|os.ModeCharDevice) == 0 {
		return os.SameFile(infoA, infoB)
	}
	// Pipes and console buffers can have identical file IDs. Duplicated
	// handles refer to the same kernel object, even with different access.
	var shared bool
	inspectDescriptor(a, func(first uintptr) {
		inspectDescriptor(b, func(second uintptr) {
			if first == second {
				shared = true
			} else if compareObjectHandles.Find() == nil {
				same, _, _ := compareObjectHandles.Call(first, second)
				shared = same != 0
			}
		})
	})
	return shared
}
