package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNamesForBook(t *testing.T) {
	const b = "Dune - Frank Herbert"
	for name, c := range map[string]struct{ files, want []string }{
		"formats":             {[]string{"/d/F.Herbert_DUNE.(v5.0)[RG].EPUB", "/d/dune-rg.mobi"}, []string{b + ".epub", b + ".mobi"}},
		"collection":          {[]string{"/d/1 Dune.epub", "/d/2 Dune Messiah.epub"}, []string{"1 Dune.epub", "2 Dune Messiah.epub"}},
		"collection, mixed":   {[]string{"/d/Dune.epub", "/d/Dune Messiah.epub", "/d/Heretics.pdf"}, []string{"Dune.epub", "Dune Messiah.epub", "Heretics.pdf"}},
		"parts":               {[]string{"/d/dune_rg_10.mp3", "/d/dune_rg_2.mp3", "/d/dune_rg_1.mp3"}, []string{b + " - 03.mp3", b + " - 02.mp3", b + " - 01.mp3"}},
		"parts in folders":    {[]string{"/d/CD2/01.mp3", "/d/CD1/02.mp3", "/d/CD1/01.mp3"}, []string{b + " - 03.mp3", b + " - 02.mp3", b + " - 01.mp3"}},
		"chapters":            {[]string{"/d/01 Prologue.mp3", "/d/02 Arrakis.mp3"}, []string{"01 Prologue.mp3", "02 Arrakis.mp3"}},
		"one without number":  {[]string{"/d/Dune 1.mp3", "/d/Dune 2.mp3", "/d/Credits.mp3"}, []string{"Dune 1.mp3", "Dune 2.mp3", "Credits.mp3"}},
		"same number twice":   {[]string{"/d/1.mp3", "/d/01.mp3"}, []string{"1.mp3", "01.mp3"}},
		"comics":              {[]string{"/d/Dune 01.cbz", "/d/Dune 02.cbr"}, []string{"Dune 01.cbz", "Dune 02.cbr"}},
		"audio with an ebook": {[]string{"/d/a1.mp3", "/d/a2.mp3", "/d/x.epub"}, []string{b + " - 01.mp3", b + " - 02.mp3", b + ".epub"}},
	} {
		assert.Equal(t, c.want, namesForBook(c.files, b), name)
	}

	var many []string
	for i := range 120 {
		many = append(many, fmt.Sprintf("/d/%d.mp3", i+1))
	}
	got := namesForBook(many, b)
	assert.Equal(t, b+" - 001.mp3", got[0])
	assert.Equal(t, b+" - 120.mp3", got[119])
}

// Each part keeps its own content, and the download keeps its names.
func TestCopyByID_PartsAreNamedAfterTheBook(t *testing.T) {
	f := newOrganizeFixture(t)
	f.cfg.Template = "{author}/{title}/{title} - {author}"
	src := filepath.Join(t.TempDir(), "O.Butler-KINDRED-[RG]-MP3")
	for i := 1; i <= 11; i++ {
		p := writeFile(t, filepath.Join(src, fmt.Sprintf("kindred_rg_%d.mp3", i)))
		require.NoError(t, os.WriteFile(p, fmt.Append(nil, "part ", i), 0o644))
	}
	before := tree(t, src)
	item, err := f.svc.CopyByID(context.Background(), f.addBook(t, src), f.cfg)
	require.NoError(t, err)
	require.NoError(t, item.Err)
	assert.Equal(t, before, tree(t, src))
	assert.Len(t, tree(t, f.cfg.AudiobookPath), 11)
	for i := 1; i <= 11; i++ {
		got, err := os.ReadFile(filepath.Join(f.cfg.AudiobookPath, fmt.Sprintf("Octavia E. Butler/Kindred/Kindred - Octavia E. Butler - %02d.mp3", i)))
		require.NoError(t, err)
		assert.Equal(t, fmt.Sprint("part ", i), string(got))
	}
}

// Without an author and without tags, the chosen title still beats the release's name.
func TestCopyByID_ChosenTitleWithoutAuthor(t *testing.T) {
	for _, names := range [][]string{{"x.epub"}, {"x.epub", "y.mobi"}} {
		f := newOrganizeFixture(t)
		f.cfg.Template = "{author}/{title}/{title} - {author}"
		src := filepath.Join(t.TempDir(), "BEOWULF.(v5)[RG]")
		for _, n := range names {
			writeFile(t, filepath.Join(src, n))
		}
		id := f.addCompleted(t, src).ID
		require.NoError(t, f.repo.AttachMetadata(context.Background(), id, dao.CanonicalWork{Title: "Beowulf"}))
		item, err := f.svc.CopyByID(context.Background(), id, f.cfg)
		require.NoError(t, err)
		require.NoError(t, item.Err)
		assert.Equal(t, "library", item.Placed)
		assert.Contains(t, tree(t, f.cfg.LibraryPath), "Unknown/Beowulf/Beowulf - Unknown.epub")
		assert.Len(t, tree(t, f.cfg.LibraryPath), len(names))
	}
}
