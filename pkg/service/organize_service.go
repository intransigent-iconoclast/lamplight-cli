package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/entity"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/repository"
	utils "github.com/intransigent-iconoclast/lamplight-cli/pkg/util"
)

// bookExtensions are the file types we'll process.
var bookExtensions = map[string]bool{
	".epub": true,
	".pdf":  true,
	".mobi": true,
	".azw":  true,
	".azw3": true,
	".mp3":  true,
	".m4b":  true,
	".m4a":  true,
	".flac": true,
	".ogg":  true,
	".opus": true,
	".aax":  true,
	".aa":   true,
	".cbz":  true,
	".cbr":  true,
}

// audioExtensions identifies audiobook file types for path routing.
var audioExtensions = map[string]bool{
	".mp3":  true,
	".m4b":  true,
	".m4a":  true,
	".flac": true,
	".ogg":  true,
	".opus": true,
	".aax":  true,
	".aa":   true,
}

// comicExtensions identifies comic/manga file types for path routing.
var comicExtensions = map[string]bool{
	".cbz": true,
	".cbr": true,
}

// IsBookFile reports whether a path has a recognized book/media extension.
func IsBookFile(path string) bool {
	return bookExtensions[strings.ToLower(filepath.Ext(path))]
}

// ErrNoBookFiles says that a download holds no file of a known kind.
var ErrNoBookFiles = errors.New("no book files found inside")

// OrganizeService moves completed downloads into the configured library. It holds
// no presentation logic — callers render OrganizeReport / OrganizeItem as they like.
type OrganizeService struct {
	histRepo *repository.HistoryRepository
}

func NewOrganizeService(histRepo *repository.HistoryRepository) *OrganizeService {
	return &OrganizeService{histRepo: histRepo}
}

// OrganizeItem is the outcome of organizing one download (or manual path).
type OrganizeItem struct {
	Title      string
	Placed     string   // "library" | "uncategorized"
	Dest       string   // relative destination to display
	Companions []string // extra files from the same download routed to other libraries
	Already    bool     // already inside a library root (no-op)
	Warning    string   // non-fatal: filed, but the new location couldn't be saved to history
	Err        error
}

// organizeResult is the outcome of organizing one entry (file or directory).
// A multi-file download whose files belong to different libraries (e.g. an
// audiobook .m4b bundled with a companion .pdf) yields one primary placement
// plus one companion per extra library the other files were routed to.
type organizeResult struct {
	Dest       string // primary relative destination (shown)
	AbsDest    string // primary absolute destination (recorded in history)
	Placed     string // "library" | "uncategorized"
	Companions []placement
}

// placement is a single organized destination within some library root.
type placement struct {
	dest    string // relative, for display
	absDest string // where the file or folder really is
	placed  string
}

// OrganizeReport summarizes an OrganizeCompleted run.
type OrganizeReport struct {
	LibraryPath   string
	AudiobookPath string
	ComicsPath    string
	Items         []OrganizeItem
	Moved         int
	Skipped       int
	Already       int
}

// OrganizeCompleted organizes every completed history entry into the library.
func (s *OrganizeService) OrganizeCompleted(ctx context.Context, cfg *entity.LibraryConfig, dryRun bool) (*OrganizeReport, error) {
	roots, err := resolveRoots(cfg)
	if err != nil {
		return nil, err
	}

	report := &OrganizeReport{
		LibraryPath:   roots.library,
		AudiobookPath: roots.audiobook,
		ComicsPath:    roots.comics,
	}

	completed, err := s.histRepo.FindCompleted(ctx)
	if err != nil {
		return nil, fmt.Errorf("load completed downloads: %w", err)
	}

	for _, entry := range completed {
		item := s.fileHistoryEntry(ctx, entry, cfg, roots, func(src string, roots libraryRoots, entry entity.DownloadHistory) (organizeResult, error) {
			return organizeEntry(src, roots.library, roots.audiobook, roots.comics, cfg.Template, dryRun, canonicalOverride(entry))
		}, dryRun)
		switch {
		case item.Err != nil:
			report.Skipped++
		case item.Already:
			report.Already++
		default:
			report.Moved++
		}
		report.Items = append(report.Items, item)
	}

	return report, nil
}

