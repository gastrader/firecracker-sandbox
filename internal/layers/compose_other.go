//go:build !linux

package layers

import "errors"

// Composer is a compile-time stub on non-Linux platforms.
// The full implementation lives in compose_linux.go.
type Composer struct{}

func NewComposer(baseImagePath, cacheDir string, cacheMaxBytes, cowMaxMB int64) (*Composer, error) {
	return nil, errors.New("layers: only supported on Linux")
}

func (c *Composer) Compose(vmID string, files []FileEntry) (string, func(), error) {
	return "", nil, errors.New("layers: only supported on Linux")
}
