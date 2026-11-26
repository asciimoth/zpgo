package zpgo

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
	"golang.org/x/term"
)

// RendererOptions configures the optional local task tree display. The output
// must support ANSI cursor movement and UTF-8. Start on an empty line.
// Use the Progress output methods for other writes to the same terminal.
// Direct writes from the caller or its children can disrupt the display.
// UNICODE_PROGRESS_BAR=true selects Fira Code bars and spinners, as in zpg.
// The renderer reads the value at startup. Other values select ASCII bars
// and spinners.
// Fira Code output requires a font with the same progress characters.
type RendererOptions struct {
	// Writer receives the display. Nil uses os.Stderr. The reporter does not
	// close Writer. Writes are synchronous and must not call reporter methods.
	// If Writer has a Flush() error method, the renderer calls it after each write.
	// No terminal check is made: setting Renderer explicitly requests ANSI output.
	Writer io.Writer
	// Width and Height are terminal dimensions in cells. Zero uses the current
	// terminal size for an *os.File, or 80 by 24 if the size is unavailable.
	// The last column and row stay unused to prevent wrapping and scrolling.
	Width, Height int
}

type treeRenderer struct {
	opts           RendererOptions
	lines          int
	tick           uint64
	fira           bool
	records        []record
	frame          treeFrame
	partial        []byte
	waitForNewline bool
	afterNewline   bool
	// Column to restore on the output line above the visible frame.
	outputColumn int
}

// Reuse the formatted frame between progress updates while its dimensions fit.
type treeFrame struct {
	text                string
	lines, width, limit int
}

func newTreeRenderer(opts RendererOptions) *treeRenderer {
	if opts.Writer == nil {
		opts.Writer = os.Stderr
	}
	return &treeRenderer{opts: opts, fira: os.Getenv("UNICODE_PROGRESS_BAR") == "true"}
}

func newTerminalRenderer() *treeRenderer {
	for _, stream := range []*os.File{os.Stderr, os.Stdout} {
		var terminal bool
		inspectDescriptor(stream, func(fd uintptr) {
			terminal = isOutputTerminal(fd)
		})
		if terminal {
			return newTreeRenderer(RendererOptions{Writer: stream})
		}
	}
	return nil
}

// Query the descriptor without changing the file's blocking mode. If the
// descriptor is unavailable, leave the terminal setting at its default.
func inspectDescriptor(f *os.File, inspect func(uintptr)) {
	if conn, err := f.SyscallConn(); err == nil {
		_ = conn.Control(inspect)
	}
}

func (r *treeRenderer) size() (int, int) {
	w, h := r.opts.Width, r.opts.Height
	if f, ok := r.opts.Writer.(*os.File); ok && (w == 0 || h == 0) {
		inspectDescriptor(f, func(fd uintptr) {
			cols, rows, err := term.GetSize(int(fd))
			if err != nil {
				return
			}
			if w == 0 {
				w = cols
			}
			if h == 0 {
				h = rows
			}
		})
	}
	if w == 0 {
		w = 80
	}
	if h == 0 {
		h = 24
	}
	return w, h
}

func (r *treeRenderer) erase(b *strings.Builder) {
	if r.lines != 0 {
		// The cursor is on the empty line directly below the previous frame.
		_, height := r.size()
		b.WriteByte('\r')
		if up := min(r.lines, height-1); up > 0 {
			fmt.Fprintf(b, "\x1b[%dA", up)
		}
		b.WriteString("\x1b[J")
		if r.outputColumn > 0 {
			fmt.Fprintf(b, "\x1b[1A\x1b[%dG", r.outputColumn+1)
		}
	}
}

func (r *treeRenderer) draw(records []record) error {
	if r.records != nil {
		r.tick++
	}
	r.records = records
	r.frame = treeFrame{}
	return r.redraw()
}

func (r *treeRenderer) redraw() error {
	if r.waitForNewline {
		return r.clear()
	}
	width, height := r.size()
	column, limit := 0, height-1
	if len(r.partial) > 0 {
		text := string(r.partial)
		// A later write can complete the last UTF-8 character.
		if !utf8.ValidString(text) {
			return r.clear()
		}
		column = uniseg.StringWidth(text)
		if column >= width || strings.IndexFunc(text, unicode.IsControl) >= 0 {
			// Once text wraps or moves the cursor, its column is unknown.
			r.waitForNewline = true
			return r.clear()
		}
		if column == 0 {
			return r.clear()
		}
		// Keep the partial output line on screen above the frame.
		limit--
	}
	if r.records == nil {
		return nil
	}
	if r.frame.width != width || r.frame.limit != limit {
		text, lines := renderTree(r.records, width-1, limit, r.tick, r.fira)
		r.frame = treeFrame{text: text, lines: lines, width: width, limit: limit}
	}
	var b strings.Builder
	r.erase(&b)
	if r.frame.lines > 0 {
		if column > 0 {
			b.WriteString("\r\n")
		} else if r.afterNewline {
			// A bare LF can leave the terminal at the previous column.
			b.WriteByte('\r')
		}
		b.WriteString(r.frame.text)
		r.afterNewline = false
	}
	if err := r.write(b.String()); err != nil {
		return err
	}
	r.lines = r.frame.lines
	r.outputColumn = column
	return nil
}