// OrganizeByID organizes the single history entry with the given row ID, naming
// it from the entry's confirmed book metadata when there is any. An unknown ID
// (errors.Is gorm.ErrRecordNotFound), or an entry that hasn't completed or has no
// file path, returns an error; a failure to file it is reported on the item's Err,
// as in OrganizeCompleted.
func (s *OrganizeService) OrganizeByID(ctx context.Context, id uint, cfg *entity.LibraryConfig, dryRun bool) (*OrganizeItem, error) {
	return s.byID(ctx, id, cfg, func(src string, roots libraryRoots, entry entity.DownloadHistory) (organizeResult, error) {
		return organizeEntry(src, roots.library, roots.audiobook, roots.comics, cfg.Template, dryRun, canonicalOverride(entry))
	}, dryRun)
}

// fileFunc puts one download into the library.
type fileFunc func(src string, roots libraryRoots, entry entity.DownloadHistory) (organizeResult, error)

func (s *OrganizeService) byID(ctx context.Context, id uint, cfg *entity.LibraryConfig, file fileFunc, dryRun bool) (*OrganizeItem, error) {
	roots, err := resolveRoots(cfg)
	if err != nil {
		return nil, err
	}
	entry, err := s.histRepo.FindByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load history entry %d: %w", id, err)
	}
	if entry.Status != entity.StatusCompleted {
		return nil, fmt.Errorf("history entry %d isn't completed (status: %s)", id, entry.Status)
	}
	if entry.FilePath == "" {
		return nil, fmt.Errorf("history entry %d has no file path", id)
	}
	item := s.fileHistoryEntry(ctx, *entry, cfg, roots, file, dryRun)
	return &item, nil
}

// fileHistoryEntry files one completed history entry and records its new
// absolute location.
func (s *OrganizeService) fileHistoryEntry(ctx context.Context, entry entity.DownloadHistory, cfg *entity.LibraryConfig, roots libraryRoots, file fileFunc, dryRun bool) OrganizeItem {
	// Older versions recorded the destination relative to its library root.
	if roots.holdsRelative(entry.FilePath) {
		return OrganizeItem{Title: entry.Title, Already: true}
	}

	filePath := entry.FilePath
	if _, statErr := os.Stat(filePath); os.IsNotExist(statErr) && cfg.DelugePath != "" {
		filePath = utils.TranslatePath(filePath, cfg.DelugePath, cfg.HostPath)
	}

	// already inside the library — nothing to do
	if roots.contains(filePath) {
		return OrganizeItem{Title: entry.Title, Already: true}
	}

	res, err := file(filePath, roots, entry)
	if err != nil {
		return OrganizeItem{Title: entry.Title, Err: err}
	}

	item := OrganizeItem{
		Title:      entry.Title,
		Placed:     res.Placed,
		Dest:       displayDest(res.Dest, res.Placed),
		Companions: displayCompanions(res.Companions),
	}
	if !dryRun {
		if err := s.histRepo.UpdateStatusAndPath(ctx, entry.ID, entity.StatusCompleted, res.AbsDest); err != nil {
			item.Warning = "couldn't update history: " + err.Error()
		}
	}
	return item
}

// libraryRoots holds the configured destination roots with ~ expanded.
// audiobook and comics are empty when not configured.
type libraryRoots struct {
	library, audiobook, comics string
}

func resolveRoots(cfg *entity.LibraryConfig) (libraryRoots, error) {
	if cfg.LibraryPath == "" {
		return libraryRoots{}, fmt.Errorf("library path is not configured")
	}
	return libraryRoots{
		library:   expandHome(cfg.LibraryPath),
		audiobook: expandHome(cfg.AudiobookPath),
		comics:    expandHome(cfg.ComicsPath),
	}, nil
}

