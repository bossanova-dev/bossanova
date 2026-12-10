package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/contract/plugin/workdirs"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func writeWorkDirRollout(t *testing.T, root string, shardDate time.Time, id, payload string, metaTime, modTime time.Time) {
	t.Helper()
	path := shardRolloutPathAt(root, shardDate, id)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	line := "not json\n"
	if payload != "" {
		line = fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":%s}`+"\n", metaTime.UTC().Format(time.RFC3339Nano), payload)
	}
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatalf("write rollout: %v", err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
}

func metaPayload(id, cwd, extra string) string {
	return fmt.Sprintf(`{"id":%q,"cwd":%q,"originator":"codex_exec"%s}`, id, cwd, extra)
}

var (
	nov1 = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	dec1 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	dec2 = time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	dec5 = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
)

func seedCodexWorkDirStore(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	root := filepath.Join(codexHome, "sessions")

	writeWorkDirRollout(t, root, nov1, "11111111-1111-4111-8111-111111111111", metaPayload("a", "/src/resumed", ""), nov1, dec5)
	writeWorkDirRollout(t, root, dec1, "22222222-2222-4222-8222-222222222222", metaPayload("b", "/src/app", ""), dec1, dec1)
	writeWorkDirRollout(t, root, dec2, "33333333-3333-4333-8333-333333333333", metaPayload("c", "/src/app/", ""), dec2, dec1)
	writeWorkDirRollout(t, root, dec2, "44444444-4444-4444-8444-444444444444", metaPayload("d", "/src/subagent", `,"parent_thread_id":"a"`), dec2, dec2)
	writeWorkDirRollout(t, root, dec2, "55555555-5555-4555-8555-555555555555", "", dec2, dec2)
	writeWorkDirRollout(t, root, dec2, "66666666-6666-4666-8666-666666666666", metaPayload("f", "", ""), dec2, dec2)
	writeWorkDirRollout(t, root, dec2, "77777777-7777-4777-8777-777777777777", metaPayload("g", "/work/trees/x", ""), dec2, dec2)
	return root
}

func listCodexWorkDirs(t *testing.T, ctx context.Context, req *bossanovav1.ListRecentWorkDirsRequest) *bossanovav1.ListRecentWorkDirsResponse {
	t.Helper()
	resp, err := newServer(nil, zerolog.Nop()).ListRecentWorkDirs(ctx, req)
	if err != nil {
		t.Fatalf("ListRecentWorkDirs: %v", err)
	}
	return resp
}

func TestListRecentWorkDirsAggregatesBySessionMetaCwd_DaemonLifecycle_AC168901(t *testing.T) {
	seedCodexWorkDirStore(t)
	resp := listCodexWorkDirs(t, t.Context(), &bossanovav1.ListRecentWorkDirsRequest{ExcludedPathPrefixes: []string{"/work/trees"}})
	want := []struct {
		path     string
		at       time.Time
		sessions int32
	}{
		{"/src/resumed", dec5, 1},
		{"/src/app", dec2, 2},
	}
	got := resp.GetWorkDirs()
	if len(got) != len(want) {
		t.Fatalf("work dirs = %v, want %d entries", got, len(want))
	}
	for i, w := range want {
		if got[i].GetPath() != w.path || !got[i].GetLastUsedAt().AsTime().Equal(w.at) || got[i].GetSessionCount() != w.sessions {
			t.Errorf("work_dirs[%d] = %v, want %+v", i, got[i], w)
		}
	}
	if resp.GetIsTruncated() {
		t.Error("is_truncated = true although every rollout was read")
	}
}

func TestListRecentWorkDirsIgnoresDefaultCodexHomeWhenCodexHomeSet(t *testing.T) {
	seedCodexWorkDirStore(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	writeWorkDirRollout(t, filepath.Join(home, ".codex", "sessions"), dec5, "88888888-8888-4888-8888-888888888888", metaPayload("h", "/src/default-home", ""), dec5, dec5)
	resp := listCodexWorkDirs(t, t.Context(), &bossanovav1.ListRecentWorkDirsRequest{})
	for _, d := range resp.GetWorkDirs() {
		if d.GetPath() == "/src/default-home" {
			t.Fatalf("scan read ~/.codex although CODEX_HOME is set: %v", resp.GetWorkDirs())
		}
	}
}

func TestScanCodexWorkDirsFlagsTruncationAtFileCap(t *testing.T) {
	root := seedCodexWorkDirStore(t)
	c := workdirs.NewCollector(nil)
	if !scanCodexWorkDirs(t.Context(), root, c, 2) {
		t.Error("truncated = false although rollouts remained past the cap")
	}
	if c.Len() != 1 {
		t.Errorf("Len = %d, want 1: only the two newest rollouts (/work/trees/x and an empty cwd) fit the cap", c.Len())
	}
	if scanCodexWorkDirs(t.Context(), root, workdirs.NewCollector(nil), 7) {
		t.Error("truncated = true although the cap covered every rollout")
	}
}

func TestListRecentWorkDirsCancelledReturnsTruncated(t *testing.T) {
	seedCodexWorkDirStore(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	resp := listCodexWorkDirs(t, ctx, &bossanovav1.ListRecentWorkDirsRequest{})
	if !resp.GetIsTruncated() {
		t.Error("is_truncated = false for a scan cut short by cancellation")
	}
}
