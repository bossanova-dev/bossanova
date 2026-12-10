package workdirs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

var base = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

type got struct {
	path     string
	at       time.Time
	sessions int32
}

func flatten(c *Collector, limit int, truncated bool) ([]got, bool) {
	resp := c.Response(limit, truncated)
	out := make([]got, 0, len(resp.GetWorkDirs()))
	for _, d := range resp.GetWorkDirs() {
		out = append(out, got{d.GetPath(), d.GetLastUsedAt().AsTime(), d.GetSessionCount()})
	}
	return out, resp.GetIsTruncated()
}

func TestLimit(t *testing.T) {
	for _, tc := range []struct {
		in   int32
		want int
	}{{0, DefaultMax}, {-3, DefaultMax}, {5, 5}, {HardMax, HardMax}, {HardMax + 1, HardMax}} {
		if got := Limit(tc.in); got != tc.want {
			t.Errorf("Limit(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestCollectorMergesByCleanedPathKeepsNewestAndSumsSessions(t *testing.T) {
	c := NewCollector(nil)
	c.Add("/src/app", base, 2)
	c.Add("/src/app/", base.Add(time.Hour), 3)
	c.Add("/src/./app", base.Add(-time.Hour), 1)
	c.Add("", base, 1)
	c.Add("relative/dir", base, 1)

	if c.Len() != 1 {
		t.Fatalf("Len = %d, want 1 (empty and relative paths dropped, the rest merged)", c.Len())
	}
	dirs, truncated := flatten(c, 10, false)
	want := []got{{"/src/app", base.Add(time.Hour), 6}}
	if len(dirs) != 1 || dirs[0] != want[0] {
		t.Fatalf("dirs = %+v, want %+v", dirs, want)
	}
	if truncated {
		t.Error("is_truncated = true for an uncut answer")
	}
}

func TestCollectorOrdersNewestFirstWithPathTiebreakAndCaps(t *testing.T) {
	c := NewCollector(nil)
	c.Add("/b", base, 1)
	c.Add("/a", base, 1)
	c.Add("/newest", base.Add(time.Minute), 1)
	c.Add("/oldest", base.Add(-time.Minute), 1)

	dirs, truncated := flatten(c, 10, false)
	order := []string{"/newest", "/a", "/b", "/oldest"}
	if len(dirs) != len(order) {
		t.Fatalf("len = %d, want %d", len(dirs), len(order))
	}
	for i, p := range order {
		if dirs[i].path != p {
			t.Errorf("dirs[%d] = %s, want %s", i, dirs[i].path, p)
		}
	}
	if truncated {
		t.Error("is_truncated = true for an uncut answer")
	}

	capped, truncated := flatten(c, 2, false)
	if len(capped) != 2 || capped[0].path != "/newest" || capped[1].path != "/a" {
		t.Errorf("capped = %+v, want the two newest", capped)
	}
	if !truncated {
		t.Error("is_truncated = false after the cap cut entries")
	}

	_, truncated = flatten(c, 10, true)
	if !truncated {
		t.Error("is_truncated = false although the scan reported truncation")
	}
}

func TestCollectorExcludesComponentWise(t *testing.T) {
	c := NewCollector([]string{"/a/b/", "relative", ""})
	for path, want := range map[string]bool{
		"/a/b":       true,
		"/a/b/c":     true,
		"/a/bc":      false,
		"/a":         false,
		"/relative":  false,
		"/x/a/b":     false,
		"/a/b/../bc": false,
	} {
		if got := c.Excluded(path); got != want {
			t.Errorf("Excluded(%q) = %v, want %v", path, got, want)
		}
	}
	c.Add("/a/b/c", base, 1)
	c.Add("/a/bc", base, 1)
	if dirs, _ := flatten(c, 10, false); len(dirs) != 1 || dirs[0].path != "/a/bc" {
		t.Errorf("dirs = %+v, want only /a/bc", dirs)
	}
}

func TestCollectorAlwaysExcludesTempDirAndItsResolvedForm(t *testing.T) {
	tmp := os.TempDir()
	resolved, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	c := NewCollector(nil)
	for _, p := range []string{tmp, filepath.Join(tmp, "x"), filepath.Join(resolved, "y")} {
		if !c.Excluded(p) {
			t.Errorf("Excluded(%q) = false, want the OS temp directory skipped", p)
		}
		c.Add(p, base, 1)
	}
	if c.Len() != 0 {
		t.Errorf("Len = %d, want 0 after adding only temp paths", c.Len())
	}
}

func TestCollectorExcludesResolvedTempDirBehindSymlink(t *testing.T) {
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "tmp-link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	t.Setenv("TMPDIR", link)
	t.Setenv("TMP", link)
	t.Setenv("TEMP", link)
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	c := NewCollector(nil)
	if !c.Excluded(filepath.Join(link, "a")) {
		t.Error("the reported temp directory is not excluded")
	}
	if !c.Excluded(filepath.Join(resolved, "a")) {
		t.Error("the symlink-resolved temp directory is not excluded")
	}
}
