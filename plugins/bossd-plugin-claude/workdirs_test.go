package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/contract/plugin/claudetranscript"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

var workDirsBase = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func seedClaudeTranscript(t *testing.T, home, key, name string, modTime time.Time, lines ...string) {
	t.Helper()
	dir := filepath.Join(home, ".claude", "projects", key)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(dir, name+".jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
}

func userLine(cwd string) string {
	return `{"type":"user","cwd":"` + cwd + `","message":{"role":"user","content":"hi"}}`
}

func seedClaudeWorkDirStore(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	at := func(minutes int) time.Time { return workDirsBase.Add(time.Duration(minutes) * time.Minute) }

	seedClaudeTranscript(t, home, claudetranscript.ProjectKey("/work/trees/feature"), "s1", at(60), userLine("/work/trees/feature"))
	seedClaudeTranscript(t, home, claudetranscript.ProjectKey("/src/other"), "s1", at(50), userLine("/src/other"))
	seedClaudeTranscript(t, home, "-no-cwd", "s1", at(40), `{"type":"summary","summary":"x"}`, `{"type":"user","message":{"role":"user","content":"hi"}}`)
	seedClaudeTranscript(t, home, "-moved", "s1", at(35), userLine("/work/trees/moved"))
	seedClaudeTranscript(t, home, claudetranscript.ProjectKey("/src/my_app"), "newest", at(30), `{"type":"summary","summary":"x"}`)
	seedClaudeTranscript(t, home, claudetranscript.ProjectKey("/src/my_app"), "older", at(20), `{"type":"assistant"}`, userLine("/src/my_app"))
	seedClaudeTranscript(t, home, claudetranscript.ProjectKey("/src/zzz"), "s1", at(10), userLine("/src/zzz"))
}

func listClaudeWorkDirs(t *testing.T, ctx context.Context, req *bossanovav1.ListRecentWorkDirsRequest) *bossanovav1.ListRecentWorkDirsResponse {
	t.Helper()
	srv := newServer(nil, zerolog.Nop())
	resp, err := srv.ListRecentWorkDirs(ctx, req)
	if err != nil {
		t.Fatalf("ListRecentWorkDirs: %v", err)
	}
	return resp
}

type wantDir struct {
	path     string
	at       time.Time
	sessions int32
}

func assertWorkDirs(t *testing.T, resp *bossanovav1.ListRecentWorkDirsResponse, want []wantDir) {
	t.Helper()
	got := resp.GetWorkDirs()
	if len(got) != len(want) {
		t.Fatalf("work dirs = %v, want %d entries", got, len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.GetPath() != w.path || !g.GetLastUsedAt().AsTime().Equal(w.at) || g.GetSessionCount() != w.sessions {
			t.Errorf("work_dirs[%d] = {%s %s %d}, want {%s %s %d}", i, g.GetPath(), g.GetLastUsedAt().AsTime(), g.GetSessionCount(), w.path, w.at, w.sessions)
		}
	}
}

func TestListRecentWorkDirsReadsRealCwdNewestFirst_DaemonLifecycle_AC168901(t *testing.T) {
	seedClaudeWorkDirStore(t)
	resp := listClaudeWorkDirs(t, t.Context(), &bossanovav1.ListRecentWorkDirsRequest{ExcludedPathPrefixes: []string{"/work/trees"}})
	assertWorkDirs(t, resp, []wantDir{
		{"/src/other", workDirsBase.Add(50 * time.Minute), 1},
		{"/src/my_app", workDirsBase.Add(30 * time.Minute), 2},
		{"/src/zzz", workDirsBase.Add(10 * time.Minute), 1},
	})
	if resp.GetIsTruncated() {
		t.Error("is_truncated = true although every folder was read")
	}
}

func TestListRecentWorkDirsExcludedFoldersDoNotCountTowardLimit(t *testing.T) {
	seedClaudeWorkDirStore(t)
	resp := listClaudeWorkDirs(t, t.Context(), &bossanovav1.ListRecentWorkDirsRequest{MaxCount: 2, ExcludedPathPrefixes: []string{"/work/trees"}})
	assertWorkDirs(t, resp, []wantDir{
		{"/src/other", workDirsBase.Add(50 * time.Minute), 1},
		{"/src/my_app", workDirsBase.Add(30 * time.Minute), 2},
	})
	if !resp.GetIsTruncated() {
		t.Error("is_truncated = false although /src/zzz was left unread")
	}
}

func TestListRecentWorkDirsWithoutExclusionsReportsExcludedCandidates(t *testing.T) {
	seedClaudeWorkDirStore(t)
	resp := listClaudeWorkDirs(t, t.Context(), &bossanovav1.ListRecentWorkDirsRequest{MaxCount: 2})
	assertWorkDirs(t, resp, []wantDir{
		{"/work/trees/feature", workDirsBase.Add(60 * time.Minute), 1},
		{"/src/other", workDirsBase.Add(50 * time.Minute), 1},
	})
}

func TestListRecentWorkDirsMissingStoreIsEmpty(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	resp := listClaudeWorkDirs(t, t.Context(), &bossanovav1.ListRecentWorkDirsRequest{})
	if len(resp.GetWorkDirs()) != 0 || resp.GetIsTruncated() {
		t.Errorf("resp = %v, want an empty, complete answer", resp)
	}
}

func TestListRecentWorkDirsCancelledReturnsTruncated(t *testing.T) {
	seedClaudeWorkDirStore(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	resp := listClaudeWorkDirs(t, ctx, &bossanovav1.ListRecentWorkDirsRequest{})
	if !resp.GetIsTruncated() {
		t.Error("is_truncated = false for a scan cut short by cancellation")
	}
}
