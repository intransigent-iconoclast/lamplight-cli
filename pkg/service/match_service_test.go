package service

import (
	"context"
	"testing"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMatchCandidates_RanksExactTitleFirst(t *testing.T) {
	svc := NewMatchService(stubProvider{books: []dao.Book{
		{Title: "A Trade of Blood and Ash", Authors: []string{"Someone Else"}, EditionCount: 40},
		{Title: "A Trade of Blood", Authors: []string{"Robert Jackson Bennett"}, Year: 2026},
		{Title: "Blood Trade", Authors: []string{"Another"}},
	}})

	got, err := svc.Candidates(context.Background(), "A Trade of Blood")
	require.NoError(t, err)
	require.NotEmpty(t, got)
	assert.Equal(t, "A Trade of Blood", got[0].Book.Title, "exact title match should rank first")
}

func TestMatchBestGuess_ConfidentOnExact(t *testing.T) {
	svc := NewMatchService(stubProvider{books: []dao.Book{
		{Title: "A Trade of Blood", Authors: []string{"Robert Jackson Bennett"}},
	}})
	got, err := svc.Candidates(context.Background(), "a trade of blood")
	require.NoError(t, err)

	best, confident, ok := svc.BestGuess("a trade of blood", got)
	assert.True(t, ok)
	assert.True(t, confident, "exact normalized match should be confident")
	assert.Equal(t, "A Trade of Blood", best.Book.Title)
}

func TestMatchBestGuess_NotConfidentOnWeakMatch(t *testing.T) {
	svc := NewMatchService(stubProvider{books: []dao.Book{
		{Title: "Completely Different Novel", Authors: []string{"Nobody"}},
	}})
	got, err := svc.Candidates(context.Background(), "a trade of blood")
	require.NoError(t, err)

	_, confident, ok := svc.BestGuess("a trade of blood", got)
	assert.True(t, ok)
	assert.False(t, confident, "an unrelated title should not be confident")
}

func TestMatchBestGuess_EmptyCandidates(t *testing.T) {
	svc := NewMatchService(stubProvider{})
	_, _, ok := svc.BestGuess("anything", nil)
	assert.False(t, ok)
}

func TestCleanQuery_StripsReleaseJunk(t *testing.T) {
	cases := map[string]string{
		"A.Trade.of.Blood.2026.M4B":             "A Trade of Blood",
		"A Trade of Blood (2026) [epub] retail": "A Trade of Blood",
		"project_hail_mary_unabridged":          "project hail mary",
		"book.epub":                             "book",
	}
	for in, want := range cases {
		assert.Equalf(t, want, CleanQuery(in), "CleanQuery(%q)", in)
	}
}

func TestIndexerQueryForWork(t *testing.T) {
	assert.Equal(t, "A Trade of Blood Robert Jackson Bennett",
		IndexerQueryForWork(dao.Book{Title: "A Trade of Blood", Authors: []string{"Robert Jackson Bennett"}}))
	assert.Equal(t, "Solo Title",
		IndexerQueryForWork(dao.Book{Title: "Solo Title"}))
}

func TestMatchCandidates_AuthorQueryRanksTheirBooksFirst(t *testing.T) {
	svc := NewMatchService(stubProvider{books: []dao.Book{
		{Title: "Unrelated Popular Book", Authors: []string{"Someone Else"}, EditionCount: 200, RatingsCount: 5000},
		{Title: "A Psalm for the Wild-Built", Authors: []string{"Becky Chambers"}, EditionCount: 10},
	}})
	got, err := svc.Candidates(context.Background(), "becky chambers")
	require.NoError(t, err)
	assert.Equal(t, "Becky Chambers", got[0].Book.Authors[0], "an author query should surface that author's books")
}
