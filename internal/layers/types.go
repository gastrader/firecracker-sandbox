package layers

import "io/fs"

// FileEntry describes a single file to inject into the code layer (e.g. "/app/main.py")
type FileEntry struct {
	Path    string
	Content []byte
	Mode    fs.FileMode
}
