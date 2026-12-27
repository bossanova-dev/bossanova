package chatupload

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

func heldFixture(t *testing.T, held func() ([]string, error)) (*Manager, *time.Time) {
	t.Helper()
	now := time.Now()
	m, err := NewManager(t.TempDir(), nil, WithClock(func() time.Time { return now }), WithHeldFiles(held))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return m, &now
}

func TestSweepKeepsAHeldRepliesFilesUntilItIsDelivered_Chat_AC534606(t *testing.T) {
	var held []string
	var listErr error
	m, now := heldFixture(t, func() ([]string, error) { return held, listErr })
	finishDeferred(t, m, "attach-1", "up-1", "chat-1", []byte("held"))
	finishDeferred(t, m, "attach-2", "up-2", "chat-1", []byte("stray"))
	files, err := m.AttachmentsToHold("chat-1", "alice", []string{"up-1"})
	if err != nil {
		t.Fatalf("AttachmentsToHold: %v", err)
	}
	if len(files) != 1 || files[0].UploadID != "up-1" || files[0].Name != "shot.png" {
		t.Fatalf("files = %+v; want up-1 under the name it was uploaded with", files)
	}
	held = []string{files[0].Path}

	*now = now.Add(3 * DefaultStaleTTL)
	listErr = errors.New("database locked")
	if removed := m.Sweep(); removed != 0 {
		t.Fatalf("removed %d files without knowing which are held", removed)
	}
	listErr = nil
	if removed := m.Sweep(); removed != 1 {
		t.Fatalf("removed %d files; want only the stray one", removed)
	}
	if err := m.RefreshHeld(files); err != nil {
		t.Fatalf("held file is gone: %v", err)
	}

	// Delivered: the row is gone, but the agent still has a full TTL to read it.
	held = nil
	*now = now.Add(DefaultStaleTTL)
	if removed := m.Sweep(); removed != 0 {
		t.Fatal("a file delivered within the TTL was removed")
	}
	*now = now.Add(time.Minute)
	if removed := m.Sweep(); removed != 1 {
		t.Fatalf("removed %d files; want the delivered one once its TTL passed", removed)
	}
	if m.RefreshHeld(files) == nil {
		t.Fatal("RefreshHeld accepted a file that is gone")
	}
}

func TestRestoreHeldMakesAWithdrawnRepliesFilesSendableAgain_Chat_AC534606(t *testing.T) {
	m, _ := heldFixture(t, nil)
	finishDeferred(t, m, "attach-1", "up-1", "chat-1", []byte("one"))
	finishDeferred(t, m, "attach-2", "up-2", "chat-1", []byte("two"))
	files, err := m.AttachmentsToHold("chat-1", "alice", []string{"up-1", "up-2"})
	if err != nil {
		t.Fatalf("AttachmentsToHold: %v", err)
	}
	if _, err := m.AttachmentsToHold("chat-1", "alice", []string{"up-1"}); err == nil {
		t.Fatal("a second reply took a file that is held already")
	}
	if err := os.Remove(files[1].Path); err != nil {
		t.Fatal(err)
	}

	restored := m.RestoreHeld("chat-1", "alice", files)
	if len(restored) != 1 || restored[0] != (domain.HeldAttachment{UploadID: "up-1", Name: "shot.png", Path: files[0].Path}) {
		t.Fatalf("restored = %+v; want only the file still on disk", restored)
	}
	if paths, err := m.Attachments("chat-1", "alice", []string{"up-1"}); err != nil || len(paths) != 1 || paths[0] != files[0].Path {
		t.Fatalf("Attachments after a withdrawal = %v, %v; want the same file", paths, err)
	}
	if _, err := m.Attachments("chat-1", "bob", []string{"up-1"}); err == nil {
		t.Fatal("a withdrawn file became another user's")
	}
}
