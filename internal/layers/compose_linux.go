//go:build linux

package layers

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Composer orchestrates the content-addressed layer cache and per-VM dm-snapshot
// COW devices to assemble a rootfs without copying the 300 MB base image.
//
// Call Compose() before fc.NewMachine; pass the returned devicePath as
// Config.RootfsPath with Ephemeral=false.  Call cleanup() after m.Stop()
// so the block device is released before dm-snapshot teardown.
type Composer struct {
	basePath string
	cache    *DiskCache
	cowMaxMB int64

	baseMu   sync.Mutex
	baseLoop string // shared read-only loop device for base.ext4
	baseRefs int
}

// NewComposer creates a Composer.
//   - baseImagePath  – path to the base ext4 image (never modified)
//   - cacheDir       – directory for code-layer ext4 cache (created if absent)
//   - cacheMaxBytes  – max total bytes in cacheDir before LRU eviction kicks in
//   - cowMaxMB       – per-VM COW sparse file size in MiB (512 is a safe default)
func NewComposer(baseImagePath, cacheDir string, cacheMaxBytes, cowMaxMB int64) (*Composer, error) {
	cache, err := NewDiskCache(cacheDir, cacheMaxBytes)
	if err != nil {
		return nil, err
	}
	return &Composer{
		basePath: baseImagePath,
		cache:    cache,
		cowMaxMB: cowMaxMB,
	}, nil
}

// Compose returns a /dev/mapper/vm-<vmID> device path that Firecracker can
// use as PathOnHost.  The device is a dm-snapshot COW view of the base image
// pre-populated with any code-layer files.  Call cleanup() after the VM stops.
func (c *Composer) Compose(vmID string, files []FileEntry) (devicePath string, cleanup func(), err error) {
	baseLoop, err := c.acquireBase()
	if err != nil {
		return "", nil, fmt.Errorf("acquire base loop device: %w", err)
	}

	var codeLayerPath string
	if len(files) > 0 {
		codeLayerPath, err = c.buildCodeLayer(files)
		if err != nil {
			c.releaseBase()
			return "", nil, fmt.Errorf("build code layer: %w", err)
		}
	}

	snap, err := newVMSnapshot(vmID, baseLoop, codeLayerPath, c.cowMaxMB)
	if err != nil {
		c.releaseBase()
		return "", nil, fmt.Errorf("create vm snapshot: %w", err)
	}

	cleanup = func() {
		snap.destroy()
		c.releaseBase()
	}
	return snap.devicePath(), cleanup, nil
}

// acquireBase ensures a single read-only loop device exists for base.ext4 and
// returns it, ref-counting concurrent callers.
func (c *Composer) acquireBase() (string, error) {
	c.baseMu.Lock()
	defer c.baseMu.Unlock()
	if c.baseLoop == "" {
		log.Printf("layers: attaching base image as read-only loop device")
		loop, err := losetupAttach(c.basePath, true)
		if err != nil {
			return "", err
		}
		c.baseLoop = loop
		log.Printf("layers: base loop device → %s", c.baseLoop)
	}
	c.baseRefs++
	return c.baseLoop, nil
}

func (c *Composer) releaseBase() {
	c.baseMu.Lock()
	defer c.baseMu.Unlock()
	c.baseRefs--
	if c.baseRefs == 0 {
		exec.Command("losetup", "-d", c.baseLoop).Run()
		c.baseLoop = ""
	}
}

