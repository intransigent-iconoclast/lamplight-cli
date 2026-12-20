package service

import (
	"testing"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	"github.com/stretchr/testify/assert"
)

func ptrInt(n int) *int       { return &n }
func ptrInt64(n int64) *int64 { return &n }

func TestRankReleasesForWork_SinksMismatchAndRanksBest(t *testing.T) {
	work := dao.CanonicalWork{Title: "A Trade of Blood", Authors: []string{"Robert Jackson Bennett"}}

	releases := []dao.SearchResult{
		// unrelated title, lots of seeders — should NOT win
		{Title: "Completely Unrelated Book", Format: "epub", Seeders: ptrInt(500), SizeBytes: ptrInt64(1000)},
		// matches the work, decent swarm — should win
		{Title: "A Trade of Blood by Robert Jackson Bennett", Format: "epub", Seeders: ptrInt(20), SizeBytes: ptrInt64(2000)},
		// matches but poor format and no seeders
		{Title: "A Trade of Blood", Format: "unknown", Seeders: nil, SizeBytes: nil},
	}

	ranked := RankReleasesForWork(work, releases, "")
	assert.Equal(t, "A Trade of Blood by Robert Jackson Bennett", ranked[0].Title,
		"the title-matching, well-formed release should rank first despite fewer seeders")
	assert.Equal(t, "Completely Unrelated Book", ranked[len(ranked)-1].Title,
		"a title mismatch should sink even with a huge swarm")
}

func TestRankReleasesForWork_PrefersRequestedFormat(t *testing.T) {
	work := dao.CanonicalWork{Title: "Dune", Authors: []string{"Frank Herbert"}}
	releases := []dao.SearchResult{
		{Title: "Dune Frank Herbert", Format: "epub", Seeders: ptrInt(50), SizeBytes: ptrInt64(1000)},
		{Title: "Dune Frank Herbert", Format: "m4b", Seeders: ptrInt(10), SizeBytes: ptrInt64(1000)},
	}
	ranked := RankReleasesForWork(work, releases, "m4b")
	assert.Equal(t, "m4b", ranked[0].Format, "a requested format should win over a bigger swarm")
}

func TestTitleSimilarity(t *testing.T) {
	assert.InDelta(t, 1.0, titleSimilarity("A Trade of Blood", "a trade of blood"), 0.001)
	assert.InDelta(t, 0.8, titleSimilarity("A Trade of Blood", "A Trade of Blood (Special Edition)"), 0.001)
	assert.Less(t, titleSimilarity("A Trade of Blood", "Something Totally Else"), 0.5)
}
