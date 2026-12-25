package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// With a folder for each book in the template, a book gets the same folder whether it
// is one file or many, and two audio versions never share one.
func TestCopyByID_FolderForEachBook(t *testing.T) {
	f := newOrganizeFixture(t)
	f.cfg.Template = "{author}/{title}/{title} - {author}"
	file := func(names ...string) {
		t.Helper()
		src := filepath.Join(t.TempDir(), "Release.Name")
		if len(names) == 1 {
			src = filepath.Join(src, names[0])
		}
		for _, name := range names {
			if len(names) == 1 {
				name = ""
			}
			writeFile(t, filepath.Join(src, name))
		}
		id := f.addBook(t, src)
		item, err := f.svc.CopyByID(context.Background(), id, f.cfg)
		require.NoError(t, err)
		require.NoError(t, item.Err)
		_, err = os.Stat(f.storedPath(t, id))
		assert.NoError(t, err)
	}
	book := "Octavia E. Butler/Kindred"

	file("01.mp3", "02.mp3", "booklet.pdf")
	assert.Equal(t, []string{book + "/Kindred - Octavia E. Butler - 01.mp3", book + "/Kindred - Octavia E. Butler - 02.mp3"}, tree(t, f.cfg.AudiobookPath))
	assert.Equal(t, []string{book + "/Kindred - Octavia E. Butler.pdf"}, tree(t, f.cfg.LibraryPath))

	file("x.epub") // another format of an ebook goes with it
	assert.Equal(t, []string{book + "/Kindred - Octavia E. Butler.epub", book + "/Kindred - Octavia E. Butler.pdf"}, tree(t, f.cfg.LibraryPath))

	file("x.m4b")
	file("y.m4b")
	assert.Equal(t, []string{book + "/Kindred - Octavia E. Butler - 01.mp3", book + "/Kindred - Octavia E. Butler - 02.mp3",
		book + "_2/Kindred - Octavia E. Butler.m4b", book + "_3/Kindred - Octavia E. Butler.m4b"}, tree(t, f.cfg.AudiobookPath))
}

func TestBookFolder(t *testing.T) {
	for tmpl, want := range map[string]string{
		"{author}/{title}/{title} - {author}": "{author}/{title}",
		"{title}/{title}":                     "{title}",
		"{author}/{title} ({year})":           "{author}/{title} ({year})",
		"{author}/{title}":                    "{author}/{title}",
		"{title}":                             "{title}",
	} {
		assert.Equal(t, want, bookFolder(tmpl), tmpl)
	}
}
