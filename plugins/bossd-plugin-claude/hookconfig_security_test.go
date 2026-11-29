package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func hookConfigWriters() map[string]func(string) error {
	return map[string]func(string) error{
		"stop":   func(wt string) error { return WriteHookConfig(wt, "session", "agent", "token", 4242) },
		"remove": func(wt string) error { return RemoveRunHookConfig(wt, "agent") },
		"prompt": func(wt string) error { return WritePromptSubmitHookConfig(wt, "agent", 4242, "token") },
	}
}

func TestHookConfigRefusesSymlinkedClaudeDir(t *testing.T) {
	for name, write := range hookConfigWriters() {
		t.Run(name, func(t *testing.T) {
			worktree, outside := t.TempDir(), t.TempDir()
			if err := os.Symlink(outside, filepath.Join(worktree, ".claude")); err != nil {
				t.Fatal(err)
			}
			if err := write(worktree); err == nil {
				t.Error("hook writer accepted symlinked .claude directory")
			}
			entries, err := os.ReadDir(outside)
			if err != nil || len(entries) != 0 {
				t.Fatalf("outside directory changed: entries=%v, error=%v", entries, err)
			}
		})
	}
}

func TestHookConfigRefusesSymlinkedSettingsFile(t *testing.T) {
	for name, write := range hookConfigWriters() {
		t.Run(name, func(t *testing.T) {
			worktree, outside := t.TempDir(), t.TempDir()
			claudeDir := filepath.Join(worktree, ".claude")
			if err := os.Mkdir(claudeDir, 0o700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(outside, "credentials.json")
			const original = `{"private":"outside-only","hooks":{"Stop":[{"matcher":"bossd-agent-run-agent"}]}}`
			if err := os.WriteFile(target, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			leaf := filepath.Join(claudeDir, "settings.local.json")
			if err := os.Symlink(target, leaf); err != nil {
				t.Fatal(err)
			}
			if err := write(worktree); err == nil {
				t.Error("hook writer accepted symlinked settings file")
			}
			data, err := os.ReadFile(target)
			if err != nil || string(data) != original {
				t.Fatalf("outside file changed: data=%q, error=%v", data, err)
			}
			info, err := os.Lstat(leaf)
			if err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("settings link replaced by a copy of outside data: info=%v, error=%v", info, err)
			}
			entries, err := os.ReadDir(claudeDir)
			if err != nil || len(entries) != 1 {
				t.Fatalf("unexpected settings copies or temporary files: entries=%v, error=%v", entries, err)
			}
		})
	}
}

func withHookAuthDir(t *testing.T, dir string) {
	t.Helper()
	prev := hookAuthDefaultDir
	hookAuthDefaultDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { hookAuthDefaultDir = prev })
}

type fakeOwnedDirInfo struct {
	mode fs.FileMode
	uid  uint32
}

func (f fakeOwnedDirInfo) Name() string       { return "hook-auth" }
func (f fakeOwnedDirInfo) Size() int64        { return 0 }
func (f fakeOwnedDirInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeOwnedDirInfo) ModTime() time.Time { return time.Time{} }
func (f fakeOwnedDirInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeOwnedDirInfo) Sys() any           { return &syscall.Stat_t{Uid: f.uid} }

