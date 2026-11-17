//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package zpgo

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"syscall"
	"testing"
)

func testChildPipe(t testing.TB) (*childPipe, *os.File) {
	t.Helper()
	r, w, err := progressPipe()
	if err != nil {
		t.Fatal(err)
	}
	c := &childPipe{pipe: r}
	t.Cleanup(func() { c.close(); _ = w.Close() })
	return c, w
}

func feedChild(t testing.TB, c *childPipe, w *os.File, data []byte, size, chunk int) {
	t.Helper()
	for len(data) > 0 && c.pipe != nil {
		next := data[:min(len(data), chunk)]
		n, err := syscall.Write(int(w.Fd()), next)
		if err != nil || n != len(next) {
			t.Fatalf("feed child: n=%d err=%v", n, err)
		}
		data = data[n:]
		c.read(size)
		if len(c.pending) >= 1+MaxNodes*(9+size) {
			t.Fatal("partial report exceeded maximum packet size")
		}
	}
}

func TestChildRejectsAllInvalidNodeCounts(t *testing.T) {
	for _, size := range []int{40, 120} {
		for _, count := range []byte{0, 254, 255} {
			c, w := testChildPipe(t)
			feedChild(t, c, w, []byte{count}, size, 1)
			if c.pipe != nil || len(c.pending) != 0 || len(c.snapshot) != 0 {
				t.Fatal("invalid count was retained")
			}
		}
	}
}

func TestChildReportsTruncatedAtEveryByte(t *testing.T) {
	for _, size := range []int{40, 120} {
		good := []record{{name: "previous", parent: 255}}
		newer := encode([]record{{name: "new", parent: 255}, {name: "new leaf", parent: 0}}, size)
		for end := 0; end < len(newer); end++ {
			c, w := testChildPipe(t)
			feedChild(t, c, w, append(encode(good, size), newer[:end]...), size, 512)
			_ = w.Close()
			c.read(size)
			if c.pipe != nil || c.pending != nil || !reflect.DeepEqual(c.snapshot, good) {
				t.Fatalf("size=%d end=%d: partial packet changed last valid report", size, end)
			}
			// Close promptly instead of accumulating descriptors until cleanup.
			c.close()
		}
	}
}

func TestChildInvalidReportCannotBeReplacedByLaterData(t *testing.T) {
	for _, size := range []int{40, 120} {
		good := []record{{name: "last valid", parent: 255}}
		for _, bad := range [][]record{
			{{parent: 0}}, {{parent: 255}, {parent: 255}},
			{{parent: 255}, {parent: 2}, {parent: 1}},
			{{parent: 255}, {parent: 0}, {parent: 2}},
			{{parent: 255, total: math.MaxUint32}},
		} {
			c, w := testChildPipe(t)
			stream := append(encode(good, size), encode(bad, size)...)
			stream = append(stream, encode([]record{{name: "must not recover", parent: 255}}, size)...)
			feedChild(t, c, w, stream, size, 512)
			if c.pipe != nil || c.pending != nil || !reflect.DeepEqual(c.snapshot, good) {
				t.Fatal("invalid report did not close the pipe and preserve the last valid report")
			}
			c.read(size)
			if !reflect.DeepEqual(c.snapshot, good) {
				t.Fatal("read after failure changed report")
			}
		}
	}
}

func TestChildMaximumReportsAndBursts(t *testing.T) {
	for _, size := range []int{40, 120} {
		c, w := testChildPipe(t)
		for report := 0; report < 3; report++ {
			records := make([]record, MaxNodes)
			for i := range records {
				records[i] = record{name: fmt.Sprintf("report-%d-node-%d", report, i), parent: byte(i - 1), completed: math.MaxUint32, total: math.MaxUint32 - 1}
			}
			feedChild(t, c, w, encode(records, size), size, 512)
			if !reflect.DeepEqual(c.snapshot, records) {
				t.Fatal("large fragmented report was lost")
			}
		}
		// Multiple complete reports and part of the next arrive in one read.
		last := []record{{name: "newest", parent: 255}}
		burst := append(encode([]record{{name: "older", parent: 255}}, size), encode(last, size)...)
		burst = append(burst, 1, 0, 0)
		feedChild(t, c, w, burst, size, 512)
		if !reflect.DeepEqual(c.snapshot, last) || len(c.pending) != 3 {
			t.Fatal("burst did not retain newest complete report")
		}
		_ = w.Close()
		c.read(size)
		if !reflect.DeepEqual(c.snapshot, last) || c.pending != nil {
			t.Fatal("EOF lost final complete report")
		}
	}
}

