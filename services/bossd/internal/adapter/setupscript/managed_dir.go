package setupscript

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// OpenManagedDir confines managed files to a real .boss directory in an existing
// worktree. It never recreates a missing worktree or repairs repository symlinks.
func OpenManagedDir(worktreePath string, create bool) (*os.Root, error) {
	root, err := os.OpenRoot(worktreePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(".boss")
	if errors.Is(err, fs.ErrNotExist) && create {
		if err := root.Mkdir(".boss", 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		info, err = root.Lstat(".boss")
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("unsafe managed directory .boss")
	}
	return root.OpenRoot(".boss")
}

func checkManagedFile(dir *os.Root, name string) error {
	if name == "." || filepath.Base(name) != name {
		return fmt.Errorf("invalid managed filename %q", name)
	}
	info, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsafe managed file %q", name)
	}
	return nil
}

// WriteManagedFile replaces a regular file atomically without following its links.
func WriteManagedFile(dir *os.Root, name string, body []byte) error {
	if err := checkManagedFile(dir, name); err != nil {
		return err
	}
	tmp := ".setup-" + rand.Text()
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Remove(tmp) }()
	_, writeErr := f.Write(body)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return dir.Rename(tmp, name)
}

// RemoveManagedFile refuses links and treats a missing file as already removed.
func RemoveManagedFile(dir *os.Root, name string) error {
	if err := checkManagedFile(dir, name); err != nil {
		return err
	}
	if err := dir.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// ReadManagedFile refuses links before reading through the confined directory.
func ReadManagedFile(dir *os.Root, name string) ([]byte, error) {
	if err := checkManagedFile(dir, name); err != nil {
		return nil, err
	}
	return dir.ReadFile(name)
}
