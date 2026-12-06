package music

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type cacheEntry[T any] struct {
	value     T
	expiresAt time.Time
}

// Cache provides thread-safe TTL caching for search results, track metadata,
// downloaded audio/video files, and in-flight download deduplication.
type Cache struct {
	ttl time.Duration

	mu       sync.RWMutex
	searches map[string]cacheEntry[[]Track]
	tracks   map[string]cacheEntry[*Track]
	files    map[string]cacheEntry[string]

	flightMu sync.Mutex
	flights  map[string]*inflightCall
}

type inflightCall struct {
	done chan struct{}
	path string
	src  string
	err  error
}

// NewCache initializes a cache with the configured TTL.
func NewCache(ttl time.Duration) *Cache {
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	return &Cache{
		ttl:      ttl,
		searches: make(map[string]cacheEntry[[]Track]),
		tracks:   make(map[string]cacheEntry[*Track]),
		files:    make(map[string]cacheEntry[string]),
		flights:  make(map[string]*inflightCall),
	}
}

// GetSearch retrieves cached search results if valid.
func (c *Cache) GetSearch(key string) ([]Track, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	ent, ok := c.searches[key]
	if !ok || time.Now().After(ent.expiresAt) {
		return nil, false
	}
	cp := make([]Track, len(ent.value))
	copy(cp, ent.value)
	return cp, true
}

const maxMemoryCacheEntries = 400

// SetSearch stores search results with TTL.
func (c *Cache) SetSearch(key string, tracks []Track) {
	cp := make([]Track, len(tracks))
	copy(cp, tracks)
	c.mu.Lock()
	if len(c.searches) >= maxMemoryCacheEntries {
		now := time.Now()
		for k, v := range c.searches {
			if now.After(v.expiresAt) {
				delete(c.searches, k)
			}
		}
	}
	c.searches[key] = cacheEntry[[]Track]{value: cp, expiresAt: time.Now().Add(c.ttl)}
	c.mu.Unlock()
}

// GetTrack retrieves cached track metadata if valid.
func (c *Cache) GetTrack(key string) (*Track, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	ent, ok := c.tracks[key]
	if !ok || time.Now().After(ent.expiresAt) || ent.value == nil {
		return nil, false
	}
	cp := *ent.value
	return &cp, true
}

// SetTrack stores track metadata with TTL.
func (c *Cache) SetTrack(key string, t *Track) {
	if t == nil {
		return
	}
	cp := *t
	c.mu.Lock()
	if len(c.tracks) >= maxMemoryCacheEntries {
		now := time.Now()
		for k, v := range c.tracks {
			if now.After(v.expiresAt) {
				delete(c.tracks, k)
			}
		}
	}
	c.tracks[key] = cacheEntry[*Track]{value: &cp, expiresAt: time.Now().Add(c.ttl)}
	c.mu.Unlock()
}

// GetFile returns a cached file path if it still exists on disk and is within TTL.
func (c *Cache) GetFile(key string) (string, bool) {
	c.mu.RLock()
	ent, ok := c.files[key]
	c.mu.RUnlock()
	if !ok || time.Now().After(ent.expiresAt) {
		return "", false
	}
	st, err := os.Stat(ent.value)
	if err != nil || st.Size() < 1024 {
		return "", false
	}
	return ent.value, true
}

// SetFile records a downloaded file path in the cache.
func (c *Cache) SetFile(key, path string) {
	c.mu.Lock()
	c.files[key] = cacheEntry[string]{value: path, expiresAt: time.Now().Add(c.ttl)}
	c.mu.Unlock()
}

// EvictFile removes a cached file entry (used when a file on disk fails validation).
func (c *Cache) EvictFile(key string) {
	c.mu.Lock()
	delete(c.files, key)
	c.mu.Unlock()
}

// DoDownload deduplicates concurrent downloads for the same cache key. A caller that joins an
// in-flight download stops waiting when its own ctx ends, and if the download it joined was
// cancelled by its starter (not by this caller) it retries as the new leader instead of
// inheriting that cancellation.
func (c *Cache) DoDownload(ctx context.Context, key string, fn func() (path string, source string, err error)) (string, string, error) {
	for attempt := 0; ; attempt++ {
		c.flightMu.Lock()
		if call, ok := c.flights[key]; ok {
			c.flightMu.Unlock()
			select {
			case <-call.done:
			case <-ctx.Done():
				return "", "", ctx.Err()
			}
			if call.err != nil && ctx.Err() == nil && attempt < 2 &&
				(errors.Is(call.err, context.Canceled) || errors.Is(call.err, context.DeadlineExceeded)) {
				continue
			}
			return call.path, call.src, call.err
		}
		call := &inflightCall{done: make(chan struct{})}
		c.flights[key] = call
		c.flightMu.Unlock()

		call.path, call.src, call.err = fn()
		close(call.done)

		c.flightMu.Lock()
		delete(c.flights, key)
		c.flightMu.Unlock()

		return call.path, call.src, call.err
	}
}

// StartJanitor periodically removes expired cache entries and stale files on disk.
func (c *Cache) StartJanitor(ctx context.Context, downloadDir string) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.pruneExpired(downloadDir)
		}
	}
}

func (c *Cache) pruneExpired(downloadDir string) {
	now := time.Now()
	c.mu.Lock()
	for k, v := range c.searches {
		if now.After(v.expiresAt) {
			delete(c.searches, k)
		}
	}
	for k, v := range c.tracks {
		if now.After(v.expiresAt) {
			delete(c.tracks, k)
		}
	}
	for k, v := range c.files {
		if now.After(v.expiresAt) {
			_ = os.Remove(v.value)
			delete(c.files, k)
		}
	}
	c.mu.Unlock()

	if downloadDir == "" {
		return
	}
	entries, err := os.ReadDir(downloadDir)
	if err != nil {
		return
	}
	cutoff := now.Add(-c.ttl)
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() == ".gitkeep" {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(downloadDir, entry.Name()))
		}
	}
}
