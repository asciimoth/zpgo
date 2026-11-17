package zpgo

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

func withoutProgressEnv(t *testing.T) {
	t.Helper()
	t.Setenv("ZIG_PROGRESS", "") // Restore the original value at cleanup.
	if err := os.Unsetenv("ZIG_PROGRESS"); err != nil {
		t.Fatal(err)
	}
}

func localReporter(t *testing.T, writer io.Writer, opts Options) *Progress {
	t.Helper()
	withoutProgressEnv(t)
	t.Setenv("UNICODE_PROGRESS_BAR", "")
	opts.Renderer = &RendererOptions{Writer: writer, Width: 80, Height: 24}
	p, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func TestRendererOptIn(t *testing.T) {
	withoutProgressEnv(t)
	p, err := New(Options{Manual: true})
	if err != nil || p.Enabled() {
		t.Fatalf("default reporter: %v, %v", p, err)
	}
	_ = p.Close()
	for _, value := range []string{"", "invalid", "65535"} {
		t.Run("environment="+value, func(t *testing.T) {
			t.Setenv("ZIG_PROGRESS", value)
			var out bytes.Buffer
			p, err := New(Options{Manual: true, Renderer: &RendererOptions{Writer: &out}})
			if err != nil {
				t.Fatal(err)
			}
			_ = p.Flush()
			_ = p.Close()
			if out.Len() != 0 || p.Enabled() {
				t.Fatal("present environment must prevent local rendering")
			}
		})
	}
	var out bytes.Buffer
	p = localReporter(t, &out, Options{Disable: true})
	_ = p.Close()
	if p.Enabled() || out.Len() != 0 {
		t.Fatal("Disable must prevent rendering")
	}
	for _, opts := range []RendererOptions{{Width: -1}, {Height: -1}} {
		if _, err := New(Options{Renderer: &opts}); err == nil {
			t.Fatal("accepted negative dimensions")
		}
	}
}

func TestRenderTree(t *testing.T) {
	// A local sibling precedes an imported descendant in the merged records.
	records := []record{
		{name: "build", total: 2, parent: 255},
		{name: "compile", completed: 3, total: 4, parent: 0},
		{name: "link", completed: 5, parent: 0},
		{name: "source", completed: 9, total: 4, parent: 1},
	}
	got, lines := renderTree(records, 79, 23, 0, false)
	want := "build [------------] 0% 0/2\r\n" +
		"├─ compile [#########---] 75% 3/4\r\n" +
		"│  └─ source [############] 100% 9/4\r\n" +
		"└─ link | 5 done\r\n"
	if got != want || lines != 4 {
		t.Fatalf("got %q (%d lines), want %q", got, lines, want)
	}
	if got := renderCounter(record{completed: 1<<32 - 1, total: 1<<32 - 2}, 0, false); !strings.Contains(got, "100% 4294967295/4294967294") {
		t.Fatal(got)
	}
	for i, c := range "|/-\\" {
		if got := renderCounter(record{}, uint64(i), false); got != " "+string(c) {
			t.Fatal(got)
		}
	}
}

func TestRendererBoundsAndLabels(t *testing.T) {
	records := make([]record, MaxNodes)
	for i := range records {
		records[i] = record{name: "café 界 👩‍💻 e\u0301 \x1b[2J\n\r\t\x7f\u009b\u2028\u2029\u202e\xff", parent: byte(i - 1)}
	}
	for width := 0; width < 90; width++ {
		for _, height := range []int{0, 1, 2, 24, MaxNodes} {
			frame, lines := renderTree(records, width, height, 0, false)
			if lines > height || lines > MaxNodes || !utf8.ValidString(frame) {
				t.Fatalf("invalid frame at %dx%d", width, height)
			}
			if strings.Count(frame, "\r\n") != lines {
				t.Fatal("label escaped its line")
			}
			for _, line := range strings.Split(frame, "\r\n") {
				if uniseg.StringWidth(line) > width || strings.ContainsAny(line, "\x1b\n\r\t\x7f\u009b\u2028\u2029\u202e") {
					t.Fatalf("unsafe line %q at width %d", line, width)
				}
			}
		}
	}
	for _, tc := range []struct {
		text, want string
		width      int
	}{
		{"café 界", "café ", 6},
		{"👩‍💻x", "👩‍💻", 2},
		{"e\u0301x", "e\u0301", 1},
	} {
		if got := clipCells(tc.text, tc.width); got != tc.want {
			t.Fatalf("clip %q = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestRendererLifecycle(t *testing.T) {
	var out bytes.Buffer
	p := localReporter(t, &out, Options{Manual: true, RootName: "build", EstimatedTotalItems: 1})
	if !p.Enabled() || out.Len() != 0 {
		t.Fatal("manual reporter must wait for Flush")
	}
	child := p.Root().Start("child", 0)
	child.Start("leaf", 0)
	if err := p.Flush(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "└─ child |\r\n   └─ leaf |\r\n") {
		t.Fatal(out.String())
	}
	out.Reset()
	child.End()
	if err := p.Flush(); err != nil {
		t.Fatal(err)
	}
	if want := "\r\x1b[3A\x1b[Jbuild [############] 100% 1/1\r\n"; out.String() != want {
		t.Fatalf("shrinking tree: %q, want %q", out.String(), want)
	}
	out.Reset()
	p.Root().End()
	if err := p.Close(); err != nil || p.Enabled() {
		t.Fatalf("close: %v", err)
	}
	if out.String() != "\r\x1b[1A\x1b[J" {
		t.Fatalf("cleanup: %q", out.String())
	}
	out.Reset()
	child.CompleteOne()
	p.Root().Start("ignored", 1)
	_ = p.Flush()
	_ = p.Close()
	if out.Len() != 0 {
		t.Fatal("write after close")
	}
}

type rendererErrorWriter struct {
	err   error
	calls int
}

func (w *rendererErrorWriter) Write(p []byte) (int, error) {
	w.calls++
	return len(p) / 2, w.err
}

func TestRendererErrors(t *testing.T) {
	failure := errors.New("output failed")
	for _, writeErr := range []error{nil, failure} {
		w := &rendererErrorWriter{err: writeErr}
		p := localReporter(t, w, Options{Manual: true})
		want := writeErr
		if want == nil {
			want = io.ErrShortWrite
		}
		if err := p.Flush(); !errors.Is(err, want) {
			t.Fatalf("Flush: %v, want %v", err, want)
		}
		if p.Enabled() || !errors.Is(p.Err(), want) {
			t.Fatal("write failure did not disable reporter")
		}
		if !errors.Is(p.Flush(), want) || !errors.Is(p.Close(), want) || w.calls != 1 {
			t.Fatal("failed reporter must retain error without more writes")
		}
	}
	var out bytes.Buffer
	p := localReporter(t, &out, Options{Manual: true})
	_ = p.Flush()
	w := &rendererErrorWriter{err: failure}
	p.renderer.opts.Writer = w
	if !errors.Is(p.Close(), failure) || !errors.Is(p.Err(), failure) || !errors.Is(p.Close(), failure) || w.calls != 1 {
		t.Fatal("clear error must persist")
	}
}

type frameWriter chan string

func (w frameWriter) Write(p []byte) (int, error) {
	w <- string(p)
	return len(p), nil
}

func TestRendererAutomaticAndConcurrentClose(t *testing.T) {
	out := make(frameWriter, 100)
	p := localReporter(t, out, Options{RootName: "automatic", RefreshInterval: 5 * time.Millisecond})
	select {
	case frame := <-out:
		if !strings.Contains(frame, "automatic |") {
			t.Fatal(frame)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("automatic renderer did not run")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n := p.Root().Start("work", 3)
			n.CompleteOne()
			n.End()
			_ = p.Flush()
			_ = p.Close()
		}()
	}
	wg.Wait()
	count := len(out)
	_ = p.Flush()
	if p.Enabled() || len(out) != count {
		t.Fatal("renderer stayed active after Close")
	}
}

func TestRendererCloseBeforeInitialDelay(t *testing.T) {
	var out bytes.Buffer
	p := localReporter(t, &out, Options{InitialDelay: time.Hour})
	if err := p.Close(); err != nil || out.Len() != 0 {
		t.Fatalf("unused display must stay silent: %q, %v", out.String(), err)
	}
}

func TestRendererUnicodeProgressBarEnvironment(t *testing.T) {
	for _, value := range []string{"unset", "", "true", "false", "TRUE", "1", " true", "true "} {
		t.Run(value, func(t *testing.T) {
			withoutProgressEnv(t)
			t.Setenv("UNICODE_PROGRESS_BAR", value)
			if value == "unset" {
				if err := os.Unsetenv("UNICODE_PROGRESS_BAR"); err != nil {
					t.Fatal(err)
				}
			}
			// The style variable alone must not enable local rendering.
			disabled, err := New(Options{Manual: true})
			if err != nil || disabled.Enabled() {
				t.Fatalf("style enabled renderer: %v", err)
			}
			_ = disabled.Close()
			var out bytes.Buffer
			p, err := New(Options{
				RootName: "build", EstimatedTotalItems: 2, Manual: true,
				Renderer: &RendererOptions{Writer: &out},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			p.Root().CompleteOne()
			p.Root().Start("waiting", 0)
			// A running renderer keeps the style selected at construction.
			if value == "true" {
				t.Setenv("UNICODE_PROGRESS_BAR", "false")
			} else {
				t.Setenv("UNICODE_PROGRESS_BAR", "true")
			}
			if err := p.Flush(); err != nil {
				t.Fatal(err)
			}
			want := "build [######------] 50% 1/2\r\n└─ waiting |\r\n"
			if value == "true" {
				want = "build \uee03" + strings.Repeat("\uee04", 5) + strings.Repeat("\uee01", 5) + "\uee02 50% 1/2\r\n└─ waiting \uee06\r\n"
			}
			if out.String() != want {
				t.Fatalf("got %q, want %q", out.String(), want)
			}
		})
	}
}

func TestRendererFiraCounters(t *testing.T) {
	for _, tc := range []struct {
		completed   uint32
		bar, counts string
	}{
		{0, "\uee00" + strings.Repeat("\uee01", 10) + "\uee02", "0% 0/12"},
		{1, "\uee03" + strings.Repeat("\uee01", 10) + "\uee02", "8% 1/12"},
		{6, "\uee03" + strings.Repeat("\uee04", 5) + strings.Repeat("\uee01", 5) + "\uee02", "50% 6/12"},
		{11, "\uee03" + strings.Repeat("\uee04", 10) + "\uee02", "91% 11/12"},
		{12, "\uee03" + strings.Repeat("\uee04", 10) + "\uee05", "100% 12/12"},
		{15, "\uee03" + strings.Repeat("\uee04", 10) + "\uee05", "100% 15/12"},
	} {
		want := " " + tc.bar + " " + tc.counts
		if got := renderCounter(record{completed: tc.completed, total: 12}, 0, true); got != want {
			t.Fatalf("completed %d: got %q, want %q", tc.completed, got, want)
		}
	}
	for tick := uint64(0); tick < 12; tick++ {
		frame := string([]rune{'\uee06', '\uee07', '\uee08', '\uee09', '\uee0a', '\uee0b'}[tick%6])
		for _, completed := range []uint32{0, 4} {
			want := " " + frame
			if completed != 0 {
				want += " 4 done"
			}
			if got := renderCounter(record{completed: completed}, tick, true); got != want {
				t.Fatalf("tick %d: got %q, want %q", tick, got, want)
			}
		}
	}
}

func TestRendererFiraWidth(t *testing.T) {
	records := []record{{name: "long build label", completed: 1, total: 2, parent: 255}}
	want := "long build label \uee03" + strings.Repeat("\uee04", 5) + strings.Repeat("\uee01", 5) + "\uee02 50% 1/2\r\n"
	if got, _ := renderTree(records, 37, 1, 0, true); got != want {
		t.Fatalf("label clipped by bytes: got %q, want %q", got, want)
	}
	for _, total := range []uint32{0, 2} {
		records[0].total = total
		for width := 0; width < 80; width++ {
			frame, _ := renderTree(records, width, 1, 5, true)
			if !utf8.ValidString(frame) || uniseg.StringWidth(strings.TrimSuffix(frame, "\r\n")) > width {
				t.Fatalf("invalid frame at width %d: %q", width, frame)
			}
		}
	}
}
