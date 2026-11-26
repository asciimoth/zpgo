package zpgo

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsOutputTerminal(t *testing.T) {
	input, err := os.Open("CONIN$")
	if err != nil {
		t.Skipf("console unavailable: %v", err)
	}
	defer input.Close()
	if isOutputTerminal(input.Fd()) {
		t.Fatal("selected the console input buffer for output")
	}

	// Use a private screen buffer so mode changes do not affect the terminal.
	create := windows.NewLazySystemDLL("kernel32.dll").NewProc("CreateConsoleScreenBuffer")
	const consoleTextmodeBuffer = 1
	fd, _, err := create.Call(windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, 0, consoleTextmodeBuffer, 0)
	handle := windows.Handle(fd)
	if handle == windows.InvalidHandle {
		t.Fatal(err)
	}
	display := os.NewFile(fd, "private screen buffer")
	defer display.Close()

	active, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	renderer := newTreeRenderer(RendererOptions{Writer: display})
	if renderer.sharesOutput(active) {
		t.Fatal("private and active screen buffers share output")
	}

	if err := windows.SetConsoleMode(handle, windows.ENABLE_PROCESSED_OUTPUT); err != nil {
		t.Fatal(err)
	}
	if isOutputTerminal(fd) {
		t.Fatal("selected a screen buffer without virtual terminal processing")
	}
	const ansi = windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING
	if err := windows.SetConsoleMode(handle, ansi); err == windows.ERROR_INVALID_PARAMETER {
		t.Skip("console does not support virtual terminal processing")
	} else if err != nil {
		t.Fatal(err)
	}
	if !isOutputTerminal(fd) {
		t.Fatal("skipped a writable screen buffer with virtual terminal processing")
	}

	process := windows.CurrentProcess()
	var readOnly windows.Handle
	if err := windows.DuplicateHandle(process, handle, process, &readOnly, windows.GENERIC_READ, false, 0); err != nil {
		t.Fatal(err)
	}
	alias := os.NewFile(uintptr(readOnly), "read-only duplicate")
	defer alias.Close()
	if !renderer.sharesOutput(alias) {
		t.Fatal("duplicate handle lost its screen buffer identity")
	}
	var mode uint32
	if err := windows.GetConsoleMode(readOnly, &mode); err != nil || mode&ansi != ansi {
		t.Fatalf("read-only screen buffer mode = %#x, error = %v", mode, err)
	}
	if isOutputTerminal(uintptr(readOnly)) {
		t.Fatal("selected a read-only screen buffer")
	}
}
