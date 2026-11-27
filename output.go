package zpgo

import (
	"bytes"
	"errors"
	"fmt"
	"os"
)

// PrintStdout writes to stdout with fmt.Print formatting.
func (p *Progress) PrintStdout(args ...any) (int, error) {
	return p.WriteStdout(fmt.Append(nil, args...))
}

// PrintfStdout writes formatted output to stdout.
func (p *Progress) PrintfStdout(format string, args ...any) (int, error) {
	return p.WriteStdout(fmt.Appendf(nil, format, args...))
}

// PrintStderr writes to stderr with fmt.Print formatting.
func (p *Progress) PrintStderr(args ...any) (int, error) {
	return p.WriteStderr(fmt.Append(nil, args...))
}

// PrintfStderr writes formatted output to stderr.
func (p *Progress) PrintfStderr(format string, args ...any) (int, error) {
	return p.WriteStderr(fmt.Appendf(nil, format, args...))
}

// WriteStdout writes bytes to stdout in sync with local rendering. A file or
// pipe receives data unchanged, including NUL and invalid UTF-8. Use a
// separate destination for the renderer when stdout carries binary data.
// The byte count covers only the payload. Output also works when reporting
// is disabled or closed.
func (p *Progress) WriteStdout(data []byte) (int, error) {
	return p.writeOutput(os.Stdout, data)
}

// WriteStderr is the stderr equivalent of WriteStdout.
func (p *Progress) WriteStderr(data []byte) (int, error) {
	return p.writeOutput(os.Stderr, data)
}

func (p *Progress) writeOutput(dst *os.File, data []byte) (int, error) {
	p.mu.Lock()
	r := p.renderer
	if r == nil || len(data) == 0 || !r.sharesOutput(dst) {
		// A blocked write to another destination must not stop progress updates.
		p.mu.Unlock()
		return dst.Write(data)
	}
	defer p.mu.Unlock()
	if err := r.clear(); err != nil {
		return 0, p.renderResult(err)
	}

	n, err := dst.Write(data)
	if n > 0 {
		r.trackOutput(data[:n])
	}
	if drawErr := p.renderResult(r.redraw()); drawErr != nil {
		return n, errors.Join(err, drawErr)
	}
	return n, err
}

// A custom writer can wrap either stream. In that case synchronize both.
func (r *treeRenderer) sharesOutput(dst *os.File) bool {
	f, ok := r.opts.Writer.(*os.File)
	if !ok || f == dst {
		return true
	}
	a, errA := f.Stat()
	b, errB := dst.Stat()
	if errA != nil || errB != nil {
		return true
	}
	if a.Mode().Type() != b.Mode().Type() {
		return false
	}
	return sameOutputFile(f, dst, a, b)
}

// Keep at most one short line to restore its cursor column after a frame.
// Wait for a newline if a fragment has ambiguous terminal width or controls.
func (r *treeRenderer) trackOutput(data []byte) {
	r.afterNewline = data[len(data)-1] == '\n'
	if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
		data = data[i+1:]
		r.partial = r.partial[:0]
		r.waitForNewline = false
	}
	if r.waitForNewline {
		return
	}
	const maxPartial = 4096
	if len(data) > maxPartial-len(r.partial) {
		r.waitForNewline = true
		return
	}
	r.partial = append(r.partial, data...)
}
