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

// Confirm prints the "are you sure" summary shown before anything is sent to
// the download client: which book you chose, and which release will be used.
// It uses the same indent, faint labels and format colors as the lists.
func Confirm(w io.Writer, book dao.Book, rel dao.SearchResult, opts Options) {
	r := newRenderer(w, opts.Plain)
	faint := r.NewStyle().Faint(true)
	bold := r.NewStyle().Bold(true)

	const labelW = 9 // "RELEASE" + gap
	label := func(s string) string { return faint.Render(padTo(s, labelW)) }
	cont := strings.Repeat(" ", labelW)
	width := widthOr(opts.Width) - len(tableIndent) - labelW - 1

	title := book.Title
	byline := bookByline(book)

	fmt.Fprintln(w)
	fmt.Fprintf(w, "%s%s\n", tableIndent, bold.Render("Ready to download"))
	fmt.Fprintf(w, "%s%s\n", tableIndent, faint.Render(strings.Repeat("─", 17)))
	fmt.Fprintf(w, "%s%s%s\n", tableIndent, label("BOOK"), bold.Render(clip(title, width)))
	if byline != "" {
		fmt.Fprintf(w, "%s%s%s\n", tableIndent, cont, clip(byline, width))
	}
	fmt.Fprintf(w, "%s%s%s\n", tableIndent, label("RELEASE"), clip(utils.CleanString(rel.Title), width))

	kind := utils.FormatKind(rel.Format)
	if kind == "" {
		kind = "unknown"
	}
	details := []string{r.NewStyle().Foreground(lipgloss.Color(kindColor[kind])).Render(orDash(rel.Format))}
	if rel.SizeBytes != nil && *rel.SizeBytes > 0 {
		details = append(details, sizeStr(rel.SizeBytes))
	}
	if rel.Seeders != nil {
		details = append(details, r.NewStyle().Foreground(lipgloss.Color("42")).Render(strconv.Itoa(*rel.Seeders))+" seeders")
	}
	if rel.IndexerName != "" {
		details = append(details, utils.CleanIndexerName(rel.IndexerName))
	}
	fmt.Fprintf(w, "%s%s%s\n", tableIndent, cont, strings.Join(details, faint.Render(" · ")))

	fmt.Fprintln(w)
	fmt.Fprintf(w, "%s%s\n", tableIndent, faint.Render("Files will be named from the book above, not the release title."))
}

func bookByline(b dao.Book) string {
	var parts []string
	if a := firstAuthor(b); a != "" {
		parts = append(parts, a)
	}
	if b.Year > 0 {
		parts = append(parts, strconv.Itoa(b.Year))
	}
	return strings.Join(parts, " · ")
}

func padTo(s string, w int) string {
	if gap := w - lipgloss.Width(s); gap > 0 {
		return s + strings.Repeat(" ", gap)
	}
	return s
}

func clip(s string, w int) string {
	if w <= 0 || lipgloss.Width(s) <= w {
		return s
	}
	return truncateCell(txt(s), w)[0].text
}
