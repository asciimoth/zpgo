package zpgo

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// Check the output contract independently of the label sanitizer. Only frame
// separators may contain controls; labels must not introduce terminal commands.
func checkFrame(t testing.TB, frame string, lines, width, limit int) {
	t.Helper()
	if !utf8.ValidString(frame) || lines < 0 || lines > max(0, limit) || lines > MaxNodes {
		t.Fatalf("invalid frame: lines=%d limit=%d, %q", lines, limit, frame)
	}
	if frame == "" {
		if lines != 0 {
			t.Fatal("empty frame with nonzero line count")
		}
		return
	}
	if !strings.HasSuffix(frame, "\r\n") {
		t.Fatal("frame does not end at the start of a line")
	}
	rows := strings.Split(strings.TrimSuffix(frame, "\r\n"), "\r\n")
	if len(rows) != lines {
		t.Fatalf("label added a row: got %d, want %d", len(rows), lines)
	}
	for _, row := range rows {
		if uniseg.StringWidth(row) > max(0, width) {
			t.Fatalf("line exceeds %d cells: %q", width, row)
		}
		for _, r := range row {
			if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' ||
				(unicode.Is(unicode.Cf, r) && r != '\u200d') {
				t.Fatalf("unsafe character U+%04X in %q", r, row)
			}
		}
	}
}

func hostileLabels() []string {
	return []string{
		"", "\x00hidden", "before\x00after",
		"\x1b[2J\x1b[Hclear screen", "\x1b[?25lhide cursor",
		"\x1b]52;c;Y2xpcGJvYXJk\a", "\x1b]8;;https://example.invalid\x1b\\link\x1b]8;;\x1b\\",
		"\x1bPpayload\x1b\\", "\x9b2J\x9dtitle\x9c", "\u009b2J\u009dtitle\u009c",
		"\rrewrite\nnew row\t\b\v\f\x7f", "\u2028line\u2029paragraph",
		"\u202ereversed\u202c\u2066isolated\u2069", "\u200b\u200e\u200f\ufeff\u00ad",
		"\xff\xfe\xc0\xaf\xed\xa0\x80\xf4\x90\x80\x80\xe2\x82",
		"café 界 e\u0301 👩‍💻 🇬🇪 1️⃣", "\u0301\u200d\ufe0fleading marks",
		strings.Repeat("\u0301", 120), strings.Repeat("long label 界", 1000),
	}
}

func TestRendererHostileLabels(t *testing.T) {
	for index, name := range hostileLabels() {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			for _, size := range []int{40, 120} {
				// Exercise the public local-node path, including name truncation.
				var out bytes.Buffer
				p := localReporter(t, &out, Options{Manual: true, RootName: name, NameSize: size})
				n := p.Root().Start(name, 1)
				n.SetName(name)
				n.CompleteOne()
				if err := p.Flush(); err != nil {
					t.Fatal(err)
				}
				checkFrame(t, out.String(), 2, 79, 23)
				if len(p.root.s.record.name) > size || strings.ContainsRune(p.root.s.record.name, 0) {
					t.Fatal("local name exceeded protocol bounds")
				}
				if err := p.Close(); err != nil {
					t.Fatal(err)
				}
			}
			for _, fira := range []bool{false, true} {
				records := []record{{name: wireName(name, 120), parent: 255}}
				for _, width := range []int{0, 1, 2, 8, 20, 80, math.MaxInt} {
					frame, lines := renderTree(records, width, 1, math.MaxUint64, fira)
					checkFrame(t, frame, lines, width, 1)
				}
			}
		})
	}
}

func TestRenderTreeInvalidRecords(t *testing.T) {
	cases := [][]record{
		nil, {{parent: 0}}, {{parent: 255}, {parent: 255}},
		{{parent: 255}, {parent: 254}}, {{parent: 255}, {parent: 1}},
		{{parent: 255}, {parent: 2}, {parent: 1}},
		{{parent: 255}, {parent: 0}, {parent: 3}, {parent: 2}},
		{{parent: 255, total: math.MaxUint32}}, make([]record, MaxNodes+1),
	}
	for i, records := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			frame, lines := renderTree(records, 80, math.MaxInt, 0, false)
			if frame != "" || lines != 0 {
				t.Fatalf("invalid tree produced a frame: %q", frame)
			}
		})
	}
}

func TestRenderTreeMaximumShapes(t *testing.T) {
	for _, shape := range []string{"deep", "wide", "forward"} {
		records := make([]record, MaxNodes)
		for i := range records {
			parent := byte(0)
			switch {
			case i == 0:
				parent = 255
			case shape == "deep":
				parent = byte(i - 1)
			case shape == "forward" && i < MaxNodes-1:
				parent = byte(i + 1)
			}
			records[i] = record{name: fmt.Sprintf("node-%03d", i), parent: parent, completed: math.MaxUint32, total: math.MaxUint32 - 1}
		}
		before := append([]record(nil), records...)
		for _, fira := range []bool{false, true} {
			for _, width := range []int{math.MinInt, 0, 1, 2, 79, 1024, math.MaxInt} {
				for _, limit := range []int{math.MinInt, 0, 1, 23, MaxNodes, math.MaxInt} {
					frame, lines := renderTree(records, width, limit, math.MaxUint64, fira)
					checkFrame(t, frame, lines, width, limit)
					if width > 0 && limit > 0 && lines != min(limit, MaxNodes) {
						t.Fatalf("%s: lost nodes: %d", shape, lines)
					}
				}
			}
		}
		if !reflect.DeepEqual(before, records) {
			t.Fatal("render changed input records")
		}
	}
}

