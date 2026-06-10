//go:build !linux

package layers

import (
	"os"
	"time"
)

func fileAtime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}
