//go:build linux

package zpgo

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRendererTerminalDimensions(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("pseudo-terminal unavailable: %v", err)
	}
	defer master.Close()
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	number, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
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