func TestHookTokenOffArgvWriteAndRead(t *testing.T) {
	base := t.TempDir()
	authDir := filepath.Join(base, "bossd-plugin-claude", "hook-auth")
	withHookAuthDir(t, authDir)

	worktree := filepath.Join(t.TempDir(), "wt-a")
	const token = "secret-token-123"

	path, err := writeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1", token)
	if err != nil {
		t.Fatalf("writeHookAuthFile() error = %v", err)
	}
	if !filepath.IsAbs(path) {
		t.Fatalf("returned path %q is not absolute", path)
	}
	if filepath.Dir(path) != authDir {
		t.Fatalf("path dir = %q, want %q", filepath.Dir(path), authDir)
	}

	wantSum := sha256.Sum256([]byte(filepath.Clean(worktree) + "\x00" + hookAuthKindStopRun + "\x00" + "agent-1"))
	wantName := hex.EncodeToString(wantSum[:])
	if filepath.Base(path) != wantName {
		t.Fatalf("filename = %q, want %q", filepath.Base(path), wantName)
	}

	for _, dir := range []string{filepath.Dir(authDir), authDir} {
		info, statErr := os.Lstat(dir)
		if statErr != nil {
			t.Fatalf("lstat %q: %v", dir, statErr)
		}
		if !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatalf("dir %q mode = %v, want dir 0700", dir, info.Mode())
		}
	}

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat header file: %v", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("header file mode = %v, want regular 0600", info.Mode())
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read header file: %v", err)
	}
	wantContent := "Authorization: Bearer " + token + "\n"
	if string(got) != wantContent {
		t.Fatalf("header content = %q, want %q", string(got), wantContent)
	}

	const rotated = "rotated-token-456"
	path2, err := writeHookAuthFile(worktree+string(filepath.Separator)+".", hookAuthKindStopRun, "agent-1", rotated)
	if err != nil {
		t.Fatalf("overwrite writeHookAuthFile() error = %v", err)
	}
	if path2 != path {
		t.Fatalf("overwrite path = %q, want %q", path2, path)
	}
	got2, err := os.ReadFile(path2)
	if err != nil {
		t.Fatalf("read overwritten header file: %v", err)
	}
	if string(got2) != "Authorization: Bearer "+rotated+"\n" {
		t.Fatalf("overwritten content = %q, want rotated header", string(got2))
	}
	entries, err := os.ReadDir(authDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("authDir entries = %v (err=%v), want exactly 1 entry", entries, err)
	}

	kinds := []string{
		hookAuthKindStopFinalize,
		hookAuthKindStopRun,
		hookAuthKindNotification,
		hookAuthKindPromptSubmitted,
		hookAuthKindTurnEnded,
	}
	seen := make(map[string]string, len(kinds)+2)
	for _, kind := range kinds {
		p, writeErr := writeHookAuthFile(worktree, kind, "id-1", "tok-"+kind)
		if writeErr != nil {
			t.Fatalf("writeHookAuthFile(kind=%s) error = %v", kind, writeErr)
		}
		if prev, dup := seen[p]; dup {
			t.Fatalf("kind %s collided with %s at %q", kind, prev, p)
		}
		seen[p] = kind
	}
	otherIDPath, err := writeHookAuthFile(worktree, hookAuthKindStopRun, "id-2", "tok-id-2")
	if err != nil {
		t.Fatalf("writeHookAuthFile(other id) error = %v", err)
	}
	if prev, dup := seen[otherIDPath]; dup {
		t.Fatalf("other id collided with %s at %q", prev, otherIDPath)
	}
	otherWTPath, err := writeHookAuthFile(filepath.Join(t.TempDir(), "wt-b"), hookAuthKindStopRun, "id-1", "tok-wt-b")
	if err != nil {
		t.Fatalf("writeHookAuthFile(other wt) error = %v", err)
	}
	if prev, dup := seen[otherWTPath]; dup {
		t.Fatalf("other worktree collided with %s at %q", prev, otherWTPath)
	}

	arg, err := curlAuthHeaderArg(path)
	if err != nil {
		t.Fatalf("curlAuthHeaderArg(%q) error = %v", path, err)
	}
	if wantArg := "-H @'" + path + "'"; arg != wantArg {
		t.Fatalf("curlAuthHeaderArg() = %q, want %q", arg, wantArg)
	}
	for _, bad := range []string{"", "/tmp/a'b", "/tmp/a\nb", "/tmp/a\rb", "/tmp/a\x00b"} {
		if _, err := curlAuthHeaderArg(bad); err == nil {
			t.Errorf("curlAuthHeaderArg(%q) succeeded, want error", bad)
		}
	}
}

func TestHookTokenOffArgvRemove(t *testing.T) {
	base := t.TempDir()
	authDir := filepath.Join(base, "bossd-plugin-claude", "hook-auth")
	withHookAuthDir(t, authDir)

	worktree := filepath.Join(t.TempDir(), "wt")

	if err := removeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1"); err != nil {
		t.Fatalf("removeHookAuthFile() on absent dir error = %v", err)
	}
	if _, err := os.Lstat(authDir); !os.IsNotExist(err) {
		t.Fatalf("removeHookAuthFile() created absent dir or unexpected err: %v", err)
	}

	path, err := writeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1", "tok-remove")
	if err != nil {
		t.Fatalf("writeHookAuthFile() error = %v", err)
	}
	if err := removeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1"); err != nil {
		t.Fatalf("first removeHookAuthFile() error = %v", err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("header file still exists after removal (err=%v)", err)
	}
	if err := removeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1"); err != nil {
		t.Fatalf("second removeHookAuthFile() error = %v", err)
	}

	if err := removeHookAuthFile("", hookAuthKindStopRun, "agent-1"); err == nil {
		t.Error("removeHookAuthFile() accepted empty worktreePath")
	}
	if err := removeHookAuthFile(worktree, "", "agent-1"); err == nil {
		t.Error("removeHookAuthFile() accepted empty hookKind")
	}
	if err := removeHookAuthFile(worktree, hookAuthKindStopRun, ""); err == nil {
		t.Error("removeHookAuthFile() accepted empty identity")
	}
}

