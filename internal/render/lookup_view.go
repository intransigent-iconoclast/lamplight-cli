package render

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	utils "github.com/intransigent-iconoclast/lamplight-cli/pkg/util"
)

type Options struct {
	Plain bool
	Width int
}

// Colors for format kinds, shared by the dots, the FORMAT column and the
// legend, so "pink = audiobook" means the same thing on every screen.
var kindColor = map[string]string{
	utils.KindEbook:     "39",  // blue
	utils.KindAudiobook: "213", // pink
	utils.KindComic:     "214", // orange
	"unknown":           "245", // grey
}

// Letters stand in for the colored dots when there's no color (pipes, --plain).
var kindLetter = map[string]string{
	utils.KindEbook:     "E",
	utils.KindAudiobook: "A",
	utils.KindComic:     "C",
	"unknown":           "?",
}

const (
	dotHave = "●"
	dotNot  = "○"
)

// Books renders the OpenLibrary matches. The first column shows which formats
// you already have — one colored dot per format — or ○ for none.
func Books(w io.Writer, books []dao.Book, opts Options) {
	r := newRenderer(w, opts.Plain)
	color := hasColor(r)

	t := table{
		width: widthOr(opts.Width),
		cols: []column{
			{header: "", min: 2}, // format dots — same width in every table
			{header: "#", align: alignRight, min: 2},
			{header: "TITLE", flex: true, min: 18},
			{header: "AUTHOR", flex: true, min: 14},
			{header: "YEAR", align: alignRight},
			{header: "RATING"},
		},
	}
	var kinds []string
	for i, b := range books {
		kinds = append(kinds, b.OwnedFormats...)
		t.rows = append(t.rows, []cell{
			ownedDots(b, color),
			faintTxt(strconv.Itoa(i + 1)),
			txt(utils.CleanString(b.Title)),
			txt(firstAuthor(b)),
			faintTxt(yearStr(b.Year)),
			colored(ratingStr(b.Rating), "220"),
		})
	}
	t.render(w, r)
	fmt.Fprintln(w)
	legend(w, r, kinds)
}

// Releases renders indexer results — used by both `lookup` and `search`. It
// deliberately says nothing about ownership: that can't be told reliably per
// release, and the FORMAT column already says what each one is.
func Releases(w io.Writer, releases []dao.SearchResult, opts Options) {
	r := newRenderer(w, opts.Plain)

	t := table{
		width: widthOr(opts.Width),
		cols: []column{
			{header: "#", align: alignRight, min: 2},
			{header: "TITLE", flex: true, min: 20},
			{header: "FORMAT"},
			{header: "INDEXER", flex: true, min: 8},
			{header: "SIZE", align: alignRight},
			{header: "SEED", align: alignRight},
			{header: "LEECH", align: alignRight},
		},
	}
	for i, rel := range releases {
		kind := utils.FormatKind(rel.Format)
		if kind == "" {
			kind = "unknown"
		}
		t.rows = append(t.rows, []cell{
			faintTxt(strconv.Itoa(i + 1)),
			txt(utils.CleanString(rel.Title)),
			colored(orDash(rel.Format), kindColor[kind]),
			faintTxt(utils.CleanIndexerName(rel.IndexerName)),
			txt(sizeStr(rel.SizeBytes)),
			colored(intStr(rel.Seeders), "42"),
			faintTxt(intStr(rel.Leechers)),
		})
	}
	t.render(w, r)
	fmt.Fprintln(w)
}

func ownedDots(b dao.Book, color bool) cell {
	if len(b.OwnedFormats) == 0 {
		if b.Owned { // owned, but the caller didn't say which format
			return dotCell("unknown", true, color)
		}
		if color {
			return faintTxt(dotNot)
		}
		return txt("-")
	}
	var c cell
	for _, k := range b.OwnedFormats {
		c = append(c, dotCell(k, true, color)...)
	}
	return c
}

func dotCell(kind string, have, color bool) cell {
	if !color {
		return txt(kindLetter[kind])
	}
	d := dotNot
	if have {
		d = dotHave
	}
	return colored(d, kindColor[kind])
}

// legend explains the dots, listing ebook and audiobook always and the rarer
// kinds only when they appear on screen.
func legend(w io.Writer, r *lipgloss.Renderer, seen []string) {
	present := map[string]bool{utils.KindEbook: true, utils.KindAudiobook: true}
	for _, k := range seen {
		present[k] = true
	}
	color := hasColor(r)
	faint := r.NewStyle().Faint(true)

	var parts []string
	for _, k := range []string{utils.KindEbook, utils.KindAudiobook, utils.KindComic, "unknown"} {
		if !present[k] {
			continue
		}
		mark := kindLetter[k]
		if color {
			mark = r.NewStyle().Foreground(lipgloss.Color(kindColor[k])).Render(dotHave)
		}
		parts = append(parts, mark+" "+k)
	}
	key := "filled = you have it  ○ = not yet"
	if !color {
		key = "letters = formats you have  - = not yet"
	}
	fmt.Fprintf(w, "%s%s   %s\n", tableIndent, strings.Join(parts, "  "), faint.Render(key))
}

func firstAuthor(b dao.Book) string {
	if len(b.Authors) == 0 {
		return ""
	}
	return b.Authors[0]
}

func widthOr(w int) int {
	if w <= 0 {
		return 100
	}
	return w
}

func sizeStr(b *int64) string {
	if b == nil || *b <= 0 {
		return "-"
	}
	mb := float64(*b) / 1_000_000
	if mb >= 1000 {
		return fmt.Sprintf("%.1f GB", mb/1000)
	}
	return fmt.Sprintf("%.1f MB", mb)
}

func intStr(n *int) string {
	if n == nil {
		return "-"
	}
	return strconv.Itoa(*n)
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func yearStr(year int) string {
	if year <= 0 {
		return ""
	}
	return strconv.Itoa(year)
}

func ratingStr(rating float64) string {
	if rating <= 0 {
		return ""
	}
	return fmt.Sprintf("★%.1f", rating)
}