func TestRendererUntrustedChildIsolation(t *testing.T) {
	for _, size := range []int{40, 120} {
		for _, fira := range []bool{false, true} {
			var out bytes.Buffer
			p := localReporter(t, &out, Options{Manual: true, NameSize: size, RootName: "root"})
			p.renderer.fira = fira
			bad := p.Root().Start("bad child", 0)
			good := p.Root().Start("good child", 0)
			badPipe, badWriter := testChildPipe(t)
			goodPipe, goodWriter := testChildPipe(t)
			bad.s.child, good.s.child = badPipe, goodPipe
			for _, name := range hostileLabels() {
				packet := encode([]record{{name: wireName(name, size), parent: 255}, {name: "imported", parent: 0}}, size)
				feedChild(t, badPipe, badWriter, packet, size, 512)
				frame, lines := renderTree(p.snapshotRecords(), 79, 23, 0, fira)
				checkFrame(t, frame, lines, 79, 23)
			}
			feedChild(t, badPipe, badWriter, []byte{255}, size, 1)
			feedChild(t, goodPipe, goodWriter, encode([]record{{name: "healthy", completed: 3, total: 5, parent: 255}}, size), size, 512)
			if err := p.Flush(); err != nil || !p.Enabled() || p.Err() != nil {
				t.Fatalf("child failure disabled parent: %v", err)
			}
			checkFrame(t, out.String(), 4, 79, 23)
			if !strings.Contains(out.String(), "healthy") || !strings.Contains(out.String(), "3/5") {
				t.Fatal("healthy sibling stopped updating")
			}
			bad.End()
			if badPipe.pipe != nil {
				t.Fatal("ended branch retained its pipe")
			}
			if err := p.Close(); err != nil || goodPipe.pipe != nil {
				t.Fatalf("close failed to release children: %v", err)
			}
		}
	}
}

func TestRendererFailureClosesChildPipes(t *testing.T) {
	w := &unusualWriter{}
	p := localReporter(t, w, Options{Manual: true})
	n := p.Root().Start("child", 0)
	c, _ := testChildPipe(t)
	n.s.child = c
	if err := p.Flush(); err == nil {
		t.Fatal("short output write succeeded")
	}
	if c.pipe != nil || n.s.active || p.Enabled() {
		t.Fatal("output failure left child resources active")
	}
}

func FuzzChildReports(f *testing.F) {
	for _, size := range []int{40, 120} {
		good := encode([]record{{name: "root", parent: 255}, {name: "\x1b[2J\xff", parent: 0}}, size)
		f.Add(good, size == 120, uint8(1))
		f.Add(append(append([]byte(nil), good...), good...), size == 120, uint8(255))
		f.Add(append(append([]byte(nil), good...), 255), size == 120, uint8(7))
	}
	f.Add([]byte{0}, false, uint8(1))
	f.Fuzz(func(t *testing.T, stream []byte, modern bool, chunk uint8) {
		if len(stream) > 2*(1+MaxNodes*(9+DefaultNameSize)) {
			return
		}
		size := LegacyNameSize
		if modern {
			size = DefaultNameSize
		}
		var want []record
		// Parse whole packets as a reference; feed the actual pipe in arbitrary
		// fragments, then close it to discard any incomplete trailing packet.
		remaining := stream
		for len(remaining) > 0 {
			count := int(remaining[0])
			if count == 0 || count > MaxNodes {
				break
			}
			length := 1 + count*(9+size)
			if len(remaining) < length {
				break
			}
			records, ok := decode(remaining[:length], size)
			if !ok {
				break
			}
			want = records
			remaining = remaining[length:]
		}
		c, w := testChildPipe(t)
		feedChild(t, c, w, stream, size, int(chunk)+1)
		_ = w.Close()
		c.read(size)
		if c.pipe != nil || c.pending != nil || !reflect.DeepEqual(c.snapshot, want) {
			t.Fatal("fragmentation changed accepted reports")
		}
		frame, lines := renderTree(c.snapshot, 79, 23, 0, modern)
		checkFrame(t, frame, lines, 79, 23)
	})
}