// buildCodeLayer returns the cached ext4 path for the given files
func (c *Composer) buildCodeLayer(files []FileEntry) (string, error) {
	hash := hashFiles(files)
	if c.cache.Has(hash) {
		log.Printf("layers: cache hit  hash=%s", hash[:16])
		c.cache.Touch(hash)
		return c.cache.Path(hash), nil
	}
	log.Printf("layers: cache miss hash=%s — building ext4 from %d file(s)", hash[:16], len(files))

	// Write files into a temp source directory for mkfs.ext4 -d.
	tmpDir, err := os.MkdirTemp("", "codelayer-src-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	for _, f := range files {
		// Normalise to an absolute path then strip leading slash.
		rel := path.Clean("/" + f.Path)[1:]
		dst := filepath.Join(tmpDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(dst, f.Content, f.Mode); err != nil {
			return "", err
		}
	}

	imgPath := c.cache.Path(hash)
	if err := buildExt4(tmpDir, imgPath, estimateExt4Size(files)); err != nil {
		return "", err
	}
	log.Printf("layers: cached     hash=%s → %s", hash[:16], imgPath)

	c.cache.Evict()
	return imgPath, nil
}

// vmSnapshot wraps a dm-snapshot COW device for a single VM lifetime.
type vmSnapshot struct {
	id      string
	cowPath string
	cowLoop string
	dmName  string
}

// newVMSnapshot creates the COW file, attaches it as a loop device, creates the
// dm-snapshot over baseLoop, and pre-populates it with the code layer files.
func newVMSnapshot(id, baseLoop, codeLayerPath string, cowMaxMB int64) (*vmSnapshot, error) {
	cowPath := fmt.Sprintf("/tmp/vm-%s-cow", id)

	if err := truncateSparse(cowPath, cowMaxMB*1024*1024); err != nil {
		return nil, fmt.Errorf("create COW file: %w", err)
	}

	cowLoop, err := losetupAttach(cowPath, false)
	if err != nil {
		os.Remove(cowPath)
		return nil, fmt.Errorf("losetup COW: %w", err)
	}

	sectors, err := blockSectors(baseLoop)
	if err != nil {
		losetupDetach(cowLoop)
		os.Remove(cowPath)
		return nil, err
	}

	// dm-snapshot table: 0 <sectors> snapshot <origin> <cow> P <chunksize_sectors>
	// P = persistent (metadata survives restart); chunk = 8 sectors = 4 KiB.
	dmName := "vm-" + id
	table := fmt.Sprintf("0 %d snapshot %s %s P 8", sectors, baseLoop, cowLoop)
	if out, err := exec.Command("dmsetup", "create", dmName, "--table", table).CombinedOutput(); err != nil {
		losetupDetach(cowLoop)
		os.Remove(cowPath)
		return nil, fmt.Errorf("dmsetup create: %w: %s", err, out)
	}

	devPath := "/dev/mapper/" + dmName
	if err := waitForPath(devPath, 5*time.Second); err != nil {
		exec.Command("dmsetup", "remove", dmName).Run()
		losetupDetach(cowLoop)
		os.Remove(cowPath)
		return nil, fmt.Errorf("dm device did not appear: %w", err)
	}

	s := &vmSnapshot{id: id, cowPath: cowPath, cowLoop: cowLoop, dmName: dmName}

	if codeLayerPath != "" {
		if err := s.applyCodeLayer(codeLayerPath); err != nil {
			s.destroy()
			return nil, fmt.Errorf("apply code layer: %w", err)
		}
	}
	return s, nil
}

func (s *vmSnapshot) devicePath() string { return "/dev/mapper/" + s.dmName }

// applyCodeLayer mounts the dm-snapshot device, loop-mounts the code ext4,
// and copies all files into the snapshot before Firecracker boots.
func (s *vmSnapshot) applyCodeLayer(codeLayerPath string) error {
	snapMnt := fmt.Sprintf("/tmp/vm-%s-snap", s.id)
	codeMnt := fmt.Sprintf("/tmp/vm-%s-code", s.id)

	for _, d := range []string{snapMnt, codeMnt} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}

	mounted := []string{}
	defer func() {
		for i := len(mounted) - 1; i >= 0; i-- {
			exec.Command("umount", mounted[i]).Run()
		}
		os.Remove(snapMnt)
		os.Remove(codeMnt)
	}()

	if out, err := exec.Command("mount", s.devicePath(), snapMnt).CombinedOutput(); err != nil {
		return fmt.Errorf("mount snapshot: %w: %s", err, out)
	}
	mounted = append(mounted, snapMnt)

	if out, err := exec.Command("mount", "-o", "loop,ro", codeLayerPath, codeMnt).CombinedOutput(); err != nil {
		return fmt.Errorf("mount code layer: %w: %s", err, out)
	}
	mounted = append(mounted, codeMnt)

	// cp -a preserves permissions, symlinks, and timestamps.
	if out, err := exec.Command("cp", "-a", codeMnt+"/.", snapMnt+"/").CombinedOutput(); err != nil {
		return fmt.Errorf("copy code files into snapshot: %w: %s", err, out)
	}
	return nil
}

// destroy tears down the dm device, loop device, and COW file in the correct
// order.  Safe to call more than once.
func (s *vmSnapshot) destroy() {
	exec.Command("dmsetup", "remove", s.dmName).Run()
	if s.cowLoop != "" {
		losetupDetach(s.cowLoop)
		s.cowLoop = ""
	}
	if s.cowPath != "" {
		os.Remove(s.cowPath)
		s.cowPath = ""
	}
}

// ─── linux helpers ────────────────────────────────────────────────────────────

func losetupAttach(imagePath string, readonly bool) (string, error) {
	args := []string{"--find", "--show"}
	if readonly {
		args = append(args, "--read-only")
	}
	args = append(args, imagePath)
	out, err := exec.Command("losetup", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("losetup attach %s: %w: %s", imagePath, err, out)
	}
	return strings.TrimSpace(string(out)), nil
}

func losetupDetach(device string) {
	exec.Command("losetup", "-d", device).Run()
}

func blockSectors(device string) (int64, error) {
	out, err := exec.Command("blockdev", "--getsz", device).CombinedOutput()
	if err != nil {
		return 0, fmt.Errorf("blockdev --getsz %s: %w: %s", device, err, out)
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse sector count %q: %w", strings.TrimSpace(string(out)), err)
	}
	return n, nil
}

func truncateSparse(path string, size int64) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Truncate(size)
}

func waitForPath(p string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(p); err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("path %s did not appear within %s", p, timeout)
}

func hashFiles(files []FileEntry) string {
	sorted := make([]FileEntry, len(files))
	copy(sorted, files)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	h := sha256.New()
	for _, f := range sorted {
		h.Write([]byte(f.Path))
		h.Write([]byte{0})
		h.Write(f.Content)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// estimateExt4Size returns a conservative image size: minimum 32 MiB or 3×
// the raw content bytes (to cover ext4 metadata and journal overhead).
func estimateExt4Size(files []FileEntry) int64 {
	var total int64
	for _, f := range files {
		total += int64(len(f.Content))
	}
	const minSize = 32 * 1024 * 1024
	if sz := total * 3; sz > minSize {
		return sz
	}
	return minSize
}

// buildExt4 creates a sparse ext4 image at imgPath and populates it from
// srcDir using mkfs.ext4 -d (requires e2fsprogs ≥ 1.43).
func buildExt4(srcDir, imgPath string, sizeBytes int64) error {
	if err := truncateSparse(imgPath, sizeBytes); err != nil {
		return err
	}
	out, err := exec.Command("mkfs.ext4", "-F", "-d", srcDir, imgPath).CombinedOutput()
	if err != nil {
		os.Remove(imgPath)
		return fmt.Errorf("mkfs.ext4: %w: %s", err, out)
	}
	return nil
}
