package layers

import (
	"os"
	"testing"
	"time"
)

func TestDiskCacheHasMiss(t *testing.T) {
	c, _ := NewDiskCache(t.TempDir(), 1<<20)
	if c.Has("deadbeef") {
		t.Fatal("expected cache miss for unknown hash")
	}
}

func TestDiskCacheHasHit(t *testing.T) {
	c, _ := NewDiskCache(t.TempDir(), 1<<20)
	if err := os.WriteFile(c.Path("deadbeef"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !c.Has("deadbeef") {
		t.Fatal("expected cache hit after writing file")
	}
}

// TestDiskCacheEvictOldest verifies that the LRU entry is removed when the
// cache is over its size limit.
func TestDiskCacheEvictOldest(t *testing.T) {
	c, _ := NewDiskCache(t.TempDir(), 2) // 2-byte limit; each file is 1 byte

	for _, h := range []string{"aaa", "bbb", "ccc"} {
		if err := os.WriteFile(c.Path(h), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Pin explicit atimes so eviction order is deterministic.
	now := time.Now()
	os.Chtimes(c.Path("aaa"), now.Add(-2*time.Hour), now.Add(-2*time.Hour)) // oldest
	os.Chtimes(c.Path("bbb"), now.Add(-1*time.Hour), now.Add(-1*time.Hour))
	os.Chtimes(c.Path("ccc"), now, now) // newest

	if err := c.Evict(); err != nil {
		t.Fatal(err)
	}

	// 3 bytes → remove "aaa" (1 byte) → 2 bytes == limit → stop.
	if c.Has("aaa") {
		t.Error("aaa (oldest) should have been evicted")
	}
	if !c.Has("bbb") {
		t.Error("bbb should be retained")
	}
	if !c.Has("ccc") {
		t.Error("ccc (newest) should be retained")
	}
}

// TestDiskCacheEvictMultiple verifies the loop continues until total ≤ limit.
func TestDiskCacheEvictMultiple(t *testing.T) {
	c, _ := NewDiskCache(t.TempDir(), 1) // 1-byte limit

	for _, h := range []string{"aaa", "bbb", "ccc"} {
		if err := os.WriteFile(c.Path(h), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now()
	os.Chtimes(c.Path("aaa"), now.Add(-2*time.Hour), now.Add(-2*time.Hour))
	os.Chtimes(c.Path("bbb"), now.Add(-1*time.Hour), now.Add(-1*time.Hour))
	os.Chtimes(c.Path("ccc"), now, now)

	if err := c.Evict(); err != nil {
		t.Fatal(err)
	}

	// 3 bytes → remove aaa → 2 bytes; still > 1 → remove bbb → 1 byte == limit → stop.
	if c.Has("aaa") {
		t.Error("aaa should have been evicted")
	}
	if c.Has("bbb") {
		t.Error("bbb should have been evicted")
	}
	if !c.Has("ccc") {
		t.Error("ccc (newest) should be retained")
	}
}

// TestDiskCacheEvictUnderLimit verifies nothing is removed when under the limit.
func TestDiskCacheEvictUnderLimit(t *testing.T) {
	c, _ := NewDiskCache(t.TempDir(), 1<<20) // 1 MiB limit

	if err := os.WriteFile(c.Path("aaa"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := c.Evict(); err != nil {
		t.Fatal(err)
	}
	if !c.Has("aaa") {
		t.Error("aaa should not have been evicted (under limit)")
	}
}

// TestDiskCacheTouch verifies that Touch moves an entry to the back of the
// LRU queue so it survives eviction.
func TestDiskCacheTouch(t *testing.T) {
	c, _ := NewDiskCache(t.TempDir(), 1) // tight limit

	for _, h := range []string{"aaa", "bbb"} {
		if err := os.WriteFile(c.Path(h), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Make "aaa" look old, then Touch it to reset its atime to now.
	past := time.Now().Add(-2 * time.Hour)
	os.Chtimes(c.Path("aaa"), past, past)
	os.Chtimes(c.Path("bbb"), past.Add(time.Hour), past.Add(time.Hour))
	c.Touch("aaa") // "aaa" is now the most recently accessed

	if err := c.Evict(); err != nil {
		t.Fatal(err)
	}

	// "bbb" should be evicted (now the oldest after Touch promoted "aaa").
	if c.Has("bbb") {
		t.Error("bbb should have been evicted after aaa was touched")
	}
	if !c.Has("aaa") {
		t.Error("aaa should be retained after being touched")
	}
}
