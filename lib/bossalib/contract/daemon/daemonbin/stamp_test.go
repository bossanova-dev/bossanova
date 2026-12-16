package daemonbin_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/daemon/daemonbin"
)

// stagedPair stages a source and returns both paths plus a daemon start time
// after the staging.
func stagedPair(t *testing.T) (source, staged string, startedAt time.Time) {
	t.Helper()
	root := t.TempDir()
	source = writeBossd(t, filepath.Join(root, "Cellar", "bossanova", "1.90.0", "bin", "bossd"), "AAAAAAAAAA")
	staged = daemonbin.StagedPath(filepath.Join(root, "app-data"))
	if err := daemonbin.Stage(source, staged); err != nil {
		t.Fatalf("Stage(): %v", err)
	}
	return source, staged, modTime(t, staged).Add(time.Minute)
}

func mustInspect(t *testing.T, source, staged string, startedAt time.Time) daemonbin.Staleness {
	t.Helper()
	got, err := daemonbin.Inspect(source, staged, startedAt)
	if err != nil {
		t.Fatalf("Inspect(): %v", err)
	}
	return got
}

// A same-size rewrite that restores the source's mtime is invisible to a stat
// comparison, so only a hash can see it. That makes it the probe for "did
// Inspect hash?": a stamp must skip the hash, and no stamp must not.
func rewriteKeepingMtime(t *testing.T, path string) {
	t.Helper()
	before := modTime(t, path)
	writeFile(t, path, "BBBBBBBBBB")
	setModTime(t, path, before)
}

func TestInspectTrustsStampWhileBothFilesAreUnchanged(t *testing.T) {
	source, staged, startedAt := stagedPair(t)
	rewriteKeepingMtime(t, source)

	got := mustInspect(t, source, staged, startedAt)
	if !got.StagedKnown || got.StagedBehindSource {
		t.Fatalf("Inspect() = %+v, want a stamped, stat-identical pair to read as current without hashing", got)
	}
}

func TestInspectHashesWhenNoStampExists(t *testing.T) {
	source, staged, startedAt := stagedPair(t)
	if err := os.Remove(filepath.Join(filepath.Dir(staged), daemonbin.StampName)); err != nil {
		t.Fatalf("remove stamp: %v", err)
	}
	rewriteKeepingMtime(t, source)

	got := mustInspect(t, source, staged, startedAt)
	if !got.StagedKnown || !got.StagedBehindSource || got.Reason != daemonbin.ReasonContentMismatch {
		t.Fatalf("Inspect() = %+v, want the hash fallback to catch the changed source", got)
	}
}

func TestInspectDetectsChangedBinaryDespiteStamp(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, source, staged string)
	}{
		{"source replaced", func(t *testing.T, source, _ string) {
			setModTime(t, source, modTime(t, source).Add(time.Hour))
			writeFile(t, source, "BBBBBBBBBB")
		}},
		{"staged replaced", func(t *testing.T, _, staged string) {
			setModTime(t, staged, modTime(t, staged).Add(time.Hour))
			writeFile(t, staged, "CCCCCCCCCC")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, staged, startedAt := stagedPair(t)
			tc.change(t, source, staged)
			got := mustInspect(t, source, staged, startedAt.Add(2*time.Hour))
			if !got.StagedKnown || !got.StagedBehindSource {
				t.Fatalf("Inspect() = %+v, want StagedBehindSource", got)
			}
		})
	}
}

func TestInspectStampsAHashConfirmedMatch(t *testing.T) {
	source, staged, startedAt := stagedPair(t)
	if err := os.Remove(filepath.Join(filepath.Dir(staged), daemonbin.StampName)); err != nil {
		t.Fatalf("remove stamp: %v", err)
	}
	if got := mustInspect(t, source, staged, startedAt); got.StagedBehindSource {
		t.Fatalf("Inspect() = %+v, want current", got)
	}
	rewriteKeepingMtime(t, source)
	if got := mustInspect(t, source, staged, startedAt); !got.StagedKnown || got.StagedBehindSource {
		t.Fatalf("Inspect() = %+v, want the second call to reuse the stamp the first one left", got)
	}
}

func TestNeedsStageHonoursStampAndStillSeesChanges(t *testing.T) {
	source, staged, _ := stagedPair(t)
	rewriteKeepingMtime(t, source)
	if needs, _, err := daemonbin.NeedsStage(source, staged); err != nil || needs {
		t.Fatalf("NeedsStage() = %v, %v; want a stamped pair left alone", needs, err)
	}
	setModTime(t, source, modTime(t, source).Add(time.Hour))
	needs, reason, err := daemonbin.NeedsStage(source, staged)
	if err != nil || !needs || reason != daemonbin.ReasonContentMismatch {
		t.Fatalf("NeedsStage() = %v, %q, %v; want a content mismatch once the source changed", needs, reason, err)
	}
}
