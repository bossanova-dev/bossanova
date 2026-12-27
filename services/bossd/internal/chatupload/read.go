package chatupload

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// fileName is a name CreateTemp and safeExt make, and nothing else.
var fileName = regexp.MustCompile(`^upload-[0-9]+(\.[A-Za-z0-9]{1,9})?$`)

// Path is where a finished upload of this name is kept, or "" for a name this
// package never makes.
func (m *Manager) Path(name string) string {
	if !fileName.MatchString(name) {
		return ""
	}
	return filepath.Join(m.dir, name)
}

// ReadPart reads up to MaxChunkBytes of an upload from offset, and says how
// long the whole file is. A file that is gone, or was never here, is
// fs.ErrNotExist.
func (m *Manager) ReadPart(name string, offset int64) (data []byte, total int64, err error) {
	path := m.Path(name)
	if path == "" || offset < 0 {
		return nil, 0, fs.ErrNotExist
	}
	// The directory is this daemon's alone, so a link in it is not an upload.
	info, err := os.Lstat(path)
	if err != nil {
		return nil, 0, fmt.Errorf("stat upload: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fs.ErrNotExist
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, fmt.Errorf("open upload: %w", err)
	}
	defer func() { _ = file.Close() }()
	data = make([]byte, max(0, min(MaxChunkBytes, info.Size()-offset)))
	n, err := file.ReadAt(data, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, fmt.Errorf("read upload: %w", err)
	}
	return data[:n], info.Size(), nil
}
