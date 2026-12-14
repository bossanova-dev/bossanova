package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
)

// realHookAuthDefaultDir and realHookAuthLegacyDir are the production
// resolvers, captured before TestMain points them at temporary directories.
var (
	realHookAuthDefaultDir = hookAuthDefaultDir
	realHookAuthLegacyDir  = hookAuthLegacyDir
)

var testHeaderRef = regexp.MustCompile(`-H @'([^']*)'`)
var testHookURL = regexp.MustCompile(`http://127\.0\.0\.1:\d+(/hooks/[^ ]+)`)

// withTempUserDirs points every per-user base directory the standard library
// resolves at a fresh temporary home, so nothing reaches the real ones.
func withTempUserDirs(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
}

// withEmptyHookAuthTokens isolates the process-wide token registry, so a sweep
// sees only the worktrees this test wrote.
func withEmptyHookAuthTokens(t *testing.T) {
	t.Helper()
	hookAuthTokens.Lock()
	prev := hookAuthTokens.byName
	hookAuthTokens.byName = map[string]hookAuthRecord{}
	hookAuthTokens.Unlock()
	t.Cleanup(func() {
		hookAuthTokens.Lock()
		hookAuthTokens.byName = prev
		hookAuthTokens.Unlock()
	})
}

func withHookAuthDirFunc(t *testing.T, resolve func() (string, error)) {
	t.Helper()
	prev := hookAuthDefaultDir
	hookAuthDefaultDir = resolve
	t.Cleanup(func() { hookAuthDefaultDir = prev })
}

// hookHeaderRefs maps each bossd hook URL path in the worktree's settings to
// the auth header file its curl command reads.
func hookHeaderRefs(t *testing.T, worktree string) map[string]string {
	t.Helper()
	refs := map[string]string{}
	hooks, _ := readSettings(t, worktree)["hooks"].(map[string]any)
	for _, groups := range hooks {
		arr, _ := groups.([]any)
		for _, g := range arr {
			gm, _ := g.(map[string]any)
			inner, _ := gm["hooks"].([]any)
			for _, h := range inner {
				hm, _ := h.(map[string]any)
				cmd, _ := hm["command"].(string)
				ref := testHeaderRef.FindStringSubmatch(cmd)
				url := testHookURL.FindStringSubmatch(cmd)
				if ref != nil && url != nil {
					refs[url[1]] = ref[1]
				}
			}
		}
	}
	return refs
}

// assertHooksAuthenticate checks that every wanted hook URL references an
// existing owner-only header file carrying its token.
func assertHooksAuthenticate(t *testing.T, worktree string, want map[string]string) map[string]string {
	t.Helper()
	refs := hookHeaderRefs(t, worktree)
	for url, token := range want {
		path, ok := refs[url]
		if !ok {
			t.Fatalf("no hook command for %s; refs = %v", url, refs)
		}
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatalf("hook %s references header file %q: %v", url, path, err)
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			t.Fatalf("header file %q mode = %v, want regular 0600", path, info.Mode())
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read header file %q: %v", path, err)
		}
		if string(got) != "Authorization: Bearer "+token+"\n" {
			t.Fatalf("header file %q = %q, want token %q", path, got, token)
		}
	}
	return refs
}

