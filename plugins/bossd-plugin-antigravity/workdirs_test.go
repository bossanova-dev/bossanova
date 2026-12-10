package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func touch(t *testing.T, path string, at time.Time) {
	t.Helper()
	writeFile(t, path, "")
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func seedAgyWorkDirs(t *testing.T, home string) (dbTime, brainTime time.Time) {
	t.Helper()
	dbTime = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	brainTime = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	root := filepath.Join(home, ".gemini", "antigravity-cli")
	touch(t, filepath.Join(root, "conversations", conversationA+".db"), dbTime)
	touch(t, installTranscript(t, home, conversationB, ""), brainTime)
	installJSON(t, home, "last_conversations.json", map[string]string{
		"/src/with-db":    conversationA,
		"/src/brain-only": conversationB,
		"/src/no-files":   conversationC,
		"/src/bad-id":     "../" + conversationA,
	})
	return dbTime, brainTime
}

func TestListRecentWorkDirsReportsConversationMtimes_DaemonLifecycle_AC168901(t *testing.T) {
	s, home := newTestServer(t)
	dbTime, brainTime := seedAgyWorkDirs(t, home)
	resp, err := s.ListRecentWorkDirs(t.Context(), &bossanovav1.ListRecentWorkDirsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	got := resp.GetWorkDirs()
	if len(got) != 2 {
		t.Fatalf("work dirs = %v, want /src/with-db and /src/brain-only only", got)
	}
	for i, want := range []struct {
		path string
		at   time.Time
	}{{"/src/with-db", dbTime}, {"/src/brain-only", brainTime}} {
		if got[i].GetPath() != want.path || !got[i].GetLastUsedAt().AsTime().Equal(want.at) || got[i].GetSessionCount() != 0 {
			t.Errorf("work_dirs[%d] = %v, want %s at %s with session_count 0", i, got[i], want.path, want.at)
		}
	}
	if resp.GetIsTruncated() {
		t.Error("is_truncated = true for a complete scan")
	}
}

func TestListRecentWorkDirsMissingStoreIsEmpty(t *testing.T) {
	s, _ := newTestServer(t)
	resp, err := s.ListRecentWorkDirs(t.Context(), &bossanovav1.ListRecentWorkDirsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.GetWorkDirs()) != 0 || resp.GetIsTruncated() {
		t.Errorf("resp = %v, want an empty, complete answer", resp)
	}
}

func TestListRecentWorkDirsCancelledReturnsTruncated(t *testing.T) {
	s, home := newTestServer(t)
	seedAgyWorkDirs(t, home)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	resp, err := s.ListRecentWorkDirs(ctx, &bossanovav1.ListRecentWorkDirsRequest{})
	if err != nil {
		t.Fatalf("cancelled scan returned an error: %v", err)
	}
	if !resp.GetIsTruncated() {
		t.Error("is_truncated = false for a scan cut short by cancellation")
	}
}
