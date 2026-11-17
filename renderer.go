package zpgo

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/rivo/uniseg"
	"golang.org/x/term"
)

// RendererOptions configures the optional local task tree display. The output
// must support ANSI cursor movement and UTF-8. The caller must give the renderer
// exclusive access to the terminal until Close returns. This includes writes
// from child processes and writes through other descriptors for that terminal.
// Start on an empty line. The renderer does not combine progress with logs.
// UNICODE_PROGRESS_BAR=true selects Fira Code bars and spinners, as in zpg.
// The value is read when New creates the renderer. All other values use ASCII.
// Fira Code output requires a font with the same progress characters.
type RendererOptions struct {
	// Writer receives the display. Nil uses os.Stderr. The reporter does not
	// close Writer. Writes are synchronous and must not call reporter methods.
	// No terminal check is made: setting Renderer explicitly requests ANSI output.
	Writer io.Writer
	// Width and Height are terminal dimensions in cells. Zero uses the current
	// terminal size for an *os.File, or 80 by 24 if the size is unavailable.
	// The last column and row stay unused to prevent wrapping and scrolling.
	Width, Height int
}

type treeRenderer struct {
	opts  RendererOptions
	lines int
	tick  uint64
	fira  bool
}

func newTreeRenderer(opts RendererOptions) *treeRenderer {
	if opts.Writer == nil {
		opts.Writer = os.Stderr
	}
	return &treeRenderer{opts: opts, fira: os.Getenv("UNICODE_PROGRESS_BAR") == "true"}
}

func (r *treeRenderer) size() (int, int) {
	w, h := r.opts.Width, r.opts.Height
	if w == 0 || h == 0 {
		if f, ok := r.opts.Writer.(*os.File); ok {
			if cols, rows, err := term.GetSize(int(f.Fd())); err == nil {
				if w == 0 {
					w = cols
				}
				if h == 0 {
					h = rows
				}
			}
		}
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
	}
}

func (r *treeRenderer) draw(records []record) error {
	width, height := r.size()
	frame, lines := renderTree(records, width-1, height-1, r.tick, r.fira)
	var b strings.Builder
	r.erase(&b)
	b.WriteString(frame)
	if err := r.write(b.String()); err != nil {
		return err
	}
	r.lines = lines
	r.tick++
	return nil
}

func (r *treeRenderer) clear() error {
	var b strings.Builder
	r.erase(&b)
	return r.write(b.String())
}

func (r *treeRenderer) write(s string) error {
	if s == "" {
		return nil
	}
	n, err := io.WriteString(r.opts.Writer, s)
	if err == nil && n != len(s) {
		err = io.ErrShortWrite
	}
	return err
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