// configured returns the roots that are set.
func (r libraryRoots) configured() []string {
	var out []string
	for _, root := range []string{r.library, r.audiobook, r.comics} {
		if root != "" {
			out = append(out, root)
		}
	}
	return out
}

// contains reports whether an absolute path is one of the roots or lies beneath
// one. It compares whole path components, so /lib does not contain /library2.
func (r libraryRoots) contains(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	for _, root := range r.configured() {
		rel, err := filepath.Rel(absPath(root), path)
		if err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

// holdsRelative reports whether a relative path, as recorded by older versions,
// exists under one of the roots. Uncategorized items were recorded without their
// "uncategorized" folder, so that is checked too.
func (r libraryRoots) holdsRelative(path string) bool {
	if !filepath.IsLocal(path) || filepath.Clean(path) == "." {
		return false
	}
	for _, root := range r.configured() {
		for _, candidate := range []string{
			filepath.Join(root, path),
			filepath.Join(root, "uncategorized", path),
		} {
			if _, err := os.Stat(candidate); err == nil {
				return true
			}
		}
	}
	return false
}

// absPath makes path absolute, returning it unchanged if the working directory
// can't be determined.
func absPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

// canonicalOverride builds a naming override from a history entry's confirmed
// canonical work identity, or nil when none was resolved. This keeps organize
// deterministic and offline — the lookup happened earlier, at download time.
func canonicalOverride(entry entity.DownloadHistory) *utils.BookMetadata {
	if !entry.MetadataConfirmed || entry.BookTitle == "" {
		return nil
	}
	m := &utils.BookMetadata{
		Title:  entry.BookTitle,
		Author: entry.BookAuthor,
	}
	if entry.BookYear > 0 {
		m.Year = strconv.Itoa(entry.BookYear)
	}
	return m
}

// OrganizePath organizes a single manual file or directory.
func (s *OrganizeService) OrganizePath(inputPath string, cfg *entity.LibraryConfig, dryRun bool) (*OrganizeItem, error) {
	libraryPath := expandHome(cfg.LibraryPath)
	audiobookPath := expandHome(cfg.AudiobookPath)
	comicsPath := expandHome(cfg.ComicsPath)

	info, err := os.Stat(inputPath)
	if err != nil {
		return nil, fmt.Errorf("can't access '%s': %w", inputPath, err)
	}
	if !info.IsDir() && !IsBookFile(inputPath) {
		return nil, fmt.Errorf("'%s' doesn't look like a book file", filepath.Base(inputPath))
	}

	label := filepath.Base(inputPath)
	// Manual one-off has no history entry, so no canonical override — fall back
	// to embedded tags as before.
	res, organizeErr := organizeEntry(inputPath, libraryPath, audiobookPath, comicsPath, cfg.Template, dryRun, nil)
	if organizeErr != nil {
		return &OrganizeItem{Title: label, Err: organizeErr}, nil
	}
	return &OrganizeItem{
		Title:      label,
		Placed:     res.Placed,
		Dest:       displayDest(res.Dest, res.Placed),
		Companions: displayCompanions(res.Companions),
	}, nil
}

// displayDest formats the relative destination for presentation.
func displayDest(dest, placed string) string {
	if placed == "library" {
		return dest
	}
	return "uncategorized/" + filepath.Base(dest)
}

// displayCompanions formats companion placements for presentation.
func displayCompanions(companions []placement) []string {
	if len(companions) == 0 {
		return nil
	}
	out := make([]string, 0, len(companions))
	for _, c := range companions {
		out = append(out, displayDest(c.dest, c.placed))
	}
	return out
}

// --- file engine (pure, no presentation) ---

// pickRoot returns the right destination root for a file based on its type.
func pickRoot(src, libraryRoot, audiobookRoot, comicsRoot string) string {
	ext := strings.ToLower(filepath.Ext(src))
	if audiobookRoot != "" && audioExtensions[ext] {
		return audiobookRoot
	}
	if comicsRoot != "" && comicExtensions[ext] {
		return comicsRoot
	}
	return libraryRoot
}

// organizeFile moves a single file to the right place in the library.
// A complete override drives naming instead of the file's embedded tags.
func organizeFile(src, libraryRoot, audiobookRoot, comicsRoot, tmpl string, dryRun bool, override *utils.BookMetadata) (placement, error) {
	meta := override
	if meta == nil || !utils.IsComplete(meta) {
		m, err := utils.ReadMetadata(src)
		if err != nil {
			_ = err // non-fatal — fall back to uncategorized
		}
		meta = m
	}

	ext := strings.ToLower(filepath.Ext(src))
	root := pickRoot(src, libraryRoot, audiobookRoot, comicsRoot)

	var destDir, relPath string
	var placed string

	if utils.IsComplete(meta) {
		relPath = utils.ApplyTemplate(tmpl, meta) + ext
		destDir = filepath.Join(root, filepath.Dir(relPath))
		placed = "library"
	} else {
		destDir = filepath.Join(root, "uncategorized")
		relPath = filepath.Base(src)
		placed = "uncategorized"
	}

	// Players take all audio in a folder for one book, so another version gets its own.
	if placed == "library" && audioExtensions[ext] && bookFolder(tmpl) != tmpl && holdsAudio(destDir) {
		destDir = resolveConflictDir(destDir)
	}

	destFile := filepath.Join(destDir, filepath.Base(relPath))
	destFile = resolveConflict(destFile)

	// re-derive relPath from the actual destination after conflict resolution
	if placed == "library" {
		relPath = strings.TrimPrefix(destFile, root+string(filepath.Separator))
	} else {
		relPath = filepath.Base(destFile)
	}

	result := placement{dest: relPath, absDest: absPath(destFile), placed: placed}
	if dryRun {
		return result, nil
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return placement{}, fmt.Errorf("create directory: %w", err)
	}

	if err := moveFile(src, destFile); err != nil {
		return placement{}, fmt.Errorf("move file: %w", err)
	}

	return result, nil
}

// organizeEntry dispatches to organizeDir or organizeFile depending on what src is.
// override, when complete, is the confirmed canonical work identity (from the
// lookup-first flow) and drives naming instead of embedded file tags.
func organizeEntry(src, libraryRoot, audiobookRoot, comicsRoot, tmpl string, dryRun bool, override *utils.BookMetadata) (organizeResult, error) {
	info, err := os.Stat(src)
	if err != nil {
		return organizeResult{}, fmt.Errorf("can't access '%s': %w", filepath.Base(src), err)
	}
	if info.IsDir() {
		return organizeDir(src, libraryRoot, audiobookRoot, comicsRoot, tmpl, dryRun, override)
	}
	p, err := organizeFile(src, libraryRoot, audiobookRoot, comicsRoot, tmpl, dryRun, override)
	if err != nil {
		return organizeResult{}, err
	}
	return organizeResult{Dest: p.dest, AbsDest: p.absDest, Placed: p.placed}, nil
}

// organizeDir handles a folder of book files (audiobook chapters, comic series).
// Single-file folders are unwrapped. Multi-file folders are split by destination
// library — so an audiobook bundled with a companion PDF doesn't drag the PDF into
// the audiobook library (which would make Jellyfin mistype the item as a Book).
// Files sharing a destination move together as a group; each distinct destination
// becomes its own placement. The largest group is primary; the rest are companions.
func organizeDir(src, libraryRoot, audiobookRoot, comicsRoot, tmpl string, dryRun bool, override *utils.BookMetadata) (organizeResult, error) {
	files, err := collectBookFiles(src)
	if err != nil {
		return organizeResult{}, fmt.Errorf("scan directory: %w", err)
	}
	if len(files) == 0 {
		return organizeResult{}, ErrNoBookFiles
	}

	// Single file: unwrap it, placed flat by organizeFile. (No source cleanup,
	// matching prior behavior.)
	if len(files) == 1 {
		p, err := organizeFile(files[0], libraryRoot, audiobookRoot, comicsRoot, tmpl, dryRun, override)
		if err != nil {
			return organizeResult{}, err
		}
		return organizeResult{Dest: p.dest, AbsDest: p.absDest, Placed: p.placed}, nil
	}

	srcName := filepath.Base(src)

	order, byRoot := groupByRoot(files, libraryRoot, audiobookRoot, comicsRoot)

	// Organize each group independently: a lone file lands flat, several move
	// together into one folder.
	placements := make(map[string]placement, len(order))
	for _, r := range order {
		group := byRoot[r]
		var p placement
		var e error
		if len(group) == 1 {
			p, e = organizeFile(group[0], libraryRoot, audiobookRoot, comicsRoot, tmpl, dryRun, override)
		} else {
			p, e = organizeFolderGroup(group, r, srcName, tmpl, dryRun, override)
		}
		if e != nil {
			return organizeResult{}, e
		}
		placements[r] = p
	}

	if !dryRun {
		// clean up the source directory (RemoveAll handles nested subdirs and
		// any non-book leftovers like cover art)
		_ = os.RemoveAll(src)
	}

	return summarize(order, byRoot, placements, audiobookRoot, comicsRoot), nil
}

// groupByRoot sorts files by the library root each one belongs in.
func groupByRoot(files []string, libraryRoot, audiobookRoot, comicsRoot string) (order []string, byRoot map[string][]string) {
	byRoot = map[string][]string{}
	for _, f := range files {
		r := pickRoot(f, libraryRoot, audiobookRoot, comicsRoot)
		if _, seen := byRoot[r]; !seen {
			order = append(order, r)
		}
		byRoot[r] = append(byRoot[r], f)
	}
	return order, byRoot
}

// summarize picks the primary placement: the group with the most files; ties go to the
// more specific library (audiobook, then comics, then the general library).
func summarize(order []string, byRoot map[string][]string, placements map[string]placement, audiobookRoot, comicsRoot string) organizeResult {
	primary := order[0]
	for _, r := range order[1:] {
		switch {
		case len(byRoot[r]) > len(byRoot[primary]):
			primary = r
		case len(byRoot[r]) == len(byRoot[primary]) &&
			rootRank(r, audiobookRoot, comicsRoot) > rootRank(primary, audiobookRoot, comicsRoot):
			primary = r
		}
	}

	top := placements[primary]
	res := organizeResult{Dest: top.dest, AbsDest: top.absDest, Placed: top.placed}
	for _, r := range order {
		if r == primary {
			continue
		}
		res.Companions = append(res.Companions, placements[r])
	}
	return res
}

// organizeFolderGroup moves a group of same-destination files together into one
// folder under root, named from the group's best metadata (or the source folder
// name when metadata is incomplete). It does not remove the source directory —
// organizeDir does that once after all groups are moved.
func organizeFolderGroup(files []string, root, srcName, tmpl string, dryRun bool, override *utils.BookMetadata) (placement, error) {
	meta := override
	if meta == nil || !utils.IsComplete(meta) {
		meta = bestMetadata(files)
	}

	var destDir, relPath, placed string
	if utils.IsComplete(meta) {
		relPath = utils.ApplyTemplate(bookFolder(tmpl), meta)
		destDir = filepath.Join(root, relPath)
		placed = "library"
	} else {
		relPath = srcName
		destDir = filepath.Join(root, "uncategorized", relPath)
		placed = "uncategorized"
	}

	destDir = resolveConflictDir(destDir)

	// absDest carries any _2 conflict suffix; the displayed relPath does not.
	result := placement{dest: relPath, absDest: absPath(destDir), placed: placed}
	if dryRun {
		return result, nil
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return placement{}, fmt.Errorf("create directory: %w", err)
	}

	for i, name := range namesInFolder(files) {
		dst := filepath.Join(destDir, name)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return result, fmt.Errorf("create directory: %w", err)
		}
		if err := moveFile(files[i], dst); err != nil {
			return result, fmt.Errorf("move %s: %w", filepath.Base(files[i]), err)
		}
	}

	return result, nil
}

// bookFolder is the part of a template that names the folder of one book: "{author}/{title}"
// in "{author}/{title}/{title} - {author}". A template without such a folder, as in
// "{author}/{title}", names the folder as a whole when a book has several files.
func bookFolder(tmpl string) string {
	if dir := filepath.Dir(tmpl); strings.Contains(dir, "{title}") {
		return dir
	}
	return tmpl
}

// holdsAudio reports whether an audio file is directly in dir.
func holdsAudio(dir string) bool {
	entries, _ := os.ReadDir(dir) // a folder that isn't there holds none
	for _, e := range entries {
		if !e.IsDir() && audioExtensions[strings.ToLower(filepath.Ext(e.Name()))] {
			return true
		}
	}
	return false
}

// namesInFolder gives each file its name in the shared folder: its own, or with its
// subfolders when two would get the same, as in "CD1/01.mp3" and "CD2/01.mp3".
func namesInFolder(files []string) []string {
	names := make([]string, len(files))
	seen := map[string]bool{}
	clash := false
	for i, f := range files {
		names[i] = filepath.Base(f)
		key := strings.ToLower(names[i]) // some disks don't tell A from a
		clash = clash || seen[key]
		seen[key] = true
	}
	if !clash {
		return names
	}
	shared := filepath.Dir(files[0])
	for _, f := range files {
		for {
			rel, err := filepath.Rel(shared, f)
			if err == nil && filepath.IsLocal(rel) {
				break
			}
			shared = filepath.Dir(shared)
		}
	}
	for i, f := range files {
		names[i], _ = filepath.Rel(shared, f)
	}
	return names
}

// rootRank ranks destination roots for primary-group selection: a more specific
// library outranks the general library when groups are the same size.
func rootRank(root, audiobookRoot, comicsRoot string) int {
	switch {
	case audiobookRoot != "" && root == audiobookRoot:
		return 3
	case comicsRoot != "" && root == comicsRoot:
		return 2
	default:
		return 1
	}
}

// bestMetadata picks the most useful metadata from a list of files.
func bestMetadata(files []string) *utils.BookMetadata {
	candidates := files
	var audioFiles []string
	for _, f := range files {
		if audioExtensions[strings.ToLower(filepath.Ext(f))] {
			audioFiles = append(audioFiles, f)
		}
	}
	if len(audioFiles) > 0 {
		candidates = audioFiles
	}

	for _, f := range candidates {
		meta, err := utils.ReadMetadata(f)
		if err == nil && utils.IsComplete(meta) {
			return meta
		}
	}

	meta, _ := utils.ReadMetadata(candidates[0])
	return meta
}

// taken reports whether something is at path. When that can't be told it says no: using
// the path then fails with the real reason.
func taken(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// resolveConflict appends _2, _3, … to the stem if the path already exists.
func resolveConflict(path string) string {
	if !taken(path) {
		return path
	}
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s_%d%s", stem, i, ext)
		if !taken(candidate) {
			return candidate
		}
	}
}

// resolveConflictDir appends _2, _3, … to the directory name if it already exists.
func resolveConflictDir(path string) string {
	if !taken(path) {
		return path
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s_%d", path, i)
		if !taken(candidate) {
			return candidate
		}
	}
}

// moveFile tries os.Rename first (fast, same-device), falls back to copy+delete.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Remove(src)
}

// collectBookFiles walks a directory and returns all book file paths.
func collectBookFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() && bookExtensions[strings.ToLower(filepath.Ext(path))] {
			files = append(files, path)
		}
		return nil
	})
	return files, err
}

// expandHome replaces a leading ~ with the actual home directory.
func expandHome(path string) string {
	if !strings.HasPrefix(path, "~") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, path[1:])
}
