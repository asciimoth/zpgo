package zpgo

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func outputFile(t *testing.T) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "output")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func captureStreams(t *testing.T, stdout, stderr *os.File) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdout, stderr
	t.Cleanup(func() { os.Stdout, os.Stderr = oldOut, oldErr })
}

func fileOutput(t *testing.T, f *os.File) string {
	t.Helper()
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOutputMethods(t *testing.T) {
	stdout, stderr := outputFile(t), outputFile(t)
	captureStreams(t, stdout, stderr)
	var p Progress
	raw := []byte{0xff, 0x00, '\n'}
	check := func(n int, err error) {
		t.Helper()
		if err != nil || n != 3 {
			t.Fatalf("write returned %d, %v", n, err)
		}
	}
	check(p.PrintStdout(1, 2))
	check(p.PrintfStdout("%03d", 5))
	check(p.WriteStdout(raw))
	_ = p.Close()
	check(p.PrintStderr(3, 4))
	check(p.PrintfStderr("%03d", 6))
	check(p.WriteStderr(raw))
	if got := fileOutput(t, stdout); got != "1 2005"+string(raw) {
		t.Fatalf("stdout = %q", got)
	}
	if got := fileOutput(t, stderr); got != "3 4006"+string(raw) {
		t.Fatalf("stderr = %q", got)
	}
}

func TestBinaryOutputRedirection(t *testing.T) {
	const child = "ZPGO_TEST_BINARY_OUTPUT"
	var values [256]byte
	for i := range values {
		values[i] = byte(i)
	}
	wantStdout := bytes.Repeat(values[:], 256)
	wantStderr := wantStdout[1:]
	if os.Getenv(child) == "1" {
		p, err := NewAuto()
		if err != nil {
			t.Fatal(err)
		}
		if n, err := p.WriteStdout(wantStdout); n != len(wantStdout) || err != nil {
			t.Fatalf("WriteStdout returned %d, %v", n, err)
		}
		if n, err := p.WriteStderr(wantStderr); n != len(wantStderr) || err != nil {
			t.Fatalf("WriteStderr returned %d, %v", n, err)
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		os.Exit(0) // Suppress the test runner's output on stdout.
	}
	if runtime.GOARCH == "wasm" {
		t.Skip("subprocesses are unavailable on WebAssembly")
	}
	withoutProgressEnv(t)
	for _, fileStream := range []string{"stdout", "stderr"} {
		t.Run(fileStream+" to file", func(t *testing.T) {
			file := outputFile(t)
			var pipe bytes.Buffer // os/exec connects the child to this buffer through a pipe.
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBinaryOutputRedirection$")
			cmd.Env = append(cmd.Environ(), child+"=1", "ZPG_NO_PROGRESS=", "GORACE=atexit_sleep_ms=0")
			if fileStream == "stdout" {
				cmd.Stdout, cmd.Stderr = file, &pipe
			} else {
				cmd.Stdout, cmd.Stderr = &pipe, file
			}
			runErr := cmd.Run()
			stdout, stderr := []byte(fileOutput(t, file)), pipe.Bytes()
			if fileStream == "stderr" {
				stdout, stderr = stderr, stdout
			}
			if runErr != nil {
				t.Fatalf("child process: %v\nstdout tail: %q\nstderr tail: %q", runErr,
					stdout[max(0, len(stdout)-256):], stderr[max(0, len(stderr)-256):])
			}
			if !bytes.Equal(stdout, wantStdout) {
				t.Errorf("stdout differs from the %d-byte payload (got %d bytes)", len(wantStdout), len(stdout))
			}
			if !bytes.Equal(stderr, wantStderr) {
				t.Errorf("stderr differs from the %d-byte payload (got %d bytes)", len(wantStderr), len(stderr))
			}
		})
	}
}

func TestOutputBetweenFrames(t *testing.T) {
	f := outputFile(t)
	captureStreams(t, f, f)
	p := localReporter(t, bufio.NewWriter(f), Options{Manual: true, RootName: "root"})
	if _, err := p.PrintStdout("界"); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.PrintfStderr(" %d\n", 2); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	const erase = "\r\x1b[1A\x1b[J"
	want := "界\r\nroot |\r\n" + erase + "\x1b[1A\x1b[3G 2\n\rroot |\r\n" + erase
	if got := fileOutput(t, f); got != want {
		t.Fatalf("terminal writes = %q, want %q", got, want)
	}
}

func TestRedirectedOutput(t *testing.T) {
	stdout, stderr := outputFile(t), outputFile(t)
	captureStreams(t, stdout, stderr)
	p := localReporter(t, stderr, Options{Manual: true, RootName: "root"})
	_ = p.Flush()
	before := fileOutput(t, stderr)
	if n, err := p.WriteStdout([]byte{0, 0xff}); n != 2 || err != nil {
		t.Fatalf("WriteStdout returned %d, %v", n, err)
	}
	if got := fileOutput(t, stderr); got != before {
		t.Fatalf("redirected write changed tree: %q", got)
	}
	if got := fileOutput(t, stdout); got != "\x00\xff" {
		t.Fatalf("stdout = %q", got)
	}
}

func TestBlockedOutputAllowsRefresh(t *testing.T) {
	_, display := outputPipe(t)
	p := localReporter(t, display, Options{Manual: true})
	reader, writer := outputPipe(t)
	written := make(chan struct{})
	go func() {
		defer close(written)
		defer writer.Close()
		_, _ = p.writeOutput(writer, make([]byte, 2<<20))
	}()
	defer func() {
		_ = reader.Close()
		<-written
	}()
	// One byte confirms that the write has started. Leave the pipe full.
	if _, err := io.ReadFull(reader, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	refreshed := make(chan error, 1)
	go func() { refreshed <- p.Flush() }()
	select {
	case err := <-refreshed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("redirected output blocked the renderer")
	}
}

func TestOutputSplitCharacter(t *testing.T) {
	f := outputFile(t)
	p := localReporter(t, f, Options{Manual: true, RootName: "root"})
	b := []byte("界")
	_, _ = p.writeOutput(f, b[:1])
	_ = p.Flush()
	_, _ = p.writeOutput(f, b[1:])
	if got := fileOutput(t, f); got != "界\r\nroot |\r\n" {
		t.Fatalf("terminal writes = %q", got)
	}
}

func TestConcurrentOutputFrames(t *testing.T) {
	f := outputFile(t)
	captureStreams(t, f, f)
	p := localReporter(t, f, Options{Manual: true, RootName: "root"})
	_ = p.Flush()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = p.PrintfStdout("out %d\n", i)
			_, _ = p.PrintfStderr("err %d\n", i)
			_ = p.Flush()
		}()
	}
	wg.Wait()
	_ = p.Close()
	got := fileOutput(t, f)
	for i := 0; i < 20; i++ {
		for _, prefix := range []string{"out", "err"} {
			want := fmt.Sprintf("\r\x1b[1A\x1b[J%s %d\n\rroot ", prefix, i)
			if strings.Count(got, want) != 1 {
				t.Fatalf("missing or interrupted write %q", want)
			}
		}
	}
}

func TestOutputRendererError(t *testing.T) {
	for _, clearFails := range []bool{false, true} {
		f := outputFile(t)
		var display bytes.Buffer
		p := localReporter(t, &display, Options{Manual: true, RootName: "root"})
		_ = p.Flush()
		if !clearFails {
			// A control character hides the frame until the next newline.
			_, _ = p.writeOutput(f, []byte("\x1b[0m"))
		}
		// The buffer accepts the write. Its flush reports the short write.
		p.renderer.opts.Writer = bufio.NewWriter(&rendererErrorWriter{})
		n, err := p.writeOutput(f, []byte("message\n"))
		wantN := len("message\n")
		if clearFails {
			wantN = 0
		}
		if n != wantN || !errors.Is(err, io.ErrShortWrite) || !errors.Is(p.Err(), io.ErrShortWrite) {
			t.Fatalf("write returned %d, %v; reporter error %v", n, err, p.Err())
		}
	}
}

func TestOutputStreamError(t *testing.T) {
	var display bytes.Buffer
	p := localReporter(t, &display, Options{Manual: true, RootName: "root"})
	_ = p.Flush()
	display.Reset()
	f := outputFile(t)
	_ = f.Close()
	n, err := p.writeOutput(f, []byte("message\n"))
	if n != 0 || !errors.Is(err, os.ErrClosed) || !p.Enabled() || p.Err() != nil {
		t.Fatalf("write returned %d, %v; reporter error %v", n, err, p.Err())
	}
	if got := display.String(); got != "\r\x1b[1A\x1b[Jroot |\r\n" {
		t.Fatalf("frame after output error = %q", got)
	}
}

func outputPipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	if runtime.GOARCH == "wasm" {
		t.Skip("os.Pipe is unavailable on WebAssembly")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	return r, w
}

func TestOutputSeparatePipes(t *testing.T) {
	_, display := outputPipe(t)
	_, stream := outputPipe(t)
	r := newTreeRenderer(RendererOptions{Writer: display})
	if r.sharesOutput(stream) {
		t.Fatal("renderer treated independent pipes as a shared stream")
	}
}

func TestOutputWaitsAfterWrap(t *testing.T) {
	f := outputFile(t)
	p := localReporter(t, f, Options{Manual: true, RootName: "root"})
	p.renderer.opts.Width = 4
	if err := p.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.writeOutput(f, []byte("12345")); err != nil {
		t.Fatal(err)
	}
	const before = "roo\r\n\r\x1b[1A\x1b[J12345"
	p.renderer.opts.Width = 20
	if err := p.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := fileOutput(t, f); got != before {
		t.Fatalf("resize drew inside a wrapped output line: %q", got)
	}
	if _, err := p.writeOutput(f, []byte("6\n")); err != nil {
		t.Fatal(err)
	}
	if got := fileOutput(t, f); got != before+"6\n\rroot /\r\n" {
		t.Fatalf("frame after newline = %q", got)
	}
}
