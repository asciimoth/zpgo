//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package zpgo

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestRendererUpstreamPriority(t *testing.T) {
	for _, env := range []bool{false, true} {
		var out bytes.Buffer
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		defer writer.Close()
		opts := Options{Manual: true, RootName: "upstream", File: writer, Renderer: &RendererOptions{Writer: &out}}
		if env {
			opts.File = nil
			t.Setenv("ZIG_PROGRESS", strconv.Itoa(int(writer.Fd())))
		}
		p, err := New(opts)
		if err != nil {
			t.Fatal(err)
		}
		got := flushRead(t, p, reader)
		if len(got) != 1 || got[0].name != "upstream" || out.Len() != 0 {
			t.Fatalf("pipe did not take priority: %v, %q", got, out.String())
		}
		_ = p.Close()
	}
}

func TestRendererChildProcesses(t *testing.T) {
	for _, mode := range []string{"report", "nested-spawn", "nested-fork"} {
		t.Run(mode, func(t *testing.T) {
			var out bytes.Buffer
			p := localReporter(t, &out, Options{Manual: true, RootName: "root"})
			node := p.Root().Start("local", 0)
			cmd := helperCommand(t, mode)
			if err := node.Spawn(cmd); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
			if err := p.Flush(); err != nil {
				t.Fatal(err)
			}
			frame := out.String()
			if !strings.Contains(frame, "└─ child") || !strings.Contains(frame, "└─ leaf") || strings.Contains(frame, "local") {
				t.Fatal(frame)
			}
			if mode != "report" && !strings.Contains(frame, "grandchild") {
				t.Fatal(frame)
			}
			node.End()
			out.Reset()
			_ = p.Flush()
			if !strings.Contains(out.String(), "1 done") || strings.Contains(out.String(), "leaf") {
				t.Fatal(out.String())
			}
		})
	}
}