func TestHookTokenOffArgvRefusesUnsafeDirAndInputs(t *testing.T) {
	worktree := filepath.Join(t.TempDir(), "wt")

	t.Run("symlinked hook-auth dir", func(t *testing.T) {
		base, outside := t.TempDir(), t.TempDir()
		link := filepath.Join(base, "hook-auth")
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
		withHookAuthDir(t, link)
		if _, err := writeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1", "tok"); err == nil {
			t.Error("writeHookAuthFile() accepted symlinked dir")
		}
		if err := removeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1"); err == nil {
			t.Error("removeHookAuthFile() accepted symlinked dir")
		}
		entries, err := os.ReadDir(outside)
		if err != nil || len(entries) != 0 {
			t.Fatalf("outside dir modified: entries=%v err=%v", entries, err)
		}
	})

	t.Run("symlinked parent dir", func(t *testing.T) {
		base, outside := t.TempDir(), t.TempDir()
		parentLink := filepath.Join(base, "bossd-plugin-claude")
		if err := os.Symlink(outside, parentLink); err != nil {
			t.Fatal(err)
		}
		withHookAuthDir(t, filepath.Join(parentLink, "hook-auth"))
		if _, err := writeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1", "tok"); err == nil {
			t.Error("writeHookAuthFile() accepted symlinked parent dir")
		}
		if err := removeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1"); err == nil {
			t.Error("removeHookAuthFile() accepted symlinked parent dir")
		}
	})

	t.Run("non-directory hook-auth path", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "hook-auth")
		if err := os.WriteFile(blocker, []byte("not-a-dir"), 0o600); err != nil {
			t.Fatal(err)
		}
		withHookAuthDir(t, blocker)
		if _, err := writeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1", "tok"); err == nil {
			t.Error("writeHookAuthFile() accepted regular file as dir")
		}
		if err := removeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1"); err == nil {
			t.Error("removeHookAuthFile() accepted regular file as dir")
		}
	})

	for _, perm := range []fs.FileMode{0o750, 0o755, 0o704, 0o710} {
		t.Run("permissive dir "+perm.String(), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "hook-auth")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, perm); err != nil {
				t.Fatal(err)
			}
			withHookAuthDir(t, dir)
			if _, err := writeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1", "tok"); err == nil {
				t.Errorf("writeHookAuthFile() accepted dir mode %04o", perm)
			}
			if err := removeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1"); err == nil {
				t.Errorf("removeHookAuthFile() accepted dir mode %04o", perm)
			}
		})
	}

	t.Run("permissive parent dir", func(t *testing.T) {
		parent := filepath.Join(t.TempDir(), "bossd-plugin-claude")
		if err := os.Mkdir(parent, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(parent, 0o750); err != nil {
			t.Fatal(err)
		}
		withHookAuthDir(t, filepath.Join(parent, "hook-auth"))
		if _, err := writeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1", "tok"); err == nil {
			t.Error("writeHookAuthFile() accepted group-readable parent dir")
		}
	})

	t.Run("wrong owner dir", func(t *testing.T) {
		otherUID := uint32(os.Getuid()) + 1
		info := fakeOwnedDirInfo{mode: fs.ModeDir | 0o700, uid: otherUID}
		if err := validateHookAuthDirInfo("/tmp/hook-auth", info); err == nil {
			t.Error("validateHookAuthDirInfo() accepted directory owned by another uid")
		}
	})

	t.Run("symlinked target file", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "hook-auth")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(t.TempDir(), "outside.txt")
		const original = "keep-me"
		if err := os.WriteFile(outside, []byte(original), 0o600); err != nil {
			t.Fatal(err)
		}
		name := hookAuthFileName(worktree, hookAuthKindStopRun, "agent-1")
		leaf := filepath.Join(dir, name)
		if err := os.Symlink(outside, leaf); err != nil {
			t.Fatal(err)
		}
		withHookAuthDir(t, dir)

		if _, err := writeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1", "tok"); err == nil {
			t.Error("writeHookAuthFile() accepted symlinked target file")
		}
		if err := removeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1"); err == nil {
			t.Error("removeHookAuthFile() accepted symlinked target file")
		}
		got, err := os.ReadFile(outside)
		if err != nil || string(got) != original {
			t.Fatalf("outside file changed: got=%q err=%v", string(got), err)
		}
		if linfo, err := os.Lstat(leaf); err != nil || linfo.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("symlink leaf altered: info=%v err=%v", linfo, err)
		}
	})

	t.Run("single quote in header dir path", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "bob's-cache", "hook-auth")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		withHookAuthDir(t, dir)
		if _, err := writeHookAuthFile(worktree, hookAuthKindStopRun, "agent-1", "tok"); err == nil {
			t.Error("writeHookAuthFile() accepted directory path containing single quote")
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			t.Fatalf("unexpected files written into quoted dir: entries=%v err=%v", entries, err)
		}
	})

	t.Run("invalid arguments and control chars in token", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "hook-auth")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		withHookAuthDir(t, dir)

		badCalls := []struct {
			name, wt, kind, id, tok string
		}{
			{"empty worktree", "", hookAuthKindStopRun, "agent-1", "tok"},
			{"empty kind", worktree, "", "agent-1", "tok"},
			{"empty identity", worktree, hookAuthKindStopRun, "", "tok"},
			{"empty token", worktree, hookAuthKindStopRun, "agent-1", ""},
			{"newline in token", worktree, hookAuthKindStopRun, "agent-1", "tok\nX-Injected: 1"},
			{"cr in token", worktree, hookAuthKindStopRun, "agent-1", "tok\rX-Injected: 1"},
			{"nul in token", worktree, hookAuthKindStopRun, "agent-1", "tok\x00rest"},
		}
		for _, tc := range badCalls {
			if _, err := writeHookAuthFile(tc.wt, tc.kind, tc.id, tc.tok); err == nil {
				t.Errorf("writeHookAuthFile(%s) succeeded, want error", tc.name)
			}
		}
	})
}

