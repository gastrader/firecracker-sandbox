package layers

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// DiskCache is a content-addressed store of .ext4 layer images.
// Files live at <dir>/<sha256hex>.ext4 and are evicted LRU-first when the
// total on-disk size exceeds maxBytes.
type DiskCache struct {
	dir     string
	maxSize int64
	mu      sync.Mutex
}

type cacheEntry struct {
	path  string
	size  int64
	atime time.Time
}

func NewDiskCache(dir string, maxSize int64) (*DiskCache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create cache dir %s: %w", dir, err)
	}
	return &DiskCache{dir: dir, maxSize: maxSize}, nil
}

// Path returns the canonical cache path for hash (does not imply existence).
func (c *DiskCache) Path(hash string) string {
	return filepath.Join(c.dir, hash+".ext4")
}

// Has reports whether hash is present in the cache.
func (c *DiskCache) Has(hash string) bool {
	_, err := os.Stat(c.Path(hash))
	return err == nil
}

// Touch bumps the access time of a cache entry so it sorts last for eviction.
func (c *DiskCache) Touch(hash string) {
	now := time.Now()
	os.Chtimes(c.Path(hash), now, now)
}

// Evict removes the least-recently-used entries until total size ≤ maxSize.
func (c *DiskCache) Evict() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.evict()
}

func (c *DiskCache) evict() error {
	entries, total, err := c.scan()
	if err != nil || total <= c.maxSize {
		return err
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].atime.Before(entries[j].atime)
	})
	for _, e := range entries {
		if total <= c.maxSize {
			break
		}
		if err := os.Remove(e.path); err == nil {
			total -= e.size
		}
	}
	return nil
}

func (c *DiskCache) scan() ([]cacheEntry, int64, error) {
	matches, err := filepath.Glob(filepath.Join(c.dir, "*.ext4"))
	if err != nil {
		return nil, 0, err
	}
	var entries []cacheEntry
	var total int64
	for _, p := range matches {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		entries = append(entries, cacheEntry{
			path:  p,
			size:  info.Size(),
			atime: fileAtime(p),
		})
		total += info.Size()
	}
	return entries, total, nil
}
