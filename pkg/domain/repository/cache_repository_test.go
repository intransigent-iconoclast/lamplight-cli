package repository

import (
	"context"
	"testing"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openCacheTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&entity.SearchCache{}))
	return db
}

func TestCache_WorkRoundTrips(t *testing.T) {
	repo := NewCacheRepository(openCacheTestDB(t))
	ctx := context.Background()

	results := []dao.SearchResult{{Title: "A Trade of Blood [epub]", Link: "magnet:?x"}}
	work := &dao.CanonicalWork{Title: "A Trade of Blood", Authors: []string{"Robert Jackson Bennett"}, Year: 2026}

	require.NoError(t, repo.AddResultsWithWorkToCache(ctx, &results, work))

	got, err := repo.GetCachedWork(ctx)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "A Trade of Blood", got.Title)
	assert.Equal(t, "Robert Jackson Bennett", got.PrimaryAuthor())
}

func TestCache_PlainSearchClearsStaleWork(t *testing.T) {
	repo := NewCacheRepository(openCacheTestDB(t))
	ctx := context.Background()

	results := []dao.SearchResult{{Title: "x", Link: "magnet:?x"}}
	work := &dao.CanonicalWork{Title: "A Trade of Blood"}
	require.NoError(t, repo.AddResultsWithWorkToCache(ctx, &results, work))

	// a subsequent plain search must not leave the old work behind
	require.NoError(t, repo.AddResultsToCache(ctx, &results))

	got, err := repo.GetCachedWork(ctx)
	require.NoError(t, err)
	assert.Nil(t, got, "a plain search should clear any previously cached work")
}