func TestHookTokenOffArgvDefaultDirIsolated(t *testing.T) {
	defaultDir, err := hookAuthDefaultDir()
	if err != nil {
		t.Fatalf("hookAuthDefaultDir() error = %v", err)
	}
	path, err := writeHookAuthFile(t.TempDir(), hookAuthKindStopRun, "isolated-check", "tok-isolated")
	if err != nil {
		t.Fatalf("writeHookAuthFile() with TestMain default dir error = %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	if filepath.Dir(path) != defaultDir {
		t.Fatalf("header file dir = %q, want TestMain isolated dir %q", filepath.Dir(path), defaultDir)
	}
}

func assertHookAuthFile(t *testing.T, authDir, worktree, hookKind, identity, wantToken string) string {
	t.Helper()
	dirInfo, err := os.Lstat(authDir)
	if err != nil {
		t.Fatalf("lstat authDir %q: %v", authDir, err)
	}
	if !dirInfo.IsDir() || dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("authDir %q mode = %v, want dir 0700", authDir, dirInfo.Mode())
	}
	headerPath := filepath.Join(authDir, hookAuthFileName(worktree, hookKind, identity))
	info, err := os.Lstat(headerPath)
	if err != nil {
		t.Fatalf("lstat header file (%s/%s) %q: %v", hookKind, identity, headerPath, err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("header file %q mode = %v, want regular 0600", headerPath, info.Mode())
	}
	got, err := os.ReadFile(headerPath)
	if err != nil {
		t.Fatalf("read header file %q: %v", headerPath, err)
	}
	want := "Authorization: Bearer " + wantToken + "\n"
	if string(got) != want {
		t.Fatalf("header file %q content = %q, want %q", headerPath, string(got), want)
	}
	return headerPath
}

func assertHookAuthFileAbsent(t *testing.T, authDir, worktree, hookKind, identity string) {
	t.Helper()
	headerPath := filepath.Join(authDir, hookAuthFileName(worktree, hookKind, identity))
	if _, err := os.Lstat(headerPath); !os.IsNotExist(err) {
		t.Fatalf("header file (%s/%s) %q still exists (err=%v)", hookKind, identity, headerPath, err)
	}
}

func assertHookEntryUsesHeaderFile(t *testing.T, entry map[string]any, headerPath, secret string, extraSubstrings ...string) {
	t.Helper()
	cmd := notifCommand(entry)
	if cmd == "" {
		t.Fatalf("hook entry has empty command: %#v", entry)
	}
	if strings.Contains(cmd, secret) {
		t.Fatalf("hook command leaked bearer token %q in argv: %s", secret, cmd)
	}
	wantArg := "-H @'" + headerPath + "'"
	if !strings.Contains(cmd, wantArg) {
		t.Fatalf("hook command missing %q: %s", wantArg, cmd)
	}
	for _, sub := range extraSubstrings {
		if !strings.Contains(cmd, sub) {
			t.Fatalf("hook command missing %q: %s", sub, cmd)
		}
	}
}

func TestHookTokenOffArgvAllHookKinds(t *testing.T) {
	authDir := filepath.Join(t.TempDir(), "bossd-plugin-claude", "hook-auth")
	withHookAuthDir(t, authDir)

	worktree := t.TempDir()
	const (
		finalizeTok = "tok-finalize-secret-111"
		runTok      = "tok-run-secret-222"
		receiptTok  = "0123456789abcdef0123456789abcdef"
	)

	if err := WriteHookConfig(worktree, "sess-fin", "", finalizeTok, 45678); err != nil {
		t.Fatalf("WriteHookConfig(finalize): %v", err)
	}
	if err := WriteHookConfig(worktree, "sess-run", "agent-run-1", runTok, 45679); err != nil {
		t.Fatalf("WriteHookConfig(run): %v", err)
	}
	if err := WritePromptSubmitHookConfig(worktree, "agent-chat-1", 45680, receiptTok); err != nil {
		t.Fatalf("WritePromptSubmitHookConfig: %v", err)
	}

	rawSettings, err := os.ReadFile(filepath.Join(worktree, ".claude", "settings.local.json"))
	if err != nil {
		t.Fatalf("read raw settings.local.json: %v", err)
	}
	for _, secret := range []string{finalizeTok, runTok, receiptTok} {
		if bytes.Contains(rawSettings, []byte(secret)) {
			t.Fatalf("settings.local.json contains bearer token %q:\n%s", secret, rawSettings)
		}
	}

	settings := readSettings(t, worktree)

	finalizePath := assertHookAuthFile(t, authDir, worktree, hookAuthKindStopFinalize, "sess-fin", finalizeTok)
	assertHookEntryUsesHeaderFile(t, findBossdStop(t, settings), finalizePath, finalizeTok,
		"curl -sf --max-time 5 -X POST ",
		"http://127.0.0.1:45678/hooks/finalize/sess-fin",
	)

	runStopPath := assertHookAuthFile(t, authDir, worktree, hookAuthKindStopRun, "agent-run-1", runTok)
	assertHookEntryUsesHeaderFile(t, findRunStop(t, settings, "agent-run-1"), runStopPath, runTok,
		"curl -sf --max-time 5 -X POST ",
		"http://127.0.0.1:45679/hooks/agent-run-complete/agent-run-1",
	)

	notifPath := assertHookAuthFile(t, authDir, worktree, hookAuthKindNotification, "agent-run-1", runTok)
	assertHookEntryUsesHeaderFile(t, findRunNotification(t, settings, "agent-run-1"), notifPath, runTok,
		"curl -sf --max-time 5 -X POST ",
		`-H "Content-Type: application/json" --data-binary @-`,
		"http://127.0.0.1:45679/hooks/question/agent-run-1",
	)

	submits, _ := promptSubmitEntries(t, settings)
	if len(submits) != 1 {
		t.Fatalf("prompt-submitted entries = %d, want 1", len(submits))
	}
	submitPath := assertHookAuthFile(t, authDir, worktree, hookAuthKindPromptSubmitted, "agent-chat-1", receiptTok)
	assertHookEntryUsesHeaderFile(t, submits[0], submitPath, receiptTok,
		"curl -s --max-time 2 -X POST ",
		`-H "Content-Type: application/json" --data-binary @-`,
		"http://127.0.0.1:45680/hooks/prompt-submitted/agent-chat-1 >/dev/null 2>&1 || true",
	)

	turns, _ := turnEndedEntries(t, settings)
	if len(turns) != 1 {
		t.Fatalf("turn-ended entries = %d, want 1", len(turns))
	}
	turnPath := assertHookAuthFile(t, authDir, worktree, hookAuthKindTurnEnded, "agent-chat-1", receiptTok)
	assertHookEntryUsesHeaderFile(t, turns[0], turnPath, receiptTok,
		"curl -s --max-time 2 -X POST ",
		`-H "Content-Type: application/json" --data-binary @-`,
		"http://127.0.0.1:45680/hooks/turn-ended/agent-chat-1 >/dev/null 2>&1 || true",
	)
}

func TestHookTokenOffArgvRemoveRunDeletesHeaderFiles(t *testing.T) {
	authDir := filepath.Join(t.TempDir(), "bossd-plugin-claude", "hook-auth")
	withHookAuthDir(t, authDir)

	worktree := t.TempDir()
	const receiptTok = "abcdef0123456789abcdef0123456789"

	if err := WriteHookConfig(worktree, "sess-1", "", "tok-fin", 4000); err != nil {
		t.Fatalf("WriteHookConfig(finalize): %v", err)
	}
	if err := WriteHookConfig(worktree, "sess-1", "agent-1", "tok-run", 4000); err != nil {
		t.Fatalf("WriteHookConfig(run): %v", err)
	}
	if err := WritePromptSubmitHookConfig(worktree, "agent-1", 4000, receiptTok); err != nil {
		t.Fatalf("WritePromptSubmitHookConfig: %v", err)
	}

	if err := RemoveRunHookConfig(worktree, "agent-1"); err != nil {
		t.Fatalf("first RemoveRunHookConfig: %v", err)
	}

	assertHookAuthFileAbsent(t, authDir, worktree, hookAuthKindStopRun, "agent-1")
	assertHookAuthFileAbsent(t, authDir, worktree, hookAuthKindNotification, "agent-1")
	assertHookAuthFileAbsent(t, authDir, worktree, hookAuthKindPromptSubmitted, "agent-1")
	assertHookAuthFile(t, authDir, worktree, hookAuthKindStopFinalize, "sess-1", "tok-fin")
	assertHookAuthFile(t, authDir, worktree, hookAuthKindTurnEnded, "agent-1", receiptTok)

	if err := RemoveRunHookConfig(worktree, "agent-1"); err != nil {
		t.Fatalf("second RemoveRunHookConfig: %v", err)
	}

	orphanWT := t.TempDir()
	if _, err := writeHookAuthFile(orphanWT, hookAuthKindStopRun, "agent-orphan", "tok-o"); err != nil {
		t.Fatal(err)
	}
	if _, err := writeHookAuthFile(orphanWT, hookAuthKindNotification, "agent-orphan", "tok-o"); err != nil {
		t.Fatal(err)
	}
	if _, err := writeHookAuthFile(orphanWT, hookAuthKindPromptSubmitted, "agent-orphan", "tok-o"); err != nil {
		t.Fatal(err)
	}
	if _, err := writeHookAuthFile(orphanWT, hookAuthKindTurnEnded, "agent-orphan", "tok-o"); err != nil {
		t.Fatal(err)
	}
	if err := RemoveRunHookConfig(orphanWT, "agent-orphan"); err != nil {
		t.Fatalf("RemoveRunHookConfig on worktree without .claude: %v", err)
	}
	assertHookAuthFileAbsent(t, authDir, orphanWT, hookAuthKindStopRun, "agent-orphan")
	assertHookAuthFileAbsent(t, authDir, orphanWT, hookAuthKindNotification, "agent-orphan")
	assertHookAuthFileAbsent(t, authDir, orphanWT, hookAuthKindPromptSubmitted, "agent-orphan")
	assertHookAuthFile(t, authDir, orphanWT, hookAuthKindTurnEnded, "agent-orphan", "tok-o")
}

func TestHookTokenOffArgvPruneAndCapDeleteStaleHeaderFiles(t *testing.T) {
	t.Run("stale run and notification hooks pruned", func(t *testing.T) {
		authDir := filepath.Join(t.TempDir(), "bossd-plugin-claude", "hook-auth")
		withHookAuthDir(t, authDir)
		wt := t.TempDir()

		if err := WriteHookConfig(wt, "sess-1", "run-old", "tok-old", 4000); err != nil {
			t.Fatalf("WriteHookConfig(run-old): %v", err)
		}
		assertHookAuthFile(t, authDir, wt, hookAuthKindStopRun, "run-old", "tok-old")
		assertHookAuthFile(t, authDir, wt, hookAuthKindNotification, "run-old", "tok-old")

		if err := WriteHookConfig(wt, "sess-1", "run-new", "tok-new", 4000); err != nil {
			t.Fatalf("WriteHookConfig(run-new): %v", err)
		}
		assertHookAuthFileAbsent(t, authDir, wt, hookAuthKindStopRun, "run-old")
		assertHookAuthFileAbsent(t, authDir, wt, hookAuthKindNotification, "run-old")
		assertHookAuthFile(t, authDir, wt, hookAuthKindStopRun, "run-new", "tok-new")
		assertHookAuthFile(t, authDir, wt, hookAuthKindNotification, "run-new", "tok-new")
	})

	t.Run("stale prompt-submitted hooks pruned", func(t *testing.T) {
		authDir := filepath.Join(t.TempDir(), "bossd-plugin-claude", "hook-auth")
		withHookAuthDir(t, authDir)
		wt := t.TempDir()

		if err := WritePromptSubmitHookConfig(wt, "chat-1", 4242, "aaaa1111"); err != nil {
			t.Fatalf("WritePromptSubmitHookConfig(chat-1): %v", err)
		}
		if err := WritePromptSubmitHookConfig(wt, "chat-2", 4242, "bbbb2222"); err != nil {
			t.Fatalf("WritePromptSubmitHookConfig(chat-2): %v", err)
		}
		assertHookAuthFileAbsent(t, authDir, wt, hookAuthKindPromptSubmitted, "chat-1")
		assertHookAuthFile(t, authDir, wt, hookAuthKindTurnEnded, "chat-1", "aaaa1111")
		assertHookAuthFile(t, authDir, wt, hookAuthKindPromptSubmitted, "chat-2", "bbbb2222")
		assertHookAuthFile(t, authDir, wt, hookAuthKindTurnEnded, "chat-2", "bbbb2222")

		if err := WritePromptSubmitHookConfig(wt, "chat-2", 4242, ""); err != nil {
			t.Fatalf("WritePromptSubmitHookConfig(chat-2 empty): %v", err)
		}
		assertHookAuthFileAbsent(t, authDir, wt, hookAuthKindPromptSubmitted, "chat-2")
	})

	t.Run("capped turn-ended hooks delete dropped header files", func(t *testing.T) {
		authDir := filepath.Join(t.TempDir(), "bossd-plugin-claude", "hook-auth")
		withHookAuthDir(t, authDir)
		wt := t.TempDir()

		total := maxTurnEndedHooks + 2
		for i := range total {
			id := fmt.Sprintf("agent-%02d", i)
			tok := fmt.Sprintf("deadbeef%02d", i)
			if err := WritePromptSubmitHookConfig(wt, id, 4242, tok); err != nil {
				t.Fatalf("WritePromptSubmitHookConfig(%s): %v", id, err)
			}
		}
		for i := range 2 {
			assertHookAuthFileAbsent(t, authDir, wt, hookAuthKindTurnEnded, fmt.Sprintf("agent-%02d", i))
		}
		for i := 2; i < total; i++ {
			id := fmt.Sprintf("agent-%02d", i)
			tok := fmt.Sprintf("deadbeef%02d", i)
			assertHookAuthFile(t, authDir, wt, hookAuthKindTurnEnded, id, tok)
		}
	})
}

func TestHookTokenOffArgvRefusesUnsafeSettingsBeforeAuthWrite(t *testing.T) {
	authDir := filepath.Join(t.TempDir(), "bossd-plugin-claude", "hook-auth")
	withHookAuthDir(t, authDir)

	for name, write := range map[string]func(string) error{
		"stop":   func(wt string) error { return WriteHookConfig(wt, "session", "agent", "token", 4242) },
		"prompt": func(wt string) error { return WritePromptSubmitHookConfig(wt, "agent", 4242, "token") },
	} {
		t.Run("symlinked .claude/"+name, func(t *testing.T) {
			worktree, outside := t.TempDir(), t.TempDir()
			if err := os.Symlink(outside, filepath.Join(worktree, ".claude")); err != nil {
				t.Fatal(err)
			}
			if err := write(worktree); err == nil {
				t.Fatal("expected error for symlinked .claude")
			}
			if _, err := os.Lstat(authDir); !os.IsNotExist(err) {
				t.Fatalf("hook auth dir should not have been created on symlink failure (err=%v)", err)
			}
		})
	}

	t.Run("unsafe auth dir fails writers without writing settings", func(t *testing.T) {
		badDir := filepath.Join(t.TempDir(), "hook-auth")
		if err := os.Mkdir(badDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(badDir, 0o755); err != nil {
			t.Fatal(err)
		}
		withHookAuthDir(t, badDir)

		wt := t.TempDir()
		if err := WriteHookConfig(wt, "sess-1", "agent-1", "tok-1", 4242); err == nil {
			t.Error("WriteHookConfig accepted group/world-readable hook-auth dir")
		}
		if _, err := os.Lstat(filepath.Join(wt, ".claude", "settings.local.json")); !os.IsNotExist(err) {
			t.Fatalf("settings.local.json should not be created when hook auth write fails (err=%v)", err)
		}
		if err := WritePromptSubmitHookConfig(wt, "agent-1", 4242, "abcd1234"); err == nil {
			t.Error("WritePromptSubmitHookConfig accepted group/world-readable hook-auth dir")
		}
		if _, err := os.Lstat(filepath.Join(wt, ".claude", "settings.local.json")); !os.IsNotExist(err) {
			t.Fatalf("settings.local.json should not be created when prompt hook auth write fails (err=%v)", err)
		}
	})

	t.Run("builders refuse single quote in header path", func(t *testing.T) {
		const badPath = "/tmp/bob's/hook-auth-file"
		if _, err := bossdStopEntry("m", "/hooks/finalize/s", badPath, 4242); err == nil {
			t.Error("bossdStopEntry accepted single quote in headerPath")
		}
		if _, err := bossdNotificationEntry("/hooks/question/a", badPath, 4242); err == nil {
			t.Error("bossdNotificationEntry accepted single quote in headerPath")
		}
		if _, err := bossdTurnEndedEntry("/hooks/turn-ended/a", 4242, badPath); err == nil {
			t.Error("bossdTurnEndedEntry accepted single quote in headerPath")
		}
		if _, err := bossdPromptSubmittedEntry("/hooks/prompt-submitted/a", 4242, badPath); err == nil {
			t.Error("bossdPromptSubmittedEntry accepted single quote in headerPath")
		}
	})
}

func TestHookTokenOffArgvEndToEndCurl(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl not on PATH")
	}

	authDir := filepath.Join(t.TempDir(), "bossd-plugin-claude", "hook-auth")
	withHookAuthDir(t, authDir)

	type capturedReq struct {
		path string
		auth string
		body string
	}
	var (
		mu       sync.Mutex
		captured = map[string]capturedReq{}
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		captured[r.URL.Path] = capturedReq{
			path: r.URL.Path,
			auth: r.Header.Get("Authorization"),
			body: string(body),
		}
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	_, portStr, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split server addr: %v", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("parse server port: %v", err)
	}

	wt := t.TempDir()
	const (
		runToken     = "tok-e2e-run-secret-999"
		receiptToken = "deadbeefcafebabe0123456789abcdef"
		stdinPayload = `{"session_id":"claude-s1","notification_type":"permission_prompt"}`
	)
	if err := WriteHookConfig(wt, "sess-e2e", "agent-e2e", runToken, port); err != nil {
		t.Fatalf("WriteHookConfig: %v", err)
	}
	if err := WritePromptSubmitHookConfig(wt, "agent-e2e-chat", port, receiptToken); err != nil {
		t.Fatalf("WritePromptSubmitHookConfig: %v", err)
	}

	settings := readSettings(t, wt)
	submits, _ := promptSubmitEntries(t, settings)
	turns, _ := turnEndedEntries(t, settings)

	cases := []struct {
		name     string
		entry    map[string]any
		wantPath string
		wantTok  string
		wantBody string
	}{
		{
			name:     "run stop",
			entry:    findRunStop(t, settings, "agent-e2e"),
			wantPath: "/hooks/agent-run-complete/agent-e2e",
			wantTok:  runToken,
		},
		{
			name:     "notification",
			entry:    findRunNotification(t, settings, "agent-e2e"),
			wantPath: "/hooks/question/agent-e2e",
			wantTok:  runToken,
			wantBody: stdinPayload,
		},
		{
			name:     "prompt submitted",
			entry:    submits[0],
			wantPath: "/hooks/prompt-submitted/agent-e2e-chat",
			wantTok:  receiptToken,
			wantBody: stdinPayload,
		},
		{
			name:     "turn ended",
			entry:    turns[0],
			wantPath: "/hooks/turn-ended/agent-e2e-chat",
			wantTok:  receiptToken,
			wantBody: stdinPayload,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmdStr := notifCommand(tc.entry)
			if strings.Contains(cmdStr, tc.wantTok) {
				t.Fatalf("rendered command contains bearer token %q: %s", tc.wantTok, cmdStr)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "sh", "-c", cmdStr)
			cmd.WaitDelay = 30 * time.Second
			cmd.Stdin = strings.NewReader(stdinPayload)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("sh -c %q failed: %v\noutput: %s", cmdStr, err, out)
			}

			mu.Lock()
			got, ok := captured[tc.wantPath]
			mu.Unlock()
			if !ok {
				t.Fatalf("server did not receive request for %s", tc.wantPath)
			}
			wantAuth := "Bearer " + tc.wantTok
			if got.auth != wantAuth {
				t.Fatalf("Authorization header = %q, want %q", got.auth, wantAuth)
			}
			if tc.wantBody != "" && got.body != tc.wantBody {
				t.Fatalf("request body = %q, want %q", got.body, tc.wantBody)
			}
		})
	}
}