func TestRendererDimensions(t *testing.T) {
	for _, opts := range []RendererOptions{
		{Writer: io.Discard}, {Writer: io.Discard, Width: 12},
		{Writer: io.Discard, Height: 8}, {Writer: io.Discard, Width: math.MaxInt, Height: math.MaxInt},
	} {
		r := newTreeRenderer(opts)
		width, height := r.size()
		wantWidth, wantHeight := opts.Width, opts.Height
		if wantWidth == 0 {
			wantWidth = 80
		}
		if wantHeight == 0 {
			wantHeight = 24
		}
		if width != wantWidth || height != wantHeight {
			t.Fatalf("dimensions %dx%d, want %dx%d", width, height, wantWidth, wantHeight)
		}
	}
	if r := newTreeRenderer(RendererOptions{}); r.opts.Writer != os.Stderr {
		t.Fatal("default output is not stderr")
	}
	file, err := os.CreateTemp(t.TempDir(), "output")
	if err != nil {
		t.Fatal(err)
	}
	r := newTreeRenderer(RendererOptions{Writer: file})
	if w, h := r.size(); w != 80 || h != 24 {
		t.Fatalf("nonterminal dimensions: %d %d", w, h)
	}
	_ = file.Close()
	if w, h := r.size(); w != 80 || h != 24 {
		t.Fatalf("closed file dimensions: %d %d", w, h)
	}
}

func TestRendererTinyAndChangingDimensions(t *testing.T) {
	for _, dims := range [][2]int{{1, 1}, {1, 24}, {80, 1}, {2, 2}} {
		var out bytes.Buffer
		r := newTreeRenderer(RendererOptions{Writer: &out, Width: dims[0], Height: dims[1]})
		records := []record{{name: "root", parent: 255}, {name: "child", parent: 0}}
		if err := r.draw(records); err != nil {
			t.Fatal(err)
		}
		checkFrame(t, out.String(), r.lines, dims[0]-1, dims[1]-1)
		if dims[0] == 1 || dims[1] == 1 {
			if err := r.clear(); err != nil || out.Len() != 0 {
				t.Fatal("tiny display was not silent")
			}
		}
	}
	var out bytes.Buffer
	r := newTreeRenderer(RendererOptions{Writer: &out, Width: 80, Height: 24})
	records := []record{{name: "root", parent: 255}, {name: "child", parent: 0}}
	_ = r.draw(records)
	out.Reset()
	r.opts.Width, r.opts.Height = 1, 1
	_ = r.draw(records)
	if out.String() != "\r\x1b[J" {
		t.Fatalf("one-row cleanup: %q", out.String())
	}
	out.Reset()
	r.opts.Width, r.opts.Height = 80, 24
	_ = r.draw(records)
	checkFrame(t, out.String(), 2, 79, 23)
	out.Reset()
	_ = r.draw(records[:1])
	if !strings.HasPrefix(out.String(), "\r\x1b[2A\x1b[J") {
		t.Fatalf("old rows not cleared: %q", out.String())
	}
}

type unusualWriter struct {
	n     int
	err   error
	calls int
}

func (w *unusualWriter) Write(p []byte) (int, error) { w.calls++; return w.n, w.err }

func TestRendererUnusualWriterResults(t *testing.T) {
	failure := errors.New("write failed")
	for _, n := range []int{-1, 0, 1, math.MaxInt} {
		for _, writeErr := range []error{nil, failure} {
			w := &unusualWriter{n: n, err: writeErr}
			p := localReporter(t, w, Options{Manual: true})
			want := writeErr
			if want == nil {
				want = io.ErrShortWrite
			}
			if err := p.Flush(); !errors.Is(err, want) {
				t.Fatalf("write %d: %v", n, err)
			}
			if !errors.Is(p.Close(), want) || p.Enabled() || w.calls != 1 {
				t.Fatal("failed writer reused")
			}
		}
	}
}

func TestRendererOwnsNoOutputFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "render")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p := localReporter(t, f, Options{Manual: true, RootName: "root"})
	if err := p.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("caller still owns this file"); err != nil {
		t.Fatal(err)
	}
	p = localReporter(t, f, Options{Manual: true})
	_ = f.Close()
	if err := p.Flush(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed file: %v", err)
	}
}

func TestRendererAutomaticFailureStops(t *testing.T) {
	failure := errors.New("broken display")
	w := &unusualWriter{err: failure}
	p := localReporter(t, w, Options{RefreshInterval: time.Millisecond})
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		t.Fatal("renderer goroutine did not stop after output failure")
	}
	if !errors.Is(p.Close(), failure) || p.Enabled() || w.calls != 1 {
		t.Fatal("automatic failure was not retained")
	}
}
