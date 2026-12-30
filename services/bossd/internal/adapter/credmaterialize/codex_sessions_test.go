package credmaterialize

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMaterializeCodexSharesConversationsCodexMadeInTheAccountHome_Accounts_AC567501(t *testing.T) {
	baseHome := t.TempDir()
	m := newTestMaterializerWithCodexHome(t, &fakeStore{blob: codexBlob(t, fakeAccess, fakeID, fakeRefresh)}, baseHome)
	res, _, err := m.MaterializeCodex(context.Background(), "acct-1")
	if err != nil {
		t.Fatalf("MaterializeCodex: %v", err)
	}
	own := filepath.Join(res.HomeDir, "sessions")
	base, err := filepath.EvalSymlinks(filepath.Join(baseHome, "sessions"))
	if err != nil {
		t.Fatalf("a first launch made no shared sessions directory: %v", err)
	}
	if got, err := filepath.EvalSymlinks(own); err != nil || got != base {
		t.Fatalf("account sessions = %q, %v; want a link to %q", got, err, base)
	}

	// An account used before the base home had any keeps a directory of its own,
	// and a database whose companions were linked to another one.
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(own); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join("2026", "12", "30", "rollout-mine.jsonl")
	shared := filepath.Join("2026", "12", "30", "rollout-shared.jsonl")
	write(filepath.Join(own, mine), "mine")
	write(filepath.Join(base, shared), "shared")
	write(filepath.Join(res.HomeDir, "thread_history_1.sqlite"), "own database")
	write(filepath.Join(baseHome, "thread_history_1.sqlite-wal"), "another database's")
	wal := filepath.Join(res.HomeDir, "thread_history_1.sqlite-wal")
	if err := os.Symlink(filepath.Join(filepath.Dir(base), "thread_history_1.sqlite-wal"), wal); err != nil {
		t.Fatal(err)
	}
	// SQLite deletes a companion when it closes the database, leaving its link
	// dangling.
	shm := filepath.Join(res.HomeDir, "thread_history_1.sqlite-shm")
	if err := os.Symlink(filepath.Join(filepath.Dir(base), "thread_history_1.sqlite-shm"), shm); err != nil {
		t.Fatal(err)
	}

	if _, _, err := m.MaterializeCodex(context.Background(), "acct-1"); err != nil {
		t.Fatalf("second MaterializeCodex: %v", err)
	}
	if got, err := filepath.EvalSymlinks(own); err != nil || got != base {
		t.Fatalf("account sessions = %q, %v; want a link to %q", got, err, base)
	}
	for path, want := range map[string]string{mine: "mine", shared: "shared"} {
		if got, err := os.ReadFile(filepath.Join(base, path)); err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v; want %q", path, got, err, want)
		}
	}
	for _, link := range []string{wal, shm} {
		if _, err := os.Lstat(link); !os.IsNotExist(err) {
			t.Fatalf("the link to another database's companion %s is still there: %v", link, err)
		}
	}
}

func TestShareCodexSessionsNeverReplacesAConversation(t *testing.T) {
	account, base := t.TempDir(), t.TempDir()
	for home, body := range map[string]string{account: "account", base: "base"} {
		if err := os.MkdirAll(filepath.Join(home, "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "sessions", "rollout-a.jsonl"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := shareCodexSessions(account, filepath.Join(base, "sessions")); err == nil {
		t.Fatal("want an error for a conversation both homes hold")
	}
	for home, want := range map[string]string{account: "account", base: "base"} {
		if got, err := os.ReadFile(filepath.Join(home, "sessions", "rollout-a.jsonl")); err != nil || string(got) != want {
			t.Fatalf("conversation in %s home = %q, %v", want, got, err)
		}
	}
}

// With shared sessions that are not safe to link, a moved conversation would be
// out of the account's reach.
func TestMaterializeCodexKeepsConversationsItCannotShare_Accounts_AC567501(t *testing.T) {
	baseHome, elsewhere := t.TempDir(), t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(baseHome, "sessions")); err != nil {
		t.Fatal(err)
	}
	m := newTestMaterializerWithCodexHome(t, &fakeStore{blob: codexBlob(t, fakeAccess, fakeID, fakeRefresh)}, baseHome)
	res, _, err := m.MaterializeCodex(context.Background(), "acct-1")
	if err != nil {
		t.Fatalf("MaterializeCodex: %v", err)
	}
	mine := filepath.Join(res.HomeDir, "sessions", "rollout-mine.jsonl")
	if err := os.MkdirAll(filepath.Dir(mine), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.MaterializeCodex(context.Background(), "acct-1"); err != nil {
		t.Fatalf("second MaterializeCodex: %v", err)
	}
	if got, err := os.ReadFile(mine); err != nil || string(got) != "mine" {
		t.Fatalf("the account's conversation = %q, %v; want it left alone", got, err)
	}
	if moved, err := os.ReadDir(elsewhere); err != nil || len(moved) != 0 {
		t.Fatalf("outside the base home = %v, %v; want nothing", moved, err)
	}
}
