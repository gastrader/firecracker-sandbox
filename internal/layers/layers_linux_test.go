//go:build linux

package layers

import (
	"os"
	"os/exec"
	"testing"
)

// ─── hashFiles ───────────────────────────────────────────────────────────────

func TestHashFilesIsDeterministic(t *testing.T) {
	files := []FileEntry{
		{Path: "/app/main.py", Content: []byte("print('hello')"), Mode: 0o644},
	}
	if hashFiles(files) != hashFiles(files) {
		t.Fatal("same input produced different hashes")
	}
}

func TestHashFilesIsOrderIndependent(t *testing.T) {
	a := []FileEntry{
		{Path: "/app/a.py", Content: []byte("aaa"), Mode: 0o644},
		{Path: "/app/b.py", Content: []byte("bbb"), Mode: 0o644},
	}
	b := []FileEntry{
		{Path: "/app/b.py", Content: []byte("bbb"), Mode: 0o644},
		{Path: "/app/a.py", Content: []byte("aaa"), Mode: 0o644},
	}
	if hashFiles(a) != hashFiles(b) {
		t.Fatal("hash should be the same regardless of slice order")
	}
}

func TestHashFilesDifferentContentGivesDifferentHash(t *testing.T) {
	v1 := []FileEntry{{Path: "/app/main.py", Content: []byte("v1"), Mode: 0o644}}
	v2 := []FileEntry{{Path: "/app/main.py", Content: []byte("v2"), Mode: 0o644}}
	if hashFiles(v1) == hashFiles(v2) {
		t.Fatal("different content should produce different hashes")
	}
}

func TestHashFilesDifferentPathGivesDifferentHash(t *testing.T) {
	a := []FileEntry{{Path: "/app/a.py", Content: []byte("x"), Mode: 0o644}}
	b := []FileEntry{{Path: "/app/b.py", Content: []byte("x"), Mode: 0o644}}
	if hashFiles(a) == hashFiles(b) {
		t.Fatal("different path should produce different hashes")
	}
}

// ─── buildCodeLayer ──────────────────────────────────────────────────────────

// TestBuildCodeLayerCacheHit verifies that a pre-populated cache entry is
// returned without invoking mkfs.ext4 (the fake file content is preserved).
func TestBuildCodeLayerCacheHit(t *testing.T) {
	cache, err := NewDiskCache(t.TempDir(), 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	c := &Composer{cache: cache}

	files := []FileEntry{
		{Path: "/app/hello.txt", Content: []byte("hello"), Mode: 0o644},
	}

	// Seed the cache with a recognisable sentinel so we can confirm the real
	// builder was NOT called (which would overwrite it).
	hash := hashFiles(files)
	sentinel := []byte("sentinel-not-a-real-ext4")
	if err := os.WriteFile(cache.Path(hash), sentinel, 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := c.buildCodeLayer(files)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != cache.Path(hash) {
		t.Errorf("got path %s, want %s", result, cache.Path(hash))
	}
	got, _ := os.ReadFile(result)
	if string(got) != string(sentinel) {
		t.Error("cache hit should not overwrite the cached file")
	}
}

// TestBuildCodeLayerCacheMiss exercises the full build path.
// Skipped if mkfs.ext4 is not available (e.g. CI without e2fsprogs).
func TestBuildCodeLayerCacheMiss(t *testing.T) {
	if _, err := exec.LookPath("mkfs.ext4"); err != nil {
		t.Skip("mkfs.ext4 not in PATH — skipping full build test")
	}

	cache, err := NewDiskCache(t.TempDir(), 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	c := &Composer{cache: cache}

	files := []FileEntry{
		{Path: "/app/hello.txt", Content: []byte("hello world"), Mode: 0o644},
	}
	hash := hashFiles(files)

	if cache.Has(hash) {
		t.Fatal("cache should be empty before the test")
	}

	result, err := c.buildCodeLayer(files)
	if err != nil {
		t.Fatalf("buildCodeLayer: %v", err)
	}

	// File must exist and be at least the minimum ext4 size.
	info, err := os.Stat(result)
	if err != nil {
		t.Fatalf("result file missing: %v", err)
	}
	const minSize = 32 * 1024 * 1024
	if info.Size() < minSize {
		t.Errorf("expected image ≥ 32 MiB, got %d bytes", info.Size())
	}

	// Second call with the same files must return the cached path unchanged.
	result2, err := c.buildCodeLayer(files)
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if result != result2 {
		t.Errorf("second call returned different path: %s vs %s", result, result2)
	}

	// Stat both calls point at the same inode (no second build).
	s1, _ := os.Stat(result)
	s2, _ := os.Stat(result2)
	if !os.SameFile(s1, s2) {
		t.Error("cache hit should return the same file, not a copy")
	}
}
