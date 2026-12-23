package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/entity"
	utils "github.com/intransigent-iconoclast/lamplight-cli/pkg/util"
)

// FolderError is a failure of a library folder, not of the download.
type FolderError struct {
	Folder string
	Err    error
}

func (e *FolderError) Error() string { return "library folder " + e.Folder + ": " + e.Err.Error() }
func (e *FolderError) Unwrap() error { return e.Err }

// CopyByID files a history entry like OrganizeByID, but leaves the download as it is, so
// the download client can go on sharing it.
//
// Files are first copied to a hidden folder in the library they belong in, and get their
// final names once everything has arrived. After a failure nothing of it is left there.
// Only one copy of the same entry may run at a time.
//
// The library folders have to exist: one that is missing is more likely on a disk that
// isn't connected than new. The item's Err is a *FolderError when a library folder is the
// problem, and ErrNoBookFiles when there is nothing to file.
func (s *OrganizeService) CopyByID(ctx context.Context, id uint, cfg *entity.LibraryConfig) (*OrganizeItem, error) {
	return s.byID(ctx, id, cfg, func(src string, roots libraryRoots, entry entity.DownloadHistory) (organizeResult, error) {
		return copyEntry(ctx, src, roots, fmt.Sprintf(".lamplight-copy-%d", id), cfg.Template, canonicalOverride(entry))
	}, false)
}

func copyEntry(ctx context.Context, src string, roots libraryRoots, stage, tmpl string, override *utils.BookMetadata) (res organizeResult, err error) {
	info, err := os.Stat(src)
	if err != nil {
		return res, fmt.Errorf("can't access '%s': %w", filepath.Base(src), err)
	}
	base, found := filepath.Dir(src), []string{src}
	if info.IsDir() {
		base = src
		if found, err = collectBookFiles(src); err != nil {
			return res, fmt.Errorf("scan directory: %w", err)
		}
	}
	var files []string
	for _, f := range found {
		// A link could lead anywhere on this computer, and a download is made by others.
		if info, err := os.Lstat(f); err == nil && info.Mode().IsRegular() && IsBookFile(f) {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return res, ErrNoBookFiles
	}

	order, byRoot := groupByRoot(files, roots.library, roots.audiobook, roots.comics)
	placements := map[string]placement{}
	defer func() {
		for _, root := range order {
			_ = os.RemoveAll(filepath.Join(root, stage))
		}
		if err != nil {
			for _, p := range placements {
				_ = os.RemoveAll(p.absDest) // a new name, so nothing else is in it
			}
		}
	}()

	for _, root := range order {
		if info, err := os.Stat(root); err != nil {
			return res, &FolderError{root, err}
		} else if !info.IsDir() {
			return res, &FolderError{root, errors.New("not a folder")}
		}
	}
	staged := map[string][]string{}
	for _, root := range order {
		dir := filepath.Join(root, stage)
		if err := os.RemoveAll(dir); err != nil { // left by a copy that was interrupted
			return res, &FolderError{root, err}
		}
		for _, f := range byRoot[root] {
			rel, err := filepath.Rel(base, f)
			if err != nil {
				return res, err
			}
			dst := filepath.Join(dir, rel)
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return res, &FolderError{root, err}
			}
			if err := copyFile(ctx, f, dst); err != nil {
				var at *fs.PathError
				if errors.As(err, &at) && at.Path == dst {
					return res, &FolderError{root, err}
				}
				return res, fmt.Errorf("copy %s: %w", filepath.Base(f), err)
			}
			staged[root] = append(staged[root], dst)
		}
	}
	for _, root := range order {
		var p placement
		if group := staged[root]; len(group) == 1 {
			p, err = organizeFile(group[0], roots.library, roots.audiobook, roots.comics, tmpl, false, override)
		} else {
			p, err = organizeFolderGroup(group, root, filepath.Base(src), tmpl, false, override)
		}
		if p.absDest != "" {
			placements[root] = p
		}
		if err != nil {
			return res, &FolderError{root, err}
		}
	}
	return summarize(order, byRoot, placements, roots.audiobook, roots.comics), nil
}

// copyFile copies src to dst, which must not exist, and waits until it is on the disk.
func copyFile(ctx context.Context, src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if e := out.Close(); err == nil {
			err = e
		}
	}()
	if _, err := io.Copy(out, cancelReader{ctx, in}); err != nil {
		return err
	}
	return out.Sync()
}

type cancelReader struct {
	ctx context.Context
	r   io.Reader
}

func (c cancelReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
