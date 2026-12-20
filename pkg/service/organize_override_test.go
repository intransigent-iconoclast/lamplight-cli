package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/entity"
	utils "github.com/intransigent-iconoclast/lamplight-cli/pkg/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A confirmed canonical override must drive naming even when the file's embedded
// tags are garbled (the audiobook-chapter-title problem). Here the embedded tag
// says "A Trade of Blood- Intro" but the resolved work is "A Trade of Blood".
func TestOrganizeFile_CanonicalOverride_WinsOverEmbeddedTags(t *testing.T) {
	libraryRoot := t.TempDir()
	src := makeOrganizeMP3InDir(t, t.TempDir(), "book.mp3", "A Trade of Blood- Intro", "Robert Jackson Bennett", "2026")

	override := &utils.BookMetadata{Title: "A Trade of Blood", Author: "Robert Jackson Bennett", Year: "2026"}
	relPath, placed, err := organizeFile(src, libraryRoot, "", "", "{author}/{title} ({year})", false, override)
	require.NoError(t, err)

	assert.Equal(t, "library", placed)
	assert.Equal(t, filepath.Join("Robert Jackson Bennett", "A Trade of Blood (2026).mp3"), relPath)
	_, statErr := os.Stat(filepath.Join(libraryRoot, "Robert Jackson Bennett", "A Trade of Blood (2026).mp3"))
	assert.NoError(t, statErr)
	// the garbled embedded title must NOT have been used
	_, statErr = os.Stat(filepath.Join(libraryRoot, "Robert Jackson Bennett", "A Trade of Blood- Intro (2026).mp3"))
	assert.True(t, os.IsNotExist(statErr))
}

// Without an override, naming falls back to embedded tags (unchanged behavior).
func TestOrganizeFile_NoOverride_UsesEmbeddedTags(t *testing.T) {
	libraryRoot := t.TempDir()
	src := makeOrganizeMP3InDir(t, t.TempDir(), "book.mp3", "Scion", "Author Name", "2025")

	relPath, _, err := organizeFile(src, libraryRoot, "", "", "{author}/{title} ({year})", false, nil)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join("Author Name", "Scion (2025).mp3"), relPath)
}

// An incomplete override (no author) falls back to embedded tags rather than
// producing a broken name.
func TestOrganizeFile_IncompleteOverride_FallsBackToTags(t *testing.T) {
	libraryRoot := t.TempDir()
	src := makeOrganizeMP3InDir(t, t.TempDir(), "book.mp3", "Scion", "Author Name", "2025")

	override := &utils.BookMetadata{Title: "Scion Canonical"} // no author → incomplete
	relPath, _, err := organizeFile(src, libraryRoot, "", "", "{author}/{title} ({year})", false, override)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join("Author Name", "Scion (2025).mp3"), relPath)
}

// The multi-file split still applies the canonical override to the named folder.
func TestOrganizeDir_CanonicalOverride_NamesFolder(t *testing.T) {
	libraryRoot := t.TempDir()
	audiobookRoot := t.TempDir()
	srcDir := t.TempDir()

	makeOrganizeMP3InDir(t, srcDir, "01.mp3", "Opening Credits", "Robert Jackson Bennett", "2026")
	makeOrganizeMP3InDir(t, srcDir, "02.mp3", "Chapter One", "Robert Jackson Bennett", "2026")

	override := &utils.BookMetadata{Title: "A Trade of Blood", Author: "Robert Jackson Bennett", Year: "2026"}
	res, err := organizeDir(srcDir, libraryRoot, audiobookRoot, "", "{author}/{title} ({year})", false, override)
	require.NoError(t, err)

	assert.Equal(t, filepath.Join("Robert Jackson Bennett", "A Trade of Blood (2026)"), res.Dest)
	_, statErr := os.Stat(filepath.Join(audiobookRoot, "Robert Jackson Bennett", "A Trade of Blood (2026)", "01.mp3"))
	assert.NoError(t, statErr)
}

func TestCanonicalOverride(t *testing.T) {
	// unconfirmed → nil
	assert.Nil(t, canonicalOverride(entity.DownloadHistory{BookTitle: "X", MetadataConfirmed: false}))
	// confirmed but empty title → nil
	assert.Nil(t, canonicalOverride(entity.DownloadHistory{MetadataConfirmed: true}))
	// confirmed with fields → populated meta
	m := canonicalOverride(entity.DownloadHistory{
		MetadataConfirmed: true,
		BookTitle:         "A Trade of Blood",
		BookAuthor:        "Robert Jackson Bennett",
		BookYear:          2026,
	})
	require.NotNil(t, m)
	assert.Equal(t, "A Trade of Blood", m.Title)
	assert.Equal(t, "Robert Jackson Bennett", m.Author)
	assert.Equal(t, "2026", m.Year)
}
