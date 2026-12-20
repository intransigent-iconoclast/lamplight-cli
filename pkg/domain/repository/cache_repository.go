package repository

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/intransigent-iconoclast/lamplight-cli/pkg/dao"
	"github.com/intransigent-iconoclast/lamplight-cli/pkg/domain/entity"
	"gorm.io/gorm"
)

type CacheRepository struct {
	db *gorm.DB
}

func NewCacheRepository(db *gorm.DB) *CacheRepository {
	return &CacheRepository{
		db: db,
	}
}

// This function adds the user's last search so that they can select a specific result to download
// if desired at a later date. It clears any previously cached canonical work, so a
// plain search never leaves a stale work that a later download would misattach.
func (c *CacheRepository) AddResultsToCache(ctx context.Context, results *[]dao.SearchResult) error {
	return c.AddResultsWithWorkToCache(ctx, results, nil)
}

// AddResultsWithWorkToCache caches search results alongside the canonical work
// they were searched for (the lookup-first path), so a later `download N` can
// recover the work and attach it to history. A nil work clears the stored work.
func (c *CacheRepository) AddResultsWithWorkToCache(ctx context.Context, results *[]dao.SearchResult, work *dao.CanonicalWork) error {
	j, err := json.Marshal(results)
	if err != nil {
		return fmt.Errorf("error marshaling results: %w", err)
	}

	var workJSON string
	if work != nil && !work.IsZero() {
		wj, err := json.Marshal(work)
		if err != nil {
			return fmt.Errorf("error marshaling work: %w", err)
		}
		workJSON = string(wj)
	}

	row := entity.SearchCache{
		ID:     1,
		Result: string(j),
		Work:   workJSON,
	}
	return c.db.WithContext(ctx).Save(&row).Error
}

// GetCachedWork returns the canonical work the last search was performed for, or
// nil when the last search carried no work (a plain `search`).
func (c *CacheRepository) GetCachedWork(ctx context.Context) (*dao.CanonicalWork, error) {
	var cache entity.SearchCache
	if err := c.db.WithContext(ctx).First(&cache, 1).Error; err != nil {
		return nil, err
	}
	if cache.Work == "" {
		return nil, nil
	}
	var work dao.CanonicalWork
	if err := json.Unmarshal([]byte(cache.Work), &work); err != nil {
		return nil, fmt.Errorf("error parsing cached work: %w", err)
	}
	return &work, nil
}

// Get cached json array of values. Returns a string that MUST be UnMarshaled.
func (c *CacheRepository) GetResultsCache(ctx context.Context) (string, error) {
	var cache entity.SearchCache
	if err := c.db.First(&cache, 1).Error; err != nil {
		return "", err
	}
	return cache.Result, nil
}

// Returns full cache row including metadata (UpdatedAt)
func (c *CacheRepository) GetCache(ctx context.Context) (*entity.SearchCache, error) {
	var cache entity.SearchCache
	if err := c.db.First(&cache, 1).Error; err != nil {
		return nil, err
	}
	return &cache, nil
}

func (c *CacheRepository) AddLookupToCache(ctx context.Context, books *[]dao.Book) error {
	j, err := json.Marshal(books)
	if err != nil {
		return fmt.Errorf("error marshaling lookup results: %w", err)
	}

	row := entity.LookupCache{
		ID:     1,
		Result: string(j),
	}
	return c.db.WithContext(ctx).Save(&row).Error
}

func (c *CacheRepository) GetLookupCache(ctx context.Context) (*entity.LookupCache, error) {
	var cache entity.LookupCache
	if err := c.db.First(&cache, 1).Error; err != nil {
		return nil, err
	}
	return &cache, nil
}
