package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
)

// MatchService is the Resolve stage of the discovery pipeline: it turns a raw
// query (a user's words, or a release title) into ranked canonical works from a
// metadata provider. It returns pure data and never prompts — the caller (CLI
// confirm, web picker) owns selection.
type MatchService struct {
	provider MetadataProvider
	weights  WorkWeights
}

func NewMatchService(provider MetadataProvider) *MatchService {
	return &MatchService{provider: provider, weights: DefaultWorkWeights}
}

// WorkCandidate is one scored OpenLibrary work. Pure, serializable data for both
// CLI rendering and a web API.
type WorkCandidate struct {
	Book  dao.Book `json:"book"`
	Score float64  `json:"score"`
}

// Candidates resolves a query into ranked work candidates. The query is cleaned
// of release/file junk before hitting the provider so a raw torrent name still
// resolves. An empty query is an error; zero matches returns an empty slice.
func (s *MatchService) Candidates(ctx context.Context, query string) ([]WorkCandidate, error) {
	cleaned := CleanQuery(query)
	if cleaned == "" {
		return nil, fmt.Errorf("empty query")
	}

	books, err := s.provider.SearchBooks(ctx, cleaned)
	if err != nil {
		return nil, fmt.Errorf("resolve metadata: %w", err)
	}

	ranked := rankWorks(cleaned, books, s.weights)
	out := make([]WorkCandidate, 0, len(ranked))
	for _, b := range ranked {
		out = append(out, WorkCandidate{Book: b, Score: scoreWork(cleaned, b, s.weights)})
	}
	return out, nil
}

// confidentThreshold is the title-similarity a top candidate must clear for
// BestGuess to report it as confident (exact or containment match).
const confidentThreshold = 0.8

// BestGuess returns the top candidate and whether it's a confident match
// (safe to auto-accept in non-interactive contexts). ok is false when there are
// no candidates.
func (s *MatchService) BestGuess(query string, candidates []WorkCandidate) (best WorkCandidate, confident, ok bool) {
	if len(candidates) == 0 {
		return WorkCandidate{}, false, false
	}
	best = candidates[0]
	confident = titleSimilarity(CleanQuery(query), best.Book.Title) >= confidentThreshold
	return best, confident, true
}

// IndexerQueryForWork builds the indexer search query for a resolved work —
// title plus primary author — so the CLI and a future frontend construct it
// identically.
func IndexerQueryForWork(b dao.Book) string {
	title := strings.TrimSpace(b.Title)
	if len(b.Authors) > 0 && strings.TrimSpace(b.Authors[0]) != "" {
		return fmt.Sprintf("%s %s", title, strings.TrimSpace(b.Authors[0]))
	}
	return title
}

// --- query cleaning ---

var (
	reBracketed = regexp.MustCompile(`[\[\(\{][^\]\)\}]*[\]\)\}]`)
	reYear      = regexp.MustCompile(`\b(1[0-9]{3}|20[0-9]{2})\b`)
	reSpaces    = regexp.MustCompile(`\s+`)
)

// junkTokens are release/scene/format words that hurt a catalog search.
var junkTokens = map[string]struct{}{
	"epub": {}, "pdf": {}, "mobi": {}, "azw3": {}, "azw": {}, "m4b": {}, "m4a": {},
	"mp3": {}, "flac": {}, "cbz": {}, "cbr": {}, "retail": {}, "unabridged": {},
	"abridged": {}, "audiobook": {}, "ebook": {}, "complete": {}, "repost": {},
	"kindle": {}, "true": {}, "vol": {}, "edition": {},
}

// CleanQuery strips file extensions, bracketed groups, standalone years, common
// separators and release/format junk from a raw query or release title so it
// resolves well against OpenLibrary. Exported for reuse by callers building a
// query from a release name.
func CleanQuery(q string) string {
	s := strings.TrimSpace(q)
	if s == "" {
		return ""
	}
	// drop a trailing file extension (e.g. "book.epub")
	if dot := strings.LastIndex(s, "."); dot > 0 && len(s)-dot <= 6 && !strings.Contains(s[dot:], " ") {
		s = s[:dot]
	}
	s = reBracketed.ReplaceAllString(s, " ")
	// normalize separators to spaces
	s = strings.NewReplacer(".", " ", "_", " ", "-", " ").Replace(s)
	s = reYear.ReplaceAllString(s, " ")

	fields := strings.Fields(s)
	kept := make([]string, 0, len(fields))
	for _, f := range fields {
		if _, junk := junkTokens[strings.ToLower(f)]; junk {
			continue
		}
		kept = append(kept, f)
	}
	s = strings.Join(kept, " ")
	return strings.TrimSpace(reSpaces.ReplaceAllString(s, " "))
}
