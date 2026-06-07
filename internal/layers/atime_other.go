//go:build !linux

package layers

import (
	"os"
	"time"
)

// fileAtime falls back to mtime on platforms that don't expose atime via syscall.
func fileAtime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}
