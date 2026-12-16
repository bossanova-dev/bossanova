package skillinstall

import (
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// openCounter counts payload reads so a test can tell a stat-only verification
// from a byte comparison.
type openCounter struct {
	fs.FS
	opens atomic.Int64
}

func (c *openCounter) Open(name string) (fs.File, error) {
	c.opens.Add(1)
	return c.FS.Open(name)
}

func ageInstalledTree(t *testing.T, dir string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	err := filepath.WalkDir(filepath.Join(dir, Namespace), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, old, old)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// verifiedInstall installs testFS, ages the tree past the settle window and
// runs one full verification so the stamp exists. The returned payload counts
// reads and has its read counter zeroed.
func verifiedInstall(t *testing.T) (dir string, payload fs.FS, counter *openCounter) {
	t.Helper()
	dir = t.TempDir()
	if err := Extract(dir, testFS()); err != nil {
		t.Fatal(err)
	}
	ageInstalledTree(t, dir)
	manifest, err := Manifest(testFS())
	if err != nil {
		t.Fatal(err)
	}
	counter = &openCounter{FS: testFS()}
	payload = WithManifest(counter, manifest)
	needs, err := NeedsUpdate(dir, payload)
	if err != nil || needs {
		t.Fatalf("fresh install: needs=%v err=%v", needs, err)
	}
	if counter.opens.Load() == 0 {
		t.Fatal("first verification must compare the payload in full")
	}
	counter.opens.Store(0)
	return dir, payload, counter
}

func TestVerifiedTreeSkipsPayloadReads(t *testing.T) {
	dir, payload, counter := verifiedInstall(t)

	needs, err := NeedsUpdate(dir, payload)
	if err != nil || needs {
		t.Fatalf("NeedsUpdate = %v, %v", needs, err)
	}
	report, err := SourceDriftReportFS(dir, payload)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Installed || report.Compared == 0 || len(report.Entries) != 0 {
		t.Fatalf("report = %+v", report)
	}
	if got := counter.opens.Load(); got != 0 {
		t.Fatalf("a verified tree re-read the payload %d times", got)
	}
}

func TestUnsettledTreeIsNotStamped(t *testing.T) {
	dir := t.TempDir()
	if err := Extract(dir, testFS()); err != nil {
		t.Fatal(err)
	}
	manifest, _ := Manifest(testFS())
	counter := &openCounter{FS: testFS()}
	payload := WithManifest(counter, manifest)
	for range 2 {
		if needs, err := NeedsUpdate(dir, payload); err != nil || needs {
			t.Fatalf("NeedsUpdate = %v, %v", needs, err)
		}
	}
	if counter.opens.Load() == 0 {
		t.Fatal("a tree written moments ago must still be compared in full")
	}
}

func TestVerifiedTreeStillDetectsTampering(t *testing.T) {
	skill := func(dir string) string {
		return filepath.Join(dir, Namespace, "boss-test", "SKILL.md")
	}
	cases := []struct {
		name   string
		tamper func(t *testing.T, dir string)
	}{
		{"edited same size", func(t *testing.T, dir string) {
			data, err := os.ReadFile(skill(dir))
			if err != nil {
				t.Fatal(err)
			}
			data[0] = 'X'
			if err := os.WriteFile(skill(dir), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"deleted", func(t *testing.T, dir string) {
			if err := os.Remove(skill(dir)); err != nil {
				t.Fatal(err)
			}
		}},
		{"unexpected file", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, Namespace, "boss-test", "extra.md"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"lost executable bit", func(t *testing.T, dir string) {
			if err := os.Chmod(filepath.Join(dir, Namespace, "boss-finalize", "add-pr.sh"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"retargeted link", func(t *testing.T, dir string) {
			link := filepath.Join(dir, "boss-test")
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("elsewhere", link); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, payload, _ := verifiedInstall(t)
			tc.tamper(t, dir)
			needs, err := NeedsUpdate(dir, payload)
			if err != nil || !needs {
				t.Fatalf("NeedsUpdate = %v, %v; want drift", needs, err)
			}
			report, err := SourceDriftReportFS(dir, payload)
			if err != nil || len(report.Entries) == 0 {
				t.Fatalf("report = %+v, %v; want entries", report, err)
			}
		})
	}
}

func TestVerifiedTreeDoesNotVouchForAnotherPayload(t *testing.T) {
	dir, _, _ := verifiedInstall(t)
	next := changedFS()
	manifest, err := Manifest(next)
	if err != nil {
		t.Fatal(err)
	}
	needs, err := NeedsUpdate(dir, WithManifest(next, manifest))
	if err != nil || !needs {
		t.Fatalf("NeedsUpdate = %v, %v; a different payload must not reuse the stamp", needs, err)
	}
}

func TestStaleTreeVerdictIsReusedUntilTheTreeChanges(t *testing.T) {
	dir := t.TempDir()
	if err := Extract(dir, testFS()); err != nil {
		t.Fatal(err)
	}
	ageInstalledTree(t, dir)
	next := changedFS()
	manifest, err := Manifest(next)
	if err != nil {
		t.Fatal(err)
	}
	counter := &openCounter{FS: next}
	payload := WithManifest(counter, manifest)
	for range 2 {
		if needs, err := NeedsUpdate(dir, payload); err != nil || !needs {
			t.Fatalf("NeedsUpdate = %v, %v; want stale", needs, err)
		}
	}
	first := counter.opens.Load()
	if needs, err := NeedsUpdate(dir, payload); err != nil || !needs {
		t.Fatalf("NeedsUpdate = %v, %v; want stale", needs, err)
	}
	if counter.opens.Load() != first {
		t.Fatal("an unchanged stale tree was compared in full again")
	}
	if err := Extract(dir, next); err != nil {
		t.Fatal(err)
	}
	if needs, err := NeedsUpdate(dir, payload); err != nil || needs {
		t.Fatalf("after refresh NeedsUpdate = %v, %v; want current", needs, err)
	}
}
