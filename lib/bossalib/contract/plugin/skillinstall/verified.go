package skillinstall

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// verifiedStampFile records the last full verification of an installed tree.
// Like the payload record it sits at the install root, beside the update lock,
// so neither the drift walk of Namespace nor extract's namespace cleanup treats
// it as part of the payload.
const verifiedStampFile = ".bossanova-skills.verified.json"

// verifiedStampVersion is bumped whenever the comparison a stamp vouches for
// changes (for example the executable-bit heuristic), so an older stamp can
// never certify a tree against rules it was not checked with.
const verifiedStampVersion = 1

// verifiedStampSettle is how long a file's mtime must have been in the past
// before a stamp may rely on it. A same-size edit inside one timestamp tick of
// the verification would otherwise be invisible to a stat comparison.
const verifiedStampSettle = 2 * time.Second

// verifiedStamp records that the tree whose stat fingerprint is Tree was
// byte-compared against the payload whose Manifest is Payload. Differs says
// which way it came out: a stale tree that an unattended writer is not allowed
// to refresh would otherwise be re-compared in full on every command.
type verifiedStamp struct {
	Version int    `json:"version"`
	Payload string `json:"payload"`
	Tree    string `json:"tree"`
	Files   int    `json:"files"`
	Differs bool   `json:"differs,omitempty"`
}

// manifestFS is a payload that is immutable for its lifetime and already knows
// its Manifest, so asking for it again costs nothing.
type manifestFS struct {
	fs.FS
	manifest string
}

// WithManifest declares fsys immutable with the given Manifest, so repeated
// Manifest, NeedsUpdate and drift calls against it skip re-reading the payload.
// The caller owns the claim: a wrong manifest lets a stale tree pass as current.
func WithManifest(fsys fs.FS, manifest string) fs.FS {
	return manifestFS{FS: fsys, manifest: manifest}
}

var (
	embedManifestMu    sync.Mutex
	embedManifestCache = map[embed.FS]string{}
)

// cheapManifest returns fsys's Manifest only when obtaining it is free or
// once-per-process: a declared-immutable payload or a go:embed one. Any other
// payload (a live directory) may change between calls and is never cached.
func cheapManifest(fsys fs.FS) (string, bool) {
	switch p := fsys.(type) {
	case manifestFS:
		return p.manifest, true
	case embed.FS:
		embedManifestMu.Lock()
		cached, ok := embedManifestCache[p]
		embedManifestMu.Unlock()
		if ok {
			return cached, true
		}
		manifest, err := computeManifest(p)
		if err != nil {
			return "", false
		}
		embedManifestMu.Lock()
		embedManifestCache[p] = manifest
		embedManifestMu.Unlock()
		return manifest, true
	}
	return "", false
}

// treePrint is a tree's stat fingerprint, the newest mtime in it and how many
// non-directory entries it holds.
type treePrint struct {
	digest string
	newest time.Time
	files  int
}

// installedTreePrint hashes the stat identity (type, mode, size, mtime) of every
// entry under the namespace plus the top-level boss-* links, and reports the
// newest mtime it saw. ok is false when the tree cannot be fingerprinted, which
// callers treat as "no stamp".
func installedTreePrint(dir string) (tree treePrint, ok bool) {
	nsDir := filepath.Join(dir, Namespace)
	h := sha256.New()
	var newest time.Time
	files := 0
	var line []byte
	err := filepath.WalkDir(nsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		line = append(line[:0], path[len(nsDir):]...)
		line = append(line, 0)
		line = strconv.AppendUint(line, uint64(info.Mode()), 8)
		line = append(line, 0)
		line = strconv.AppendInt(line, info.Size(), 10)
		line = append(line, 0)
		line = strconv.AppendInt(line, info.ModTime().UnixNano(), 10)
		line = append(line, '\n')
		_, _ = h.Write(line)
		if mod := info.ModTime(); mod.After(newest) {
			newest = mod
		}
		if !d.IsDir() {
			files++
		}
		return nil
	})
	if err != nil {
		return treePrint{}, false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return treePrint{}, false
	}
	for _, entry := range entries {
		if !isBossSkill(entry.Name()) {
			continue
		}
		target, linkErr := os.Readlink(filepath.Join(dir, entry.Name()))
		if linkErr != nil {
			target = "!" + entry.Type().String()
		}
		_, _ = fmt.Fprintf(h, "link\x00%s\x00%s\n", entry.Name(), target)
	}
	return treePrint{digest: hex.EncodeToString(h.Sum(nil)), newest: newest, files: files}, true
}

func readVerifiedStamp(dir string) (verifiedStamp, bool) {
	data, err := os.ReadFile(filepath.Join(dir, verifiedStampFile))
	if err != nil {
		return verifiedStamp{}, false
	}
	var stamp verifiedStamp
	if json.Unmarshal(data, &stamp) != nil || stamp.Version != verifiedStampVersion {
		return verifiedStamp{}, false
	}
	return stamp, true
}

// verifiedPass is the cheap half of a verification: it reports the recorded
// outcome when dir's tree is stat-identical to the one the stamp compared
// against this same payload. A false ok means "compare in full".
func verifiedPass(dir string, fsys fs.FS) (stamp verifiedStamp, ok bool) {
	manifest, cheap := cheapManifest(fsys)
	if !cheap {
		return verifiedStamp{}, false
	}
	stamp, found := readVerifiedStamp(dir)
	if !found || stamp.Payload != manifest {
		return verifiedStamp{}, false
	}
	tree, fingerprinted := installedTreePrint(dir)
	if !fingerprinted || tree.digest != stamp.Tree {
		return verifiedStamp{}, false
	}
	return stamp, true
}

// verifiedSnapshot captures the tree fingerprint before a full comparison so a
// file edited during or after the comparison cannot be certified by it.
type verifiedSnapshot struct {
	manifest string
	tree     treePrint
}

func beginVerified(dir string, fsys fs.FS) (verifiedSnapshot, bool) {
	manifest, cheap := cheapManifest(fsys)
	if !cheap {
		return verifiedSnapshot{}, false
	}
	tree, ok := installedTreePrint(dir)
	if !ok {
		return verifiedSnapshot{}, false
	}
	return verifiedSnapshot{manifest: manifest, tree: tree}, true
}

// commit records the outcome of a full comparison of the snapshotted tree. It
// is best effort: a read-only install root only loses the speed-up.
func (s verifiedSnapshot) commit(dir string, differs bool) {
	if time.Since(s.tree.newest) < verifiedStampSettle {
		return
	}
	data, err := json.Marshal(verifiedStamp{Version: verifiedStampVersion, Payload: s.manifest, Tree: s.tree.digest, Files: s.tree.files, Differs: differs})
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, verifiedStampFile+".*.tmp")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr, os.Chmod(tmpName, 0o644)); err != nil {
		return
	}
	_ = os.Rename(tmpName, filepath.Join(dir, verifiedStampFile))
}
