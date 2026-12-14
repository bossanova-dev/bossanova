package deviceroster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"sync/atomic"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossd/internal/streamseal"
	"github.com/rs/zerolog"
)

type viewerStatementCountingRemote struct {
	*rosterRelay
	lists atomic.Int32
}

func (r *viewerStatementCountingRemote) List(ctx context.Context, since uint64) ([]core.Record, *core.Head, error) {
	r.lists.Add(1)
	return r.rosterRelay.List(ctx, since)
}

func TestSignViewerStatement_TerminalEncryption_AC296801(t *testing.T) {
	ctx := t.Context()
	relay := &viewerStatementCountingRemote{rosterRelay: &rosterRelay{}}

	rootKey := rosterKey(11)
	rootPub := rootKey.Public().(ed25519.PublicKey)
	root := newRosterTestService(t, rootKey, relay, &rosterMemoryStore{})

	called := false
	if _, _, err := root.SignViewerStatement(ctx, func(string) ([]byte, error) {
		called = true
		return []byte("stmt"), nil
	}); !errors.Is(err, ErrNotMember) {
		t.Fatalf("unsynced service error = %v, want ErrNotMember", err)
	}
	if called {
		t.Fatal("unsynced service invoked builder")
	}

	if err := root.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	listsAfterSync := relay.lists.Load()

	var gotDeviceID string
	wantStatement := []byte("viewer-command-statement-payload")
	stmt, sig, err := root.SignViewerStatement(ctx, func(deviceID string) ([]byte, error) {
		gotDeviceID = deviceID
		return wantStatement, nil
	})
	if err != nil {
		t.Fatalf("active member sign: %v", err)
	}
	if gotDeviceID != root.id {
		t.Fatalf("deviceID = %q, want %q", gotDeviceID, root.id)
	}
	if !bytes.Equal(stmt, wantStatement) {
		t.Fatalf("statement = %q, want %q", stmt, wantStatement)
	}
	if !ed25519.Verify(rootPub, streamseal.ViewerCommandSigningInput(stmt), sig) {
		t.Fatal("signature did not verify under viewer command signing input")
	}
	if ed25519.Verify(rootPub, stmt, sig) {
		t.Fatal("signature verified without viewer command domain prefix")
	}
	if relay.lists.Load() != listsAfterSync {
		t.Fatalf("SignViewerStatement synced remote: lists went from %d to %d", listsAfterSync, relay.lists.Load())
	}

	wantErr := errors.New("marshal failed")
	if gotStmt, gotSig, err := root.SignViewerStatement(ctx, func(string) ([]byte, error) {
		return nil, wantErr
	}); !errors.Is(err, wantErr) || gotStmt != nil || gotSig != nil {
		t.Fatalf("builder error: stmt=%v sig=%v err=%v", gotStmt, gotSig, err)
	}

	other := newRosterTestService(t, rosterKey(12), relay, &rosterMemoryStore{})
	if err := other.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	called = false
	if _, _, err := other.SignViewerStatement(ctx, func(string) ([]byte, error) {
		called = true
		return wantStatement, nil
	}); !errors.Is(err, ErrNotMember) {
		t.Fatalf("non-member error = %v, want ErrNotMember", err)
	}
	if called {
		t.Fatal("non-member invoked builder")
	}

	scope := Scope{UserID: "user-a", AccountScope: "acct-a"}
	scoped, err := New(Config{
		ResolveScope: func() Scope { return scope },
		DaemonID:     "daemon-scoped",
		IdentityKey:  rosterKey(13),
		Remote:       &rosterRelay{},
		Store:        &rosterMemoryStore{},
		Logger:       zerolog.Nop(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := scoped.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	scope = Scope{UserID: "user-b", AccountScope: "acct-b"}
	if _, _, err := scoped.SignViewerStatement(ctx, func(string) ([]byte, error) {
		return wantStatement, nil
	}); !errors.Is(err, ErrNotMember) {
		t.Fatalf("wrong-scope error = %v, want ErrNotMember", err)
	}
}
