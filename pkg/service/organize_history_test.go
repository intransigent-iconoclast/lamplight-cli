package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/entity"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// openServiceTestDB opens a throwaway database in the test's temp directory.
func openServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.sqlite")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&entity.DownloadHistory{}, &entity.Downloader{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

type organizeFixture struct {
	svc  *OrganizeService
	repo *repository.HistoryRepository
	cfg  *entity.LibraryConfig
}

func newOrganizeFixture(t *testing.T) organizeFixture {
	t.Helper()
	repo := repository.NewHistoryRepository(openServiceTestDB(t))
	return organizeFixture{
		svc:  NewOrganizeService(repo),
		repo: repo,
		cfg: &entity.LibraryConfig{
			LibraryPath:   t.TempDir(),
			AudiobookPath: t.TempDir(),
			ComicsPath:    t.TempDir(),
			Template:      entity.DefaultTemplate,
		},
	}
}

func (f organizeFixture) addCompleted(t *testing.T, path string) *entity.DownloadHistory {
	t.Helper()
	entry := &entity.DownloadHistory{Title: "entry", Link: path, FilePath: path, Status: entity.StatusCompleted}
	require.NoError(t, f.repo.Save(context.Background(), entry))
	return entry
}

func (f organizeFixture) storedPath(t *testing.T, id uint) string {
	t.Helper()
	entry, err := f.repo.FindByID(context.Background(), id)
	require.NoError(t, err)
	return entry.FilePath
}

func writeFile(t *testing.T, path string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("junk"), 0o644))
	return path
}

func TestOrganizeCompleted_StoresAbsolutePathAndSecondPassIsNoOp(t *testing.T) {
	cases := map[string]struct {
		source   func(t *testing.T) string
		prepare  func(t *testing.T, cfg *entity.LibraryConfig)
		wantDest string
		wantPath func(cfg *entity.LibraryConfig) string
	}{
		"library file": {
			source:   func(t *testing.T) string { return makeOrganizeEPUB(t, "Dune", "Frank Herbert", "1965") },
			wantDest: "Frank Herbert/Dune (1965).epub",
			wantPath: func(c *entity.LibraryConfig) string {
				return filepath.Join(c.LibraryPath, "Frank Herbert", "Dune (1965).epub")
			},
		},
		"uncategorized file": {
			source:   func(t *testing.T) string { return writeFile(t, filepath.Join(t.TempDir(), "mystery.epub")) },
			wantDest: "uncategorized/mystery.epub",
			wantPath: func(c *entity.LibraryConfig) string {
				return filepath.Join(c.LibraryPath, "uncategorized", "mystery.epub")
			},
		},
		"audiobook folder": {
			source: func(t *testing.T) string {
				dir := t.TempDir()
				makeOrganizeMP3InDir(t, dir, "01.mp3", "Dune", "Frank Herbert", "1965")
				makeOrganizeMP3InDir(t, dir, "02.mp3", "Dune", "Frank Herbert", "1965")
				return dir
			},
			wantDest: "Frank Herbert/Dune (1965)",
			wantPath: func(c *entity.LibraryConfig) string {
				return filepath.Join(c.AudiobookPath, "Frank Herbert", "Dune (1965)")
			},
		},
		"audiobook folder renamed on conflict": {
			source: func(t *testing.T) string {
				dir := t.TempDir()
				makeOrganizeMP3InDir(t, dir, "01.mp3", "Dune", "Frank Herbert", "1965")
				makeOrganizeMP3InDir(t, dir, "02.mp3", "Dune", "Frank Herbert", "1965")
				return dir
			},
			prepare: func(t *testing.T, c *entity.LibraryConfig) {
				require.NoError(t, os.MkdirAll(filepath.Join(c.AudiobookPath, "Frank Herbert", "Dune (1965)"), 0o755))
			},
			wantDest: "Frank Herbert/Dune (1965)",
			wantPath: func(c *entity.LibraryConfig) string {
				return filepath.Join(c.AudiobookPath, "Frank Herbert", "Dune (1965)_2")
			},
		},
		"uncategorized comics folder": {
			source: func(t *testing.T) string {
				dir := filepath.Join(t.TempDir(), "Saga")
				writeFile(t, filepath.Join(dir, "1.cbz"))
				writeFile(t, filepath.Join(dir, "2.cbz"))
				return dir
			},
			wantDest: "uncategorized/Saga",
			wantPath: func(c *entity.LibraryConfig) string {
				return filepath.Join(c.ComicsPath, "uncategorized", "Saga")
			},
		},
		"single-file folder": {
			source: func(t *testing.T) string {
				dir := t.TempDir()
				makeOrganizeEPUBInDir(t, dir, "x.epub", "Dune", "Frank Herbert", "1965")
				return dir
			},
			wantDest: "Frank Herbert/Dune (1965).epub",
			wantPath: func(c *entity.LibraryConfig) string {
				return filepath.Join(c.LibraryPath, "Frank Herbert", "Dune (1965).epub")
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newOrganizeFixture(t)
			if tc.prepare != nil {
				tc.prepare(t, f.cfg)
			}
			entry := f.addCompleted(t, tc.source(t))

			first, err := f.svc.OrganizeCompleted(context.Background(), f.cfg, false)
			require.NoError(t, err)
			require.Equal(t, 1, first.Moved, "%+v", first.Items)
			assert.Equal(t, tc.wantDest, first.Items[0].Dest)
			assert.Empty(t, first.Items[0].Warning)

			want := tc.wantPath(f.cfg)
			assert.Equal(t, want, f.storedPath(t, entry.ID))
			_, statErr := os.Stat(want)
			assert.NoError(t, statErr)

			second, err := f.svc.OrganizeCompleted(context.Background(), f.cfg, false)
			require.NoError(t, err)
			assert.Equal(t, 1, second.Already, "%+v", second.Items)
			assert.Zero(t, second.Moved)
			assert.Zero(t, second.Skipped)
			assert.Equal(t, want, f.storedPath(t, entry.ID))
		})
	}
}

