//go:build linux

package zpgo

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func openTestTerminal(t *testing.T) *os.File {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("pseudo-terminal unavailable: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	number, err := unix.IoctlGetUint32(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slave.Close() })
	return slave
}

func TestNewAutoTerminal(t *testing.T) {
	stdoutTTY, stderrTTY := openTestTerminal(t), openTestTerminal(t)
	openStderr := func(mode int) *os.File {
		t.Helper()
		f, err := os.OpenFile(stderrTTY.Name(), mode|syscall.O_NOCTTY, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	readOnly, writeOnly := openStderr(os.O_RDONLY), openStderr(os.O_WRONLY)
	ioctlOnly := openStderr(unix.O_ACCMODE) // Linux access mode 3 permits only ioctl calls.
	file := outputFile(t)
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	withoutProgressEnv(t)

	for _, tc := range []struct {
		name           string
		stdout, stderr *os.File
		optOut         string
		wantDisplay    *os.File
	}{
		{"redirected", file, file, "", nil},
		{"null device", stdoutTTY, null, "", stdoutTTY},
		{"stdout", stdoutTTY, file, "", stdoutTTY},
		{"read-only stderr", stdoutTTY, readOnly, "", stdoutTTY},
		{"read-only terminal only", file, readOnly, "", nil},
		{"ioctl-only stderr", stdoutTTY, ioctlOnly, "", stdoutTTY},
		{"stderr", file, writeOnly, "", writeOnly},
		{"both", stdoutTTY, stderrTTY, "", stderrTTY},
		{"opt out", stdoutTTY, stderrTTY, "1", nil},
		{"other opt out value", stdoutTTY, stderrTTY, "true", stderrTTY},
	} {
		t.Run(tc.name, func(t *testing.T) {
			captureStreams(t, tc.stdout, tc.stderr)
			t.Setenv("ZPG_NO_PROGRESS", tc.optOut)
			p, err := NewAuto()
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if err := p.Flush(); err != nil {
				t.Fatal(err)
			}
			if p.Enabled() != (tc.wantDisplay != nil) {
				t.Fatalf("expected display on %v", tc.wantDisplay)
			}
			if tc.wantDisplay != nil {
				p.mu.Lock()
				defer p.mu.Unlock()
				if p.renderer == nil || p.renderer.opts.Writer != tc.wantDisplay {
					t.Errorf("expected display on %s", tc.wantDisplay.Name())
				}
			}
		})
	}

	captureStreams(t, stdoutTTY, stderrTTY)
	t.Setenv("ZPG_NO_PROGRESS", "")
	for _, parent := range []string{"", "invalid", strconv.Itoa(int(file.Fd()))} {
		t.Setenv("ZIG_PROGRESS", parent)
		p, err := NewAuto()
		if err != nil {
			t.Fatal(err)
		}
		if p.Enabled() {
			t.Errorf("unusable parent %q enabled local rendering", parent)
		}
		_ = p.Close()
	}
}

func TestRendererControllingTerminalAlias(t *testing.T) {
	if os.Getenv("ZPGO_TEST_TTY_ALIAS") == "1" {
		alias, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer alias.Close()
		r := newTreeRenderer(RendererOptions{Writer: os.Stdin})
		if !r.sharesOutput(alias) {
			t.Fatal("renderer failed to recognize its controlling terminal")
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRendererControllingTerminalAlias$")
	cmd.Env = append(os.Environ(), "ZPGO_TEST_TTY_ALIAS=1")
	cmd.Stdin = openTestTerminal(t)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("tty alias: %v\n%s", err, out)
	}
}

func TestRendererTerminalDimensions(t *testing.T) {
	slave := openTestTerminal(t)
	for _, size := range [][2]uint16{{80, 24}, {12, 5}, {1, 1}, {0, 0}} {
		if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: size[0], Row: size[1]}); err != nil {
			t.Fatal(err)
		}
		for _, explicit := range [][2]int{{0, 0}, {9, 0}, {0, 7}, {9, 7}} {
			r := newTreeRenderer(RendererOptions{Writer: slave, Width: explicit[0], Height: explicit[1]})
			want := explicit
			for i := range want {
				if want[i] == 0 {
					want[i] = int(size[i])
				}
			}
			if want[0] == 0 {
				want[0] = 80
			}
			if want[1] == 0 {
				want[1] = 24
			}
			if w, h := r.size(); w != want[0] || h != want[1] {
				t.Fatalf("size=%v explicit=%v: got %dx%d want %v", size, explicit, w, h, want)
			}
		}
	}
}

func TestOutputPreservesTerminalFlags(t *testing.T) {
	flags := func(f *os.File) int {
		t.Helper()
		raw, err := f.SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		var value int
		var flagErr error
		if err := raw.Control(func(fd uintptr) {
			value, flagErr = unix.FcntlInt(fd, unix.F_GETFL, 0)
		}); err != nil || flagErr != nil {
			t.Fatalf("read descriptor flags: %v, %v", err, flagErr)
		}
		return value
	}
	display, stream := openTestTerminal(t), openTestTerminal(t)
	displayFlags, streamFlags := flags(display), flags(stream)
	p := localReporter(t, display, Options{Manual: true})
	p.renderer.opts.Width, p.renderer.opts.Height = 0, 0
	if _, err := p.writeOutput(stream, []byte("message\n")); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := flags(stream); got != streamFlags {
		t.Errorf("stream flags changed from %#x to %#x", streamFlags, got)
	}
	if got := flags(display); got != displayFlags {
		t.Errorf("display flags changed from %#x to %#x", displayFlags, got)
	}
}
