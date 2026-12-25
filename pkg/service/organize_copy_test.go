package service

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tree lists everything under root, folders with a trailing slash.
func tree(t *testing.T, root string) []string {
	t.Helper()
	out := []string{}
	require.NoError(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(root, p)
		if err == nil && rel != "." && !d.IsDir() {
			out = append(out, filepath.ToSlash(rel))
		}
		return err
	}))
	sort.Strings(out)
	return out
}

func (f organizeFixture) addBook(t *testing.T, path string) uint {
	t.Helper()
	id := f.addCompleted(t, path).ID
	require.NoError(t, f.repo.AttachMetadata(context.Background(), id, dao.CanonicalWork{Title: "Kindred", Authors: []string{"Octavia E. Butler"}, Year: 1979}))
	return id
}

func TestCopyByID_SplitsKindsAndKeepsTheDownload(t *testing.T) {
	f := newOrganizeFixture(t)
	src := filepath.Join(t.TempDir(), "Release.Name")
	for _, name := range []string{"CD1/01.mp3", "CD2/01.mp3", "booklet.pdf", "cover.jpg"} {
		writeFile(t, filepath.Join(src, name))
	}
	before := tree(t, src)

	item, err := f.svc.CopyByID(context.Background(), f.addBook(t, src), f.cfg)
	require.NoError(t, err)
	require.NoError(t, item.Err)

	assert.Equal(t, before, tree(t, src), "the download must stay as it is")
	assert.Equal(t, []string{"Octavia E. Butler/Kindred (1979)/Kindred (1979) - 01.mp3", "Octavia E. Butler/Kindred (1979)/Kindred (1979) - 02.mp3"}, tree(t, f.cfg.AudiobookPath))
	assert.Equal(t, []string{"Octavia E. Butler/Kindred (1979).pdf"}, tree(t, f.cfg.LibraryPath))
}

func TestCopyByID_NeverOverwritesAndSecondTimeIsNoOp(t *testing.T) {
	f := newOrganizeFixture(t)
	mine := writeFile(t, filepath.Join(f.cfg.LibraryPath, "Octavia E. Butler", "Kindred (1979).epub"))
	require.NoError(t, os.WriteFile(mine, []byte("mine"), 0o644))
	id := f.addBook(t, writeFile(t, filepath.Join(t.TempDir(), "x.epub")))

	item, err := f.svc.CopyByID(context.Background(), id, f.cfg)
	require.NoError(t, err)
	require.NoError(t, item.Err)
	assert.Equal(t, "Octavia E. Butler/Kindred (1979)_2.epub", item.Dest)
	assert.Equal(t, filepath.Join(f.cfg.LibraryPath, item.Dest), f.storedPath(t, id))
	kept, _ := os.ReadFile(mine)
	assert.Equal(t, "mine", string(kept))

	item, err = f.svc.CopyByID(context.Background(), id, f.cfg)
	require.NoError(t, err)
	assert.True(t, item.Already)
	assert.Len(t, tree(t, f.cfg.LibraryPath), 2)
}

func TestCopyByID_FailureLeavesNothing(t *testing.T) {
	f := newOrganizeFixture(t)
	src := filepath.Join(t.TempDir(), "r")
	for _, name := range []string{"a.pdf", "b.mp3"} {
		writeFile(t, filepath.Join(src, name))
	}
	// The second kind can't be placed: a file is where the author's folder should be.
	writeFile(t, filepath.Join(f.cfg.AudiobookPath, "Octavia E. Butler"))
	id := f.addBook(t, src)

	item, err := f.svc.CopyByID(context.Background(), id, f.cfg)
	require.NoError(t, err)
	var folder *FolderError
	require.ErrorAs(t, item.Err, &folder)
	assert.Equal(t, f.cfg.AudiobookPath, folder.Folder)
	assert.Empty(t, tree(t, f.cfg.LibraryPath))
	assert.Equal(t, []string{"Octavia E. Butler"}, tree(t, f.cfg.AudiobookPath))
	assert.Equal(t, []string{"a.pdf", "b.mp3"}, tree(t, src))
	assert.Equal(t, src, f.storedPath(t, id))
}

func TestCopyByID_InterruptedCopyIsCleared(t *testing.T) {
	f := newOrganizeFixture(t)
	id := f.addBook(t, writeFile(t, filepath.Join(t.TempDir(), "x.epub")))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	roots, err := resolveRoots(f.cfg)
	require.NoError(t, err)
	_, err = copyEntry(ctx, f.storedPath(t, id), roots, ".stage", f.cfg.Template, nil)
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, tree(t, f.cfg.LibraryPath))

	writeFile(t, filepath.Join(f.cfg.LibraryPath, ".lamplight-copy-1", "half.epub"))
	require.EqualValues(t, 1, id)
	item, err := f.svc.CopyByID(context.Background(), id, f.cfg)
	require.NoError(t, err)
	require.NoError(t, item.Err)
	assert.Equal(t, []string{"Octavia E. Butler/Kindred (1979).epub"}, tree(t, f.cfg.LibraryPath))
}

func TestCopyByID_IgnoresLinksAndOtherFiles(t *testing.T) {
	f := newOrganizeFixture(t)
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "movie.mkv"))
	require.NoError(t, os.Symlink(writeFile(t, filepath.Join(t.TempDir(), "secret")), filepath.Join(src, "book.epub")))

	item, err := f.svc.CopyByID(context.Background(), f.addBook(t, src), f.cfg)
	require.NoError(t, err)
	assert.ErrorIs(t, item.Err, ErrNoBookFiles)
	assert.Empty(t, tree(t, f.cfg.LibraryPath))
}

func TestOrganizeDir_SameNamesInSubfoldersAreAllKept(t *testing.T) {
	root, src := t.TempDir(), filepath.Join(t.TempDir(), "Release")
	for _, name := range []string{"CD1/01.mp3", "CD2/01.mp3"} {
		writeFile(t, filepath.Join(src, name))
	}
	_, err := organizeDir(src, root, "", "", "{author}/{title}", false, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"uncategorized/Release/CD1/01.mp3", "uncategorized/Release/CD2/01.mp3"}, tree(t, root))
}

func TestCopyByID_MissingFolderIsNotCreated(t *testing.T) {
	f := newOrganizeFixture(t)
	f.cfg.LibraryPath = filepath.Join(t.TempDir(), "disk", "books")
	item, err := f.svc.CopyByID(context.Background(), f.addBook(t, writeFile(t, filepath.Join(t.TempDir(), "x.epub"))), f.cfg)
	require.NoError(t, err)
	var folder *FolderError
	require.ErrorAs(t, item.Err, &folder)
	assert.ErrorIs(t, item.Err, os.ErrNotExist)
	assert.NoDirExists(t, f.cfg.LibraryPath)
}
