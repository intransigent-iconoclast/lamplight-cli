package service

import (
	"context"
	"testing"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubProvider struct {
	author  *dao.Author
	books   []dao.Book
	authors []dao.Author
	byKey   *dao.Author
}

func (s stubProvider) Lookup(_ context.Context, _ string) (*dao.Author, error) {
	return s.author, nil
}

func (s stubProvider) LookupByKey(_ context.Context, _ string) (*dao.Author, error) {
	return s.byKey, nil
}

func (s stubProvider) SearchBooks(_ context.Context, _ string) ([]dao.Book, error) {
	return s.books, nil
}

func (s stubProvider) SearchAuthors(_ context.Context, _ string) ([]dao.Author, error) {
	return s.authors, nil
}

func TestLookupGroupsSeriesAndMarksOwned(t *testing.T) {
	author := &dao.Author{
		Name: "Becky Chambers",
		Books: []dao.Book{
			{Title: "A Psalm for the Wild-Built", SeriesName: "Monk & Robot", SeriesPos: 1, Year: 2021},
			{Title: "Record of a Spaceborn Few", SeriesName: "Wayfarers", SeriesPos: 3, Year: 2018},
			{Title: "The Long Way to a Small, Angry Planet", SeriesName: "Wayfarers", SeriesPos: 1, Year: 2014},
			{Title: "To Be Taught, If Fortunate", Year: 2019}, // standalone
		},
	}

	owned := NewHistoryOwnedIndex([]string{"Becky Chambers - The Long Way to a Small, Angry Planet (epub)"})
	svc := NewLookupService(stubProvider{author: author}, owned)

	res, err := svc.Lookup(context.Background(), "becky chambers")
	require.NoError(t, err)

	// two series, alphabetical: "Monk & Robot" then "Wayfarers"
	require.Len(t, res.Series, 2)
	assert.Equal(t, "Monk & Robot", res.Series[0].Name)
	assert.Equal(t, "Wayfarers", res.Series[1].Name)

	// Wayfarers ordered by series position, not year-desc
	wayfarers := res.Series[1].Books
	assert.Equal(t, "The Long Way to a Small, Angry Planet", wayfarers[0].Title)
	assert.Equal(t, "Record of a Spaceborn Few", wayfarers[1].Title)

	// standalone kept separate
	require.Len(t, res.Standalone, 1)
	assert.Equal(t, "To Be Taught, If Fortunate", res.Standalone[0].Title)

	// flat = series books then standalone; index lines up with display
	require.Len(t, res.Flat, 4)
	assert.Equal(t, "A Psalm for the Wild-Built", res.Flat[0].Title)
	assert.Equal(t, "To Be Taught, If Fortunate", res.Flat[3].Title)

	// ownership: only the one in history is marked, fuzzy across punctuation/format
	assert.True(t, wayfarers[0].Owned, "title present in history should be owned")
	assert.False(t, wayfarers[1].Owned)
}

func TestSearchBooksMarksOwnedAndKeepsOrder(t *testing.T) {
	// relevance order from the provider, spanning multiple authors
	books := []dao.Book{
		{Title: "Why shoot a butler?", Authors: []string{"Georgette Heyer"}, Year: 1933},
		{Title: "Parable of the Sower", Authors: []string{"Octavia E. Butler"}, Year: 1993},
		{Title: "Kindred", Authors: []string{"Octavia E. Butler"}, Year: 1979},
	}

	owned := NewHistoryOwnedIndex([]string{"Octavia E. Butler - Kindred (epub)"})
	svc := NewLookupService(stubProvider{books: books}, owned)

	got, err := svc.SearchBooks(context.Background(), "butler")
	require.NoError(t, err)

	// order preserved (no series grouping / re-sort)
	require.Len(t, got, 3)
	assert.Equal(t, "Why shoot a butler?", got[0].Title)
	assert.Equal(t, "Kindred", got[2].Title)

	// only the history title is marked owned
	assert.False(t, got[0].Owned)
	assert.True(t, got[2].Owned, "title present in history should be owned")
}

func TestLookupByKeyGroupsSeriesAndMarksOwned(t *testing.T) {
	author := &dao.Author{
		Name: "Becky Chambers",
		Key:  "OL42A",
		Books: []dao.Book{
			{Title: "Record of a Spaceborn Few", SeriesName: "Wayfarers", SeriesPos: 3, Year: 2018},
			{Title: "The Long Way to a Small, Angry Planet", SeriesName: "Wayfarers", SeriesPos: 1, Year: 2014},
			{Title: "To Be Taught, If Fortunate", Year: 2019}, // standalone
		},
	}

	owned := NewHistoryOwnedIndex([]string{"Becky Chambers - The Long Way to a Small, Angry Planet (epub)"})
	svc := NewLookupService(stubProvider{byKey: author}, owned)

	res, err := svc.LookupByKey(context.Background(), "OL42A")
	require.NoError(t, err)

	require.Len(t, res.Series, 1)
	assert.Equal(t, "Wayfarers", res.Series[0].Name)

	// series-position order, not year-desc
	wayfarers := res.Series[0].Books
	assert.Equal(t, "The Long Way to a Small, Angry Planet", wayfarers[0].Title)
	assert.Equal(t, "Record of a Spaceborn Few", wayfarers[1].Title)

	require.Len(t, res.Standalone, 1)
	assert.Equal(t, "To Be Taught, If Fortunate", res.Standalone[0].Title)

	// ownership marked identically to name-based Lookup
	assert.True(t, wayfarers[0].Owned, "title present in history should be owned")
	assert.False(t, wayfarers[1].Owned)
}

func TestLookupByKeyNoMatch(t *testing.T) {
	svc := NewLookupService(stubProvider{byKey: nil}, nil)
	_, err := svc.LookupByKey(context.Background(), "OL999A")
	require.Error(t, err)
}

func TestSearchAuthorsPassesThroughWithoutOwnership(t *testing.T) {
	candidates := []dao.Author{
		{Name: "Octavia E. Butler", Key: "OL42A", WorkCount: 31},
		{Name: "Robert Olen Butler", Key: "OL99A", WorkCount: 24},
	}
	svc := NewLookupService(stubProvider{authors: candidates}, NewHistoryOwnedIndex(nil))

	got, err := svc.SearchAuthors(context.Background(), "butler")
	require.NoError(t, err)
	assert.Equal(t, candidates, got)
}

func TestHistoryOwnedIndex_MatchesWholeWordsOnly(t *testing.T) {
	idx := NewHistoryOwnedIndex([]string{
		"Polybius by Collin Armstrong [ENG / EPUB]",
		"Coping with Grief [EPUB]",
		"It by Stephen King [ENG / M4B]",
	})
	assert.True(t, idx.Owns("Polybius"))
	assert.True(t, idx.Owns("It"), "a real whole-word match still counts")

	idx = NewHistoryOwnedIndex([]string{"Coping with Grief [EPUB]"})
	assert.False(t, idx.Owns("It"), "'it' inside 'with' must not count as owned")
}

func TestHistoryOwnedIndex_OwnedKinds(t *testing.T) {
	idx := NewHistoryOwnedIndex([]string{
		"A Trade of Blood by Robert Jackson Bennett [ENG / EPUB] [VIP]",
		"A Trade of Blood by Robert Jackson Bennett [ENG / M4B] [VIP] /media/audiobooks/A Trade of Blood.m4b",
		"Kindred",
	})
	assert.Equal(t, []string{"ebook", "audiobook"}, idx.OwnedKinds("A Trade of Blood"))
	assert.Equal(t, []string{"unknown"}, idx.OwnedKinds("Kindred"), "owned, format not detectable")
	assert.Empty(t, idx.OwnedKinds("Foundryside"))
	assert.True(t, idx.Owns("Kindred"))
}