func (r *treeRenderer) clear() error {
	var b strings.Builder
	r.erase(&b)
	if err := r.write(b.String()); err != nil {
		return err
	}
	r.lines = 0
	r.outputColumn = 0
	return nil
}

func (r *treeRenderer) write(s string) error {
	if s == "" {
		return nil
	}
	n, err := io.WriteString(r.opts.Writer, s)
	if err != nil {
		return err
	}
	if n != len(s) {
		return io.ErrShortWrite
	}
	if w, ok := r.opts.Writer.(interface{ Flush() error }); ok {
		return w.Flush()
	}
	return nil
}

func (p *Progress) renderResult(err error) error {
	if err != nil {
		p.err = fmt.Errorf("zpgo: render progress: %w", err)
		p.disconnect()
	}
	return p.err
}

// renderTree receives the same merged records that are sent upstream. Record
// order is not display order: imported descendants can follow local siblings.
func renderTree(records []record, width, limit int, tick uint64, fira bool) (string, int) {
	if len(records) == 0 || width <= 0 || limit <= 0 {
		return "", 0
	}
	// Child packets are validated on receipt. Check again at the display
	// boundary so malformed records cannot index outside the tree or recurse
	// through a cycle if another source of records is added later.
	if len(records) > MaxNodes || records[0].parent != 255 {
		return "", 0
	}
	children := make([][]int, len(records))
	for i, r := range records {
		if uint64(r.total) > maxTotal {
			return "", 0
		}
		if i != 0 {
			parent := int(r.parent)
			if parent >= len(records) {
				return "", 0
			}
			children[parent] = append(children[parent], i)
		}
	}
	// Each non-root node has one parent, so every reachable node is visited
	// once. A cycle or detached branch leaves nodes unreachable from the root.
	order := make([]int, 1, len(records))
	for i := 0; i < len(order); i++ {
		order = append(order, children[order[i]]...)
	}
	if len(order) != len(records) {
		return "", 0
	}
	var b strings.Builder
	lines := 0
	var visit func(int, string, string)
	visit = func(index int, prefix, continuation string) {
		if lines == limit {
			return
		}
		node := records[index]
		suffix := renderCounter(node, tick, fira)
		name := safeLabel(node.name)
		// Reserve space for the counter when possible. Keep some of the name
		// visible even when the terminal is too narrow for the full counter.
		nameWidth := max(8, width-uniseg.StringWidth(prefix)-uniseg.StringWidth(suffix))
		line := prefix + clipCells(name, nameWidth) + suffix
		b.WriteString(clipCells(line, width))
		b.WriteString("\r\n")
		lines++
		for i, child := range children[index] {
			branch, tail := "├─ ", "│  "
			if i == len(children[index])-1 {
				branch, tail = "└─ ", "   "
			}
			visit(child, continuation+branch, continuation+tail)
			if lines == limit {
				break
			}
		}
	}
	visit(0, "", "")
	return b.String(), lines
}

func renderCounter(r record, tick uint64, fira bool) string {
	if r.total == 0 {
		spinner := rune("|/-\\"[tick%4])
		if fira {
			spinner = '\uee06' + rune(tick%6)
		}
		if r.completed == 0 {
			return fmt.Sprintf(" %c", spinner)
		}
		return fmt.Sprintf(" %c %d done", spinner, r.completed)
	}
	value, total := uint64(min(r.completed, r.total)), uint64(r.total)
	filled := int(value * 12 / total)
	bar := "[" + strings.Repeat("#", filled) + strings.Repeat("-", 12-filled) + "]"
	if fira {
		// Fira Code uses twelve cells, including the two end caps.
		var b strings.Builder
		for i := 0; i < 12; i++ {
			glyph := '\uee01'
			if i == 0 {
				glyph = '\uee00'
			} else if i == 11 {
				glyph = '\uee02'
			}
			if i < filled {
				glyph += 3
			}
			b.WriteRune(glyph)
		}
		bar = b.String()
	}
	return fmt.Sprintf(" %s %d%% %d/%d", bar, value*100/total, r.completed, r.total)
}

func safeLabel(s string) string {
	return strings.Map(func(r rune) rune {
		// Keep the joiner used in emoji sequences. Replace terminal commands,
		// line separators, direction controls, and invalid UTF-8 before drawing.
		if r == unicode.ReplacementChar || unicode.IsControl(r) ||
			unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) ||
			(unicode.Is(unicode.Cf, r) && r != '\u200d') {
			return '?'
		}
		return r
	}, s)
}

func clipCells(s string, width int) string {
	end, cells := 0, 0
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		cells += g.Width()
		if cells > width {
			break
		}
		_, end = g.Positions()
	}
	return s[:end]
}
