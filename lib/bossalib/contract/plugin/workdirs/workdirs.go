// Package workdirs collects the working directories an agent CLI's past
// sessions ran in, for the AgentRunnerService ListRecentWorkDirs RPC. Each
// runner plugin reads its own session store and feeds what it finds to a
// Collector, which merges, filters, orders and caps the answer the same way
// for every runner.
package workdirs

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	v1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// DefaultMax is the directory cap when a request leaves max_count unset.
const DefaultMax = 200

// HardMax bounds any requested max_count.
const HardMax = 1000

// Limit resolves a request's max_count into the cap a scan applies.
func Limit(maxCount int32) int {
	if maxCount <= 0 {
		return DefaultMax
	}
	return min(int(maxCount), HardMax)
}

type entry struct {
	at       time.Time
	sessions int
}

// Collector merges the directories a scan finds by cleaned path.
type Collector struct {
	excluded []string
	dirs     map[string]entry
}

// NewCollector returns a Collector that skips paths under any of excluded
// (cleaned; non-absolute entries are dropped) and always under the OS temp
// directory, in both its reported and symlink-resolved forms.
func NewCollector(excluded []string) *Collector {
	c := &Collector{dirs: map[string]entry{}}
	for _, p := range excluded {
		c.exclude(p)
	}
	tmp := os.TempDir()
	c.exclude(tmp)
	if resolved, err := filepath.EvalSymlinks(tmp); err == nil {
		c.exclude(resolved)
	}
	return c
}

func (c *Collector) exclude(p string) {
	if p == "" || !filepath.IsAbs(p) {
		return
	}
	p = filepath.Clean(p)
	if !slices.Contains(c.excluded, p) {
		c.excluded = append(c.excluded, p)
	}
}

// ExcludedPrefixes returns the cleaned absolute prefixes the Collector skips,
// so a scan can prefilter its store before reading it.
func (c *Collector) ExcludedPrefixes() []string {
	return slices.Clone(c.excluded)
}

// Excluded reports whether path equals or sits under an excluded prefix,
// compared by path component so /a/bc is not under /a/b.
func (c *Collector) Excluded(path string) bool {
	path = filepath.Clean(path)
	for _, prefix := range c.excluded {
		if underPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func underPrefix(path, prefix string) bool {
	if path == prefix {
		return true
	}
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(path, prefix)
}

// Add records sessions sessions in path, last used at at. Empty, relative and
// excluded paths are ignored. Repeated paths keep the newest time and sum
// their sessions.
func (c *Collector) Add(path string, at time.Time, sessions int) {
	if path == "" || !filepath.IsAbs(path) {
		return
	}
	path = filepath.Clean(path)
	if c.Excluded(path) {
		return
	}
	e, ok := c.dirs[path]
	if !ok || at.After(e.at) {
		e.at = at
	}
	e.sessions += max(sessions, 0)
	c.dirs[path] = e
}

// Len counts the distinct directories accepted so far.
func (c *Collector) Len() int {
	return len(c.dirs)
}

// Response orders the directories newest first, breaking ties by path, caps
// them at limit and flags truncation when it cut entries or truncated is set.
func (c *Collector) Response(limit int, truncated bool) *v1.ListRecentWorkDirsResponse {
	paths := make([]string, 0, len(c.dirs))
	for p := range c.dirs {
		paths = append(paths, p)
	}
	slices.SortFunc(paths, func(a, b string) int {
		if cmp := c.dirs[b].at.Compare(c.dirs[a].at); cmp != 0 {
			return cmp
		}
		return strings.Compare(a, b)
	})
	if limit >= 0 && len(paths) > limit {
		paths = paths[:limit]
		truncated = true
	}
	out := &v1.ListRecentWorkDirsResponse{IsTruncated: truncated}
	for _, p := range paths {
		e := c.dirs[p]
		out.WorkDirs = append(out.WorkDirs, &v1.RecentWorkDir{
			Path:         p,
			LastUsedAt:   timestamppb.New(e.at),
			SessionCount: int32(min(e.sessions, math.MaxInt32)),
		})
	}
	return out
}