func isWithin(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

const healReceiptToken = "0123456789abcdef0123456789abcdef"

func writeLiveChatHooks(t *testing.T, worktree string) map[string]string {
	t.Helper()
	if err := WriteHookConfig(worktree, "sess-1", "", "tok-fin", 4000); err != nil {
		t.Fatalf("WriteHookConfig(finalize): %v", err)
	}
	if err := WritePromptSubmitHookConfig(worktree, "agent-1", 4000, healReceiptToken); err != nil {
		t.Fatalf("WritePromptSubmitHookConfig: %v", err)
	}
	return map[string]string{
		"/hooks/finalize/sess-1":          "tok-fin",
		"/hooks/prompt-submitted/agent-1": healReceiptToken,
		"/hooks/turn-ended/agent-1":       healReceiptToken,
	}
}

func TestHookAuthDefaultDirIsNotUserCacheDir(t *testing.T) {
	withTempUserDirs(t)
	dir, err := realHookAuthDefaultDir()
	if err != nil {
		t.Fatalf("hookAuthDefaultDir() error = %v", err)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatalf("os.UserCacheDir() error = %v", err)
	}
	if isWithin(dir, cache) {
		t.Fatalf("hook auth dir %q is inside the purgeable user cache dir %q", dir, cache)
	}
	if !isWithin(dir, os.Getenv("HOME")) {
		t.Fatalf("hook auth dir %q is not a per-user directory under HOME", dir)
	}
}

// A purge that deletes the auth directory under a live chat must heal when
// bossd next re-arms the chat's hooks (as it does for every surviving chat),
// including the turn-ended and prompt-submitted hooks it does not rewrite.
func TestHookAuthPurgedDirHealsOnRearm(t *testing.T) {
	authParent := filepath.Join(t.TempDir(), "bossd-plugin-claude")
	withHookAuthDir(t, filepath.Join(authParent, "hook-auth"))
	worktree := t.TempDir()
	want := writeLiveChatHooks(t, worktree)

	if err := os.RemoveAll(authParent); err != nil {
		t.Fatal(err)
	}
	if err := WriteHookConfig(worktree, "sess-1", "", "tok-fin", 4000); err != nil {
		t.Fatalf("re-arm WriteHookConfig: %v", err)
	}
	assertHooksAuthenticate(t, worktree, want)
}

// Hooks an older plugin installed against the cache directory must move to
// the durable directory, carrying their tokens, when bossd re-arms the chat.
func TestHookAuthLegacyCacheRefsMoveToDurableDir(t *testing.T) {
	withTempUserDirs(t)
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	withHookAuthDir(t, filepath.Join(cache, "bossd-plugin-claude", "hook-auth"))
	worktree := t.TempDir()
	want := writeLiveChatHooks(t, worktree)

	withHookAuthDirFunc(t, realHookAuthDefaultDir)
	prevLegacy := hookAuthLegacyDir
	hookAuthLegacyDir = realHookAuthLegacyDir
	t.Cleanup(func() { hookAuthLegacyDir = prevLegacy })
	if err := WriteHookConfig(worktree, "sess-1", "", "tok-fin", 4000); err != nil {
		t.Fatalf("re-arm WriteHookConfig: %v", err)
	}
	for url, path := range assertHooksAuthenticate(t, worktree, want) {
		if isWithin(path, cache) {
			t.Errorf("hook %s still reads its token from the cache dir: %s", url, path)
		}
	}
}

// A purge between bossd calls heals on the background sweep alone, without
// any RPC touching the chat.
func TestHookAuthPurgedDirHealsOnSweep(t *testing.T) {
	withEmptyHookAuthTokens(t)
	authParent := filepath.Join(t.TempDir(), "bossd-plugin-claude")
	withHookAuthDir(t, filepath.Join(authParent, "hook-auth"))
	worktree := t.TempDir()
	want := writeLiveChatHooks(t, worktree)

	if err := os.RemoveAll(authParent); err != nil {
		t.Fatal(err)
	}
	if err := sweepHookAuth(); err != nil {
		t.Fatalf("sweepHookAuth: %v", err)
	}
	assertHooksAuthenticate(t, worktree, want)
}

// A worktree removed after its hooks were written gets no header files back.
func TestHookAuthSweepSkipsRemovedWorktree(t *testing.T) {
	withEmptyHookAuthTokens(t)
	authDir := filepath.Join(t.TempDir(), "bossd-plugin-claude", "hook-auth")
	withHookAuthDir(t, authDir)
	worktree := t.TempDir()
	writeLiveChatHooks(t, worktree)

	if err := os.RemoveAll(worktree); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(authDir); err != nil {
		t.Fatal(err)
	}
	if err := sweepHookAuth(); err != nil {
		t.Fatalf("sweepHookAuth: %v", err)
	}
	if _, err := os.Stat(worktree); !os.IsNotExist(err) {
		t.Fatalf("sweep re-created removed worktree (err=%v)", err)
	}
	if _, err := os.Stat(authDir); !os.IsNotExist(err) {
		t.Fatalf("sweep wrote header files for a removed worktree (err=%v)", err)
	}
}

// The healer started with the plugin restores a purge on its next tick.
func TestHookAuthHealerRestoresPurgeOnTick(t *testing.T) {
	withEmptyHookAuthTokens(t)
	authParent := filepath.Join(t.TempDir(), "bossd-plugin-claude")
	withHookAuthDir(t, filepath.Join(authParent, "hook-auth"))
	worktree := t.TempDir()
	want := writeLiveChatHooks(t, worktree)
	if err := os.RemoveAll(authParent); err != nil {
		t.Fatal(err)
	}

	synctest.Test(t, func(t *testing.T) {
		stop := startHookAuthHealer(zerolog.Nop(), hookAuthHealInterval)
		defer stop()
		time.Sleep(hookAuthHealInterval)
		synctest.Wait()
		assertHooksAuthenticate(t, worktree, want)
	})
}
