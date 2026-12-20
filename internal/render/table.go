package render

import (
	"fmt"
	"io"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// A small table renderer shared by every list `lookup` prints, so the
// OpenLibrary matches and the indexer releases look like one tool:
// same indent, same faint header, same column gaps, same colors.
//
// It fits the table to the terminal width by shrinking the flexible columns
// (titles, authors) — a row is never allowed to wrap, because a wrapped row
// scatters stray characters onto the next line.

type align int

const (
	alignLeft align = iota
	alignRight
)

type column struct {
	header string
	align  align
	flex   bool // may be truncated to fit the terminal
	min    int  // smallest width a flex column shrinks to
}

// span is a run of text in one style. Most cells are a single span; the
// format-dots cell is several (one colored dot per format).
type span struct {
	text  string
	color string // lipgloss color code, "" for default
	faint bool
}

type cell []span

func txt(s string) cell            { return cell{{text: s}} }
func colored(s, color string) cell { return cell{{text: s, color: color}} }
func faintTxt(s string) cell       { return cell{{text: s, faint: true}} }
func (c cell) width() int {
	n := 0
	for _, s := range c {
		n += lipgloss.Width(s.text)
	}
	return n
}

const (
	tableIndent = "  "
	tableGap    = "  "
)

type table struct {
	cols  []column
	rows  [][]cell
	width int // terminal width; rows stay strictly narrower
}

func (t table) render(w io.Writer, r *lipgloss.Renderer) {
	widths := t.fit()

	header := make([]cell, len(t.cols))
	for i, c := range t.cols {
		header[i] = txt(c.header)
	}
	fmt.Fprintln(w, t.line(r, header, widths, true))
	for _, row := range t.rows {
		fmt.Fprintln(w, t.line(r, row, widths, false))
	}
}

// fit returns each column's width: its natural width (widest cell or header),
// with flex columns shrunk — widest first — until the row fits the terminal.
func (t table) fit() []int {
	widths := make([]int, len(t.cols))
	for i, c := range t.cols {
		widths[i] = max(lipgloss.Width(c.header), c.min)
		for _, row := range t.rows {
			if i < len(row) && row[i].width() > widths[i] {
				widths[i] = row[i].width()
			}
		}
	}

	// Keep one column spare: writing into the last column makes many
	// terminals wrap the cursor, which is the bug this guards against.
	limit := t.width - 1
	total := func() int {
		n := len(tableIndent) + len(tableGap)*(len(widths)-1)
		for _, w := range widths {
			n += w
		}
		return n
	}
	for over := total() - limit; over > 0; over-- {
		widest := -1
		for i, c := range t.cols {
			if c.flex && widths[i] > c.min && (widest < 0 || widths[i] > widths[widest]) {
				widest = i
			}
		}
		if widest < 0 {
			break // nothing left to shrink; let it wrap rather than hide data
		}
		widths[widest]--
	}
	return widths
}

func (t table) line(r *lipgloss.Renderer, row []cell, widths []int, isHeader bool) string {
	var b strings.Builder
	b.WriteString(tableIndent)
	for i, c := range t.cols {
		if i > 0 {
			b.WriteString(tableGap)
		}
		var cl cell
		if i < len(row) {
			cl = row[i]
		}
		if c.flex && cl.width() > widths[i] {
			cl = truncateCell(cl, widths[i])
		}
		pad := strings.Repeat(" ", max(0, widths[i]-cl.width()))
		if c.align == alignRight {
			b.WriteString(pad)
		}
		for _, s := range cl {
			st := r.NewStyle()
			if s.color != "" {
				st = st.Foreground(lipgloss.Color(s.color))
			}
			if s.faint || isHeader {
				st = st.Faint(true)
			}
			b.WriteString(st.Render(s.text))
		}
		if c.align == alignLeft && i < len(t.cols)-1 {
			b.WriteString(pad)
		}
	}
	return b.String()
}

// truncateCell cuts a single-span cell to fit, ending in "…". Multi-span cells
// (the format dots) are never flex, so only the first span is considered.
func truncateCell(c cell, w int) cell {
	if len(c) == 0 || w <= 0 {
		return c
	}
	s := c[0]
	runes := []rune(s.text)
	for len(runes) > 0 && lipgloss.Width(string(runes))+1 > w {
		runes = runes[:len(runes)-1]
	}
	s.text = strings.TrimRight(string(runes), " ,.-:;") + "…"
	return cell{s}
}

// newRenderer returns a lipgloss renderer for w; plain forces no color.
// Color also turns itself off when w isn't a color terminal (pipes, files).
func newRenderer(w io.Writer, plain bool) *lipgloss.Renderer {
	r := lipgloss.NewRenderer(w)
	if plain {
		r.SetColorProfile(termenv.Ascii)
	}
	return r
}

func hasColor(r *lipgloss.Renderer) bool {
	return r.ColorProfile() != termenv.Ascii
}
