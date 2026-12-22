package service

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	utils "github.com/intransigent-iconoclast/lamplight-cli/pkg/util"
)

// reference https://openlibrary.org/swagger/docs
type MetadataProvider interface {
	Lookup(ctx context.Context, query string) (*dao.Author, error)
	LookupByKey(ctx context.Context, key string) (*dao.Author, error)
	SearchBooks(ctx context.Context, query string) ([]dao.Book, error)
	SearchAuthors(ctx context.Context, query string) ([]dao.Author, error)
}

type OwnedIndex interface {
	Owns(title string) bool
}

type Series struct {
	Name  string
	Books []dao.Book
}

// Flat is every book in display order (series first, then standalone) so a
// 1-based index into it matches the rendered list.
type LookupResult struct {
	Author     dao.Author
	Series     []Series
	Standalone []dao.Book
	Flat       []dao.Book
}

type LookupService struct {
	provider MetadataProvider
	owned    OwnedIndex
}

func NewLookupService(provider MetadataProvider, owned OwnedIndex) *LookupService {
	return &LookupService{provider: provider, owned: owned}
}

func (s *LookupService) Lookup(ctx context.Context, query string) (*LookupResult, error) {
	author, err := s.provider.Lookup(ctx, query)
	if err != nil {
		return nil, err
	}
	if author == nil {
		return nil, fmt.Errorf("no author found matching %q", query)
	}
	return s.buildResult(*author), nil
}

// LookupByKey resolves an author by a known OpenLibrary key (no ambiguous name
// search) and returns the same series-grouped, ownership-marked shape as
// Lookup. Use this when the caller already knows exactly which author it
// wants (e.g. from SearchAuthors or a followed author's stored key).
func (s *LookupService) LookupByKey(ctx context.Context, key string) (*LookupResult, error) {
	author, err := s.provider.LookupByKey(ctx, key)
	if err != nil {
		return nil, err
	}
	if author == nil {
		return nil, fmt.Errorf("no author found for key %q", key)
	}
	return s.buildResult(*author), nil
}

func (s *LookupService) buildResult(author dao.Author) *LookupResult {
	for i := range author.Books {
		if s.owned != nil {
			author.Books[i].Owned = s.owned.Owns(author.Books[i].Title)
		}
	}

	result := &LookupResult{Author: author}
	groupBooks(result, author.Books)
	return result
}

// SearchBooks runs a general catalog search (title/author/keyword) and marks
// each result owned against download history. Results stay in the provider's
// relevance order and are flat — no series grouping, since a query can span
// many authors and works.
func (s *LookupService) SearchBooks(ctx context.Context, query string) ([]dao.Book, error) {
	books, err := s.provider.SearchBooks(ctx, query)
	if err != nil {
		return nil, err
	}
	for i := range books {
		if s.owned != nil {
			books[i].Owned = s.owned.Owns(books[i].Title)
		}
	}
	return books, nil
}

// SearchAuthors returns author candidates for a query, unmodified — authors
// aren't owned, so no ownership marking applies here.
func (s *LookupService) SearchAuthors(ctx context.Context, query string) ([]dao.Author, error) {
	return s.provider.SearchAuthors(ctx, query)
}

func groupBooks(result *LookupResult, books []dao.Book) {
	bySeries := map[string][]dao.Book{}
	var standalone []dao.Book
	for _, b := range books {
		if strings.TrimSpace(b.SeriesName) == "" {
			standalone = append(standalone, b)
			continue
		}
		bySeries[b.SeriesName] = append(bySeries[b.SeriesName], b)
	}

	names := make([]string, 0, len(bySeries))
	for name := range bySeries {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		group := bySeries[name]
		sort.SliceStable(group, func(i, j int) bool {
			if group[i].SeriesPos != group[j].SeriesPos {
				return group[i].SeriesPos < group[j].SeriesPos
			}
			return group[i].Year < group[j].Year
		})
		result.Series = append(result.Series, Series{Name: name, Books: group})
		result.Flat = append(result.Flat, group...)
	}

	result.Standalone = standalone
	result.Flat = append(result.Flat, standalone...)
}

// Marks a book owned when its title appears within any download-history title,
// which often carry format/author junk around it. Each history entry also
// remembers its format kind (ebook / audiobook / comic), detected from the same
// junk, so callers can say *which* versions you already have.
type HistoryOwnedIndex struct {
	entries []ownedEntry
}

type ownedEntry struct {
	title string // normalized
	kind  string // utils.KindEbook / KindAudiobook / KindComic, or "" if unknown
}

// NewHistoryOwnedIndex takes history titles. A title may have the downloaded
// file path appended (separated by a space) — that only improves format
// detection, since the path's extension (.m4b, .epub) is the clearest signal.
func NewHistoryOwnedIndex(historyTitles []string) *HistoryOwnedIndex {
	entries := make([]ownedEntry, 0, len(historyTitles))
	for _, t := range historyTitles {
		entries = append(entries, ownedEntry{
			title: normalizeTitle(t),
			kind:  utils.FormatKind(string(utils.DetectFormat("", nil, t))),
		})
	}
	return &HistoryOwnedIndex{entries: entries}
}

// Owns matches on whole words, so a short title like "It" doesn't match inside
// an unrelated history title ("w-it-h", "Pr-it-chett").
func (h *HistoryOwnedIndex) Owns(title string) bool {
	return len(h.OwnedKinds(title)) > 0
}

// OwnedKinds lists the format kinds you already have for a title, in a stable
// order (ebook, audiobook, comic). An owned entry whose format couldn't be
// detected is reported as "unknown". Empty means not owned.
func (h *HistoryOwnedIndex) OwnedKinds(title string) []string {
	needle := normalizeTitle(title)
	if needle == "" {
		return nil
	}
	needle = " " + needle + " "
	seen := map[string]bool{}
	for _, e := range h.entries {
		if strings.Contains(" "+e.title+" ", needle) {
			k := e.kind
			if k == "" {
				k = "unknown"
			}
			seen[k] = true
		}
	}
	var kinds []string
	for _, k := range []string{utils.KindEbook, utils.KindAudiobook, utils.KindComic, "unknown"} {
		if seen[k] {
			kinds = append(kinds, k)
		}
	}
	return kinds
}

func normalizeTitle(s string) string {
	var b strings.Builder
	lastSpace := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastSpace = false
		case r == ' ':
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
		}
	}
	return strings.TrimSpace(b.String())
}