func TestOrganizeCompleted_RespectsPathBoundaries(t *testing.T) {
	f := newOrganizeFixture(t)
	base := t.TempDir()
	f.cfg.LibraryPath = filepath.Join(base, "lib")
	src := makeOrganizeEPUBInDir(t, base, "x.epub", "Dune", "Frank Herbert", "1965")
	sibling := filepath.Join(base, "library2", "x.epub")
	require.NoError(t, os.MkdirAll(filepath.Dir(sibling), 0o755))
	require.NoError(t, os.Rename(src, sibling))
	f.addCompleted(t, sibling)

	report, err := f.svc.OrganizeCompleted(context.Background(), f.cfg, false)
	require.NoError(t, err)
	assert.Equal(t, 1, report.Moved)
	assert.Zero(t, report.Already)
}

func TestOrganizeCompleted_TrailingSlashRoot(t *testing.T) {
	f := newOrganizeFixture(t)
	f.addCompleted(t, writeFile(t, filepath.Join(f.cfg.LibraryPath, "A", "B.epub")))
	f.cfg.LibraryPath += string(filepath.Separator)

	report, err := f.svc.OrganizeCompleted(context.Background(), f.cfg, false)
	require.NoError(t, err)
	assert.Equal(t, 1, report.Already)
}

func TestOrganizeCompleted_LegacyRelativePaths(t *testing.T) {
	f := newOrganizeFixture(t)
	writeFile(t, filepath.Join(f.cfg.LibraryPath, "Frank Herbert", "Dune (1965).epub"))
	writeFile(t, filepath.Join(f.cfg.LibraryPath, "uncategorized", "mystery.epub"))
	writeFile(t, filepath.Join(f.cfg.AudiobookPath, "Frank Herbert", "Dune (1965)", "01.mp3"))
	writeFile(t, filepath.Join(f.cfg.ComicsPath, "uncategorized", "Saga", "1.cbz"))
	for _, p := range []string{"Frank Herbert/Dune (1965).epub", "mystery.epub", "Frank Herbert/Dune (1965)", "Saga"} {
		f.addCompleted(t, p)
	}
	// Not in any root, or pointing outside one: still reported as skipped.
	f.addCompleted(t, "Nobody/Missing.epub")
	f.addCompleted(t, "../"+filepath.Base(f.cfg.LibraryPath))

	report, err := f.svc.OrganizeCompleted(context.Background(), f.cfg, false)
	require.NoError(t, err)
	assert.Equal(t, 4, report.Already)
	assert.Equal(t, 2, report.Skipped)
	assert.Zero(t, report.Moved)
}

