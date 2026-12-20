package service

import (
	"sort"
	"strings"
	"time"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
)

// ranking.go centralizes the two scoring surfaces in the discovery pipeline:
// which OpenLibrary work best matches a query, and which indexer release best
// matches a chosen work. Weights are named constants here so a later ticket can
// lift them into LibraryConfig without touching the scoring logic.

// WorkWeights controls OpenLibrary candidate scoring. Title match dominates;
// popularity and recency only break ties.
type WorkWeights struct {
	TitleMatch float64
	Popularity float64
	Recency    float64
}

// ReleaseWeights controls indexer release scoring for a chosen work. Title
// similarity dominates (so junk releases sink), then format preference, then
// swarm health and a basic size sanity check.
type ReleaseWeights struct {
	TitleMatch float64
	Format     float64
	Seeders    float64
	SizeSanity float64
}

// DefaultWorkWeights / DefaultReleaseWeights are the tuned-by-hand starting
// point. Config-driving them is explicitly out of scope for now.
var (
	DefaultWorkWeights    = WorkWeights{TitleMatch: 1.0, Popularity: 0.15, Recency: 0.05}
	DefaultReleaseWeights = ReleaseWeights{TitleMatch: 1.0, Format: 0.3, Seeders: 0.2, SizeSanity: 0.1}
)

// formatPreference ranks resolved display formats (dao.SearchResult.Format) when
// the caller expresses no explicit preference. Higher is better.
var formatPreference = map[string]float64{
	"epub":      1.0,
	"m4b":       1.0,
	"audiobook": 0.9,
	"mobi":      0.7,
	"azw3":      0.7,
	"cbz":       0.6,
	"cbr":       0.6,
	"pdf":       0.5,
	"unknown":   0.1,
}

// --- work ranking ---

// scoreWork scores a single candidate against the query in [0, ~1.2]. The query
// can be a title or an author (lookup takes either), so the match term is the
// better of the two; for an author query every one of their books matches and
// popularity decides the order.
func scoreWork(query string, b dao.Book, w WorkWeights) float64 {
	match := titleSimilarity(query, b.Title)
	if len(b.Authors) > 0 {
		if a := titleSimilarity(query, b.Authors[0]); a > match {
			match = a
		}
	}
	title := w.TitleMatch * match
	pop := w.Popularity * popularityScore(b)
	rec := w.Recency * recencyScore(b.Year)
	return title + pop + rec
}

// rankWorks returns candidates sorted best-first with their scores, without
// mutating the input slice.
func rankWorks(query string, books []dao.Book, w WorkWeights) []dao.Book {
	out := make([]dao.Book, len(books))
	copy(out, books)
	sort.SliceStable(out, func(i, j int) bool {
		return scoreWork(query, out[i], w) > scoreWork(query, out[j], w)
	})
	return out
}

func popularityScore(b dao.Book) float64 {
	editions := clamp01(float64(b.EditionCount) / 50.0)
	ratings := clamp01(float64(b.RatingsCount) / 500.0)
	return 0.5*editions + 0.5*ratings
}

func recencyScore(year int) float64 {
	if year <= 0 {
		return 0
	}
	const base = 1900.0
	now := float64(time.Now().Year())
	if now <= base {
		return 0
	}
	return clamp01((float64(year) - base) / (now - base))
}

// RankReleasesForWork returns indexer results sorted best-first for a chosen
// work using the default weights. preferredFormat ("" = none) biases toward a
// requested format. Exported for CLI/frontend orchestration of the grab stage.
func RankReleasesForWork(work dao.CanonicalWork, results []dao.SearchResult, preferredFormat string) []dao.SearchResult {
	return rankReleases(work, results, preferredFormat, DefaultReleaseWeights)
}

// --- release ranking ---

// scoreRelease scores an indexer result against a chosen work. preferredFormat
// (e.g. from a --type flag, "" = none) overrides the default format preference.
func scoreRelease(work dao.CanonicalWork, r dao.SearchResult, preferredFormat string, w ReleaseWeights) float64 {
	wantTokens := tokenize(work.Title + " " + work.PrimaryAuthor())
	title := w.TitleMatch * tokenOverlap(wantTokens, tokenize(r.Title))
	format := w.Format * formatScore(r.Format, preferredFormat)
	seeders := w.Seeders * seederScore(r.Seeders)
	size := w.SizeSanity * sizeSanityScore(r.SizeBytes)
	return title + format + seeders + size
}

// rankReleases returns results sorted best-first for the chosen work, without
// mutating the input slice.
func rankReleases(work dao.CanonicalWork, results []dao.SearchResult, preferredFormat string, w ReleaseWeights) []dao.SearchResult {
	out := make([]dao.SearchResult, len(results))
	copy(out, results)
	sort.SliceStable(out, func(i, j int) bool {
		return scoreRelease(work, out[i], preferredFormat, w) > scoreRelease(work, out[j], preferredFormat, w)
	})
	return out
}

func formatScore(format, preferred string) float64 {
	format = strings.ToLower(strings.TrimSpace(format))
	if preferred != "" {
		if format == strings.ToLower(strings.TrimSpace(preferred)) {
			return 1.0
		}
		return 0.2
	}
	if s, ok := formatPreference[format]; ok {
		return s
	}
	return 0.1
}

func seederScore(seeders *int) float64 {
	if seeders == nil {
		return 0
	}
	return clamp01(float64(*seeders) / 100.0)
}

func sizeSanityScore(size *int64) float64 {
	if size == nil || *size <= 0 {
		return 0
	}
	return 1.0
}

// --- shared text helpers ---

// titleSimilarity returns 1.0 for an exact normalized match, 0.8 when one title
// contains the other, else the token overlap fraction.
func titleSimilarity(a, b string) float64 {
	na, nb := normalizeTitle(a), normalizeTitle(b)
	if na == "" || nb == "" {
		return 0
	}
	if na == nb {
		return 1.0
	}
	if strings.Contains(na, nb) || strings.Contains(nb, na) {
		return 0.8
	}
	return tokenOverlap(strings.Fields(na), strings.Fields(nb))
}

// tokenize normalizes then splits into unique-ish word tokens.
func tokenize(s string) []string {
	return strings.Fields(normalizeTitle(s))
}

// tokenOverlap is the fraction of `want` tokens present in `have` (recall of the
// wanted work's words in the candidate string), in [0, 1].
func tokenOverlap(want, have []string) float64 {
	if len(want) == 0 {
		return 0
	}
	set := make(map[string]struct{}, len(have))
	for _, t := range have {
		set[t] = struct{}{}
	}
	var hits int
	for _, t := range want {
		if _, ok := set[t]; ok {
			hits++
		}
	}
	return float64(hits) / float64(len(want))
}

func clamp01(f float64) float64 {
	switch {
	case f < 0:
		return 0
	case f > 1:
		return 1
	default:
		return f
	}
}
