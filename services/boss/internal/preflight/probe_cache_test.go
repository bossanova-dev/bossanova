package preflight

import (
	"errors"
	"testing"
	"time"
)

type probeCacheFixture struct {
	cache probeCache
	now   time.Time
	path  string
	calls int
	err   error
}

func newProbeCacheFixture(t *testing.T) *probeCacheFixture {
	t.Helper()
	dir := t.TempDir()
	f := &probeCacheFixture{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), path: "/usr/bin:/bin"}
	f.cache = probeCache{
		dir:  func() (string, error) { return dir, nil },
		now:  func() time.Time { return f.now },
		ttl:  probeCacheTTL,
		path: func() string { return f.path },
	}
	return f
}

func (f *probeCacheFixture) probe(shell, worktree, line string) error {
	return f.cache.wrap(func(string, string, string) error {
		f.calls++
		return f.err
	})(shell, worktree, line)
}

func TestProbeCacheSkipsTheShellAfterASuccess(t *testing.T) {
	f := newProbeCacheFixture(t)
	for range 3 {
		if err := f.probe("/bin/fish", "/work", "command -v claude"); err != nil {
			t.Fatalf("probe: %v", err)
		}
	}
	if f.calls != 1 {
		t.Fatalf("shell probed %d times, want once", f.calls)
	}
}

func TestProbeCacheNeverRemembersAFailure(t *testing.T) {
	f := newProbeCacheFixture(t)
	f.err = errors.New("not found")
	for range 2 {
		if err := f.probe("/bin/fish", "/work", "command -v claude"); err == nil {
			t.Fatal("a failed probe reported success")
		}
	}
	if f.calls != 2 {
		t.Fatalf("shell probed %d times, want every attempt to run", f.calls)
	}

	f.err = nil
	if err := f.probe("/bin/fish", "/work", "command -v claude"); err != nil {
		t.Fatalf("probe after fix: %v", err)
	}
	if f.calls != 3 {
		t.Fatalf("a fixed agent must be probed for real, calls = %d", f.calls)
	}
}

func TestProbeCacheKeyCoversShellAgentPathAndDirectory(t *testing.T) {
	f := newProbeCacheFixture(t)
	if err := f.probe("/bin/fish", "/work", "command -v claude"); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(){
		"shell":     func() { _ = f.probe("/bin/zsh", "/work", "command -v claude") },
		"agent":     func() { _ = f.probe("/bin/fish", "/work", "command -v codex") },
		"directory": func() { _ = f.probe("/bin/fish", "/other", "command -v claude") },
		"PATH": func() {
			f.path = "/opt/bin:/usr/bin"
			_ = f.probe("/bin/fish", "/work", "command -v claude")
		},
	} {
		before := f.calls
		change()
		if f.calls != before+1 {
			t.Errorf("changing the %s reused a cached probe", name)
		}
	}
}

func TestProbeCacheExpires(t *testing.T) {
	f := newProbeCacheFixture(t)
	if err := f.probe("/bin/fish", "/work", "command -v claude"); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(probeCacheTTL - time.Second)
	_ = f.probe("/bin/fish", "/work", "command -v claude")
	if f.calls != 1 {
		t.Fatalf("an entry inside its TTL was probed again, calls = %d", f.calls)
	}
	f.now = f.now.Add(2 * time.Second)
	_ = f.probe("/bin/fish", "/work", "command -v claude")
	if f.calls != 2 {
		t.Fatalf("an expired entry was trusted, calls = %d", f.calls)
	}
}

func TestProbeCacheFallsBackToProbingWithoutAStore(t *testing.T) {
	f := newProbeCacheFixture(t)
	f.cache.dir = func() (string, error) { return "", errors.New("no app data dir") }
	for range 2 {
		if err := f.probe("/bin/fish", "/work", "command -v claude"); err != nil {
			t.Fatal(err)
		}
	}
	if f.calls != 2 {
		t.Fatalf("calls = %d, want a probe each time when nothing can be stored", f.calls)
	}
}

func TestCachedMissingAgentStillBlocksEveryLaunch(t *testing.T) {
	f := newProbeCacheFixture(t)
	f.err = errors.New("exit status 1")
	run := f.cache.wrap(func(string, string, string) error {
		f.calls++
		return f.err
	})
	for range 2 {
		if issue := checkAgentResolvable("/bin/zsh", "claude", "/work", run); issue == nil {
			t.Fatal("a missing agent must keep blocking")
		}
	}
	if f.calls != 2 {
		t.Fatalf("calls = %d, want the missing agent re-probed each launch", f.calls)
	}
}
