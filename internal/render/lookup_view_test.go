package render

import (
	"bytes"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	"github.com/stretchr/testify/assert"
)

func sampleBooks() []dao.Book {
	return []dao.Book{
		{Title: "A Trade of Blood", Authors: []string{"Robert Jackson Bennett"}, Year: 2026, Owned: true, OwnedFormats: []string{"ebook", "audiobook"}},
		{Title: "Foundryside", Authors: []string{"Robert Jackson Bennett"}, Year: 2018, Rating: 4.2},
		{Title: "The Goosebumps Monster Blood Pack - The Curse of the Mummy's Tomb and Other Stories", Authors: []string{"Robert Lawrence Stine"}, Year: 1995},
	}
}

func ptr[T any](v T) *T { return &v }

func sampleReleases() []dao.SearchResult {
	return []dao.SearchResult{
		{Title: "A Trade of Blood by Robert Jackson Bennett [ENG / EPUB] [VIP]", Format: "epub", IndexerName: "myanonamouse_prowlarr", SizeBytes: ptr(int64(5_030_000)), Seeders: ptr(654), Leechers: ptr(655)},
		{Title: "A Trade of Blood by Robert Jackson Bennett [ENG / M4B] [VIP]", Format: "audiobook", IndexerName: "myanonamouse", SizeBytes: ptr(int64(815_270_000)), Seeders: ptr(526)},
	}
}

func TestBooksPlain(t *testing.T) {
	var buf bytes.Buffer
	Books(&buf, sampleBooks(), Options{Plain: true, Width: 100})
	out := buf.String()

	assert.Contains(t, out, "TITLE")
	assert.Contains(t, out, "AUTHOR")
	assert.Contains(t, out, "EA   1  A Trade of Blood", "plain mode spells owned formats as letters")
	assert.Contains(t, out, "-    2  Foundryside")
	assert.Contains(t, out, "★4.2")
	assert.Contains(t, out, "E ebook  A audiobook")
	assert.NotContains(t, out, "\x1b[")
}

func TestReleasesPlain(t *testing.T) {
	var buf bytes.Buffer
	Releases(&buf, sampleReleases(), Options{Plain: true, Width: 120})
	out := buf.String()

	assert.Contains(t, out, "FORMAT")
	assert.Contains(t, out, "SEED")
	assert.Contains(t, out, "5.0 MB")
	assert.Contains(t, out, "815.3 MB")
	assert.Contains(t, out, "myanonamouse", "indexer suffix is stripped")
	assert.NotContains(t, out, "_prowlarr")
	// no dots, no legend, no ownership claims
	lines := strings.Split(out, "\n")
	assert.True(t, strings.HasPrefix(lines[1], "   1  A Trade"), "row: %q", lines[1])
	assert.NotContains(t, out, "you have it")
}

// A row as wide as the terminal makes it wrap, which printed a stray "G"
// (from RATING) on its own line. Every line must stay narrower than the width.
func TestTablesNeverWrap(t *testing.T) {
	for _, width := range []int{80, 100, 140} {
		var buf bytes.Buffer
		Books(&buf, sampleBooks(), Options{Plain: true, Width: width})
		Releases(&buf, sampleReleases(), Options{Plain: true, Width: width})
		for _, line := range strings.Split(buf.String(), "\n") {
			assert.Less(t, lipgloss.Width(line), width, "width %d: line too wide: %q", width, line)
		}
	}
}

func TestBooksRichDisablesColorForNonTTY(t *testing.T) {
	var buf bytes.Buffer
	Books(&buf, sampleBooks(), Options{Width: 100})
	assert.False(t, strings.Contains(buf.String(), "\x1b["), "a bytes.Buffer isn't a terminal, so no ANSI codes")
}

func TestConfirmPlain(t *testing.T) {
	var buf bytes.Buffer
	Confirm(&buf, sampleBooks()[0], sampleReleases()[0], Options{Plain: true, Width: 100})
	out := buf.String()

	assert.Contains(t, out, "Ready to download")
	assert.Contains(t, out, "BOOK     A Trade of Blood")
	assert.Contains(t, out, "Robert Jackson Bennett · 2026")
	assert.Contains(t, out, "RELEASE  A Trade of Blood by Robert Jackson Bennett [ENG / EPUB] [VIP]")
	assert.Contains(t, out, "epub · 5.0 MB · 654 seeders · myanonamouse")
	assert.Contains(t, out, "Files will be named from the book above")
	assert.NotContains(t, out, "\x1b[")
	for _, line := range strings.Split(out, "\n") {
		assert.Less(t, lipgloss.Width(line), 100, line)
	}
}