func TestOrganizeCompleted_EmptyLibraryPath_Errors(t *testing.T) {
	f := newOrganizeFixture(t)
	f.cfg.LibraryPath = ""
	_, err := f.svc.OrganizeCompleted(context.Background(), f.cfg, false)
	assert.ErrorContains(t, err, "library path is not configured")
}

func TestOrganizeByID_UsesConfirmedMetadataAndLeavesOthersAlone(t *testing.T) {
	f := newOrganizeFixture(t)
	ctx := context.Background()
	src := makeOrganizeEPUB(t, "garbled", "wrong", "1900")
	entry := &entity.DownloadHistory{
		Title: "dune.retail", Link: "a", FilePath: src, Status: entity.StatusCompleted,
		BookTitle: "Dune", BookAuthor: "Frank Herbert", BookYear: 1965, MetadataConfirmed: true,
	}
	require.NoError(t, f.repo.Save(ctx, entry))
	otherSrc := makeOrganizeEPUB(t, "Emma", "Jane Austen", "1815")
	other := f.addCompleted(t, otherSrc)

	// Dry run: reports the destination, changes nothing.
	item, err := f.svc.OrganizeByID(ctx, entry.ID, f.cfg, true)
	require.NoError(t, err)
	require.NoError(t, item.Err)
	assert.Equal(t, "Frank Herbert/Dune (1965).epub", item.Dest)
	assert.FileExists(t, src)
	assert.Equal(t, src, f.storedPath(t, entry.ID))

	item, err = f.svc.OrganizeByID(ctx, entry.ID, f.cfg, false)
	require.NoError(t, err)
	require.NoError(t, item.Err)
	assert.Equal(t, "Frank Herbert/Dune (1965).epub", item.Dest)
	want := filepath.Join(f.cfg.LibraryPath, "Frank Herbert", "Dune (1965).epub")
	assert.FileExists(t, want)
	assert.Equal(t, want, f.storedPath(t, entry.ID))

	item, err = f.svc.OrganizeByID(ctx, entry.ID, f.cfg, false)
	require.NoError(t, err)
	assert.True(t, item.Already)

	assert.FileExists(t, otherSrc)
	assert.Equal(t, otherSrc, f.storedPath(t, other.ID))
}

func TestOrganizeByID_Errors(t *testing.T) {
	f := newOrganizeFixture(t)
	ctx := context.Background()

	for _, id := range []uint{0, 999} {
		f.addCompleted(t, "/gone.epub")
		_, err := f.svc.OrganizeByID(ctx, id, f.cfg, false)
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	}

	active := &entity.DownloadHistory{Title: "x", Link: "x", FilePath: "/x.epub", Status: entity.StatusDownloading}
	require.NoError(t, f.repo.Save(ctx, active))
	_, err := f.svc.OrganizeByID(ctx, active.ID, f.cfg, false)
	assert.ErrorContains(t, err, "isn't completed")

	_, err = f.svc.OrganizeByID(ctx, f.addCompleted(t, "").ID, f.cfg, false)
	assert.ErrorContains(t, err, "no file path")

	item, err := f.svc.OrganizeByID(ctx, f.addCompleted(t, filepath.Join(t.TempDir(), "gone.epub")).ID, f.cfg, false)
	require.NoError(t, err)
	assert.Error(t, item.Err)
}
