package preflight

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"time"

	"github.com/recurser/bossalib/kit/config"
)

// probeCacheTTL is how long a successful login-shell probe is trusted. The
// probe costs a full interactive shell start (0.5s and up under fish), and a
// repeat launch in the same project a moment later asks the same question of
// the same shell, PATH and directory. A few minutes keeps a freshly installed
// or removed agent from staying misreported for long.
const probeCacheTTL = 5 * time.Minute

const probeCacheDirName = "preflight-probes"

// probeCache remembers successful probes on disk, one empty file per key whose
// mtime is when the probe succeeded. A file per key needs no read-modify-write,
// so concurrent probes and concurrent boss processes cannot lose each other's
// entries.
//
// Only success is ever recorded. A failure or timeout is the signal that sends
// the user to the preflight screen, and caching it would keep that screen up
// after they fixed the cause.
type probeCache struct {
	dir func() (string, error)
	now func() time.Time
	ttl time.Duration
	// path is read per call so a PATH change invalidates entries by changing
	// their key.
	path func() string
}

func defaultProbeCache() probeCache {
	return probeCache{
		dir: func() (string, error) {
			appData, err := config.DefaultAppDataDir()
			if err != nil {
				return "", err
			}
			return filepath.Join(appData, probeCacheDirName), nil
		},
		now:  time.Now,
		ttl:  probeCacheTTL,
		path: func() string { return os.Getenv("PATH") },
	}
}

// wrap returns a probeRunner that answers from the cache when it holds a fresh
// success for the same shell, command line, PATH and directory, and otherwise
// runs the real probe and records a success.
func (c probeCache) wrap(run probeRunner) probeRunner {
	return func(shell, worktree, line string) error {
		file, ok := c.entryPath(shell, worktree, line)
		if ok && c.fresh(file) {
			return nil
		}
		if err := run(shell, worktree, line); err != nil {
			return err
		}
		if ok {
			c.record(file)
		}
		return nil
	}
}

func (c probeCache) entryPath(shell, worktree, line string) (string, bool) {
	dir, err := c.dir()
	if err != nil {
		return "", false
	}
	pathSum := sha256.Sum256([]byte(c.path()))
	key := sha256.New()
	for _, part := range []string{shell, line, hex.EncodeToString(pathSum[:]), worktree} {
		_, _ = key.Write([]byte(part))
		_, _ = key.Write([]byte{0})
	}
	return filepath.Join(dir, hex.EncodeToString(key.Sum(nil))), true
}

func (c probeCache) fresh(file string) bool {
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	age := c.now().Sub(info.ModTime())
	return age >= 0 && age < c.ttl
}

// record is best effort: without an entry the next launch simply probes again.
func (c probeCache) record(file string) {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		return
	}
	now := c.now()
	_ = os.Chtimes(file, now, now)
	c.prune(dir)
}

// prune drops entries that can no longer be hit, so a PATH that changes often
// does not leave files behind indefinitely.
func (c probeCache) prune(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || c.now().Sub(info.ModTime()) < c.ttl {
			continue
		}
		_ = os.Remove(filepath.Join(dir, entry.Name()))
	}
}
