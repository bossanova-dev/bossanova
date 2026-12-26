package setupscript

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

// WrittenRecordFile is the managed file that records what bossd last wrote to
// each other file under .boss/. TempPrefix starts the name of the file a write
// goes to before it is renamed into place.
const (
	WrittenRecordFile = "written.json"
	TempPrefix        = ".setup-"
)

// WriteManagedFile replaces a regular file atomically without following its
// links, and records what it wrote, so every file written here is known to
// Unchanged without its writer doing anything more.
func WriteManagedFile(dir *os.Root, name string, body []byte) error {
	if err := replaceManagedFile(dir, name, body); err != nil {
		return err
	}
	// Best effort: without a record the file only counts as someone's work.
	record := readWrittenRecord(dir)
	record[name] = digestOf(body)
	if encoded, err := json.Marshal(record); err == nil {
		_ = replaceManagedFile(dir, WrittenRecordFile, encoded)
	}
	return nil
}

// Unchanged reports whether <worktree>/.boss/name holds exactly what bossd
// wrote: what it last recorded there, or what it would write for stored, the
// repository's setting behind that file. The second covers a worktree written
// before there was a record. An empty stored matches nothing.
func Unchanged(worktreePath, name, stored string) bool {
	dir, err := OpenManagedDir(worktreePath, false)
	if err != nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	body, err := ReadManagedFile(dir, name)
	if err != nil {
		return false
	}
	if stored != "" && string(body) == LegacyScriptBody(stored) {
		return true
	}
	return readWrittenRecord(dir)[name] == digestOf(body)
}

// readWrittenRecord is empty when there is no readable record.
func readWrittenRecord(dir *os.Root) map[string]string {
	var record map[string]string
	body, err := ReadManagedFile(dir, WrittenRecordFile)
	if err != nil || json.Unmarshal(body, &record) != nil || record == nil {
		return map[string]string{}
	}
	return record
}

func digestOf(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func replaceManagedFile(dir *os.Root, name string, body []byte) error {
	if err := checkManagedFile(dir, name); err != nil {
		return err
	}
	tmp := TempPrefix + rand.Text()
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
