package server

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/contentkeys"
)

type leaseKeyRoster struct{ snapshot contentkeys.Snapshot }

func (r leaseKeyRoster) Snapshot(context.Context) (contentkeys.Snapshot, error) {
	return r.snapshot, nil
}

type leaseKeyRemote struct {
	wraps  []contentkey.WrappedKey
	latest uint32
}

func (r *leaseKeyRemote) List(_ context.Context, scope contentkeys.Scope, device string) ([]contentkey.WrappedKey, error) {
	var out []contentkey.WrappedKey
	for _, wrap := range r.wraps {
		if wrap.Ref.ScopeID == scope.ID && wrap.Ref.ScopeKind == scope.Kind && wrap.RecipientDeviceID == device {
			out = append(out, wrap)
		}
	}
	return out, nil
}

func (*leaseKeyRemote) Publish(context.Context, []contentkey.WrappedKey) error {
	return errors.New("reader cannot publish keys")
}

func (r *leaseKeyRemote) Rotation(context.Context, string) (contentkeys.Rotation, error) {
	return contentkeys.Rotation{Latest: r.latest}, nil
}

func TestLeaseKeyIsKeyedHash(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scope contentkeys.Scope
	}{
		{"organization", contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: "org"}},
		{"personal", contentkeys.Scope{Kind: contentkey.ScopeUser, ID: "user"}},
	} {
		t.Run(tc.name, func(t *testing.T) { testLeaseKeyIsKeyedHash(t, tc.scope) })
	}
}

func testLeaseKeyIsKeyedHash(t *testing.T, scope contentkeys.Scope) {
	t.Helper()
	_, signing, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sealing, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	roster := leaseKeyRoster{contentkeys.Snapshot{
		Identity: contentkeys.Identity{DeviceID: "device", Account: "account", SigningKey: signing, SealingKey: sealing},
		Scopes:   []contentkeys.ScopeRoster{{Scope: scope, Devices: []contentkeys.Device{{ID: "device", SigningKey: signing.Public().(ed25519.PublicKey), SealingKey: sealing.PublicKey().Bytes(), CanWrap: true}}}},
	}}
	remote := &leaseKeyRemote{}
	manager := contentkeys.New(contentkeys.Config{Roster: roster, Remote: remote})
	addVersion := func(version uint32) {
		t.Helper()
		key := make([]byte, contentkey.KeySize)
		for i := range key {
			key[i] = byte(i) + byte(version-1)
		}
		wrap, err := contentkey.Wrap(key, contentkey.KeyRef{ScopeKind: scope.Kind, ScopeID: scope.ID, Version: version}, "device", sealing.PublicKey().Bytes(), "device", signing)
		if err != nil {
			t.Fatal(err)
		}
		remote.wraps = append(remote.wraps, wrap)
		remote.latest = version
		if err := manager.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	const digest = "c3b130b5caa4eaedde9574c1023caacbad45df5d4cfd9cbc9ce3755431883aaf"
	want := "linear:ISSUE-1"
	seen := 0
	upstream := trackerLeaseUpstreamFake{
		acquire: func(_ context.Context, req *connect.Request[pb.AcquireTrackerIssueLeaseRequest]) (*connect.Response[pb.AcquireTrackerIssueLeaseResponse], error) {
			seen++
			if req.Msg.IssueKey != want {
				t.Fatalf("upstream acquire key = %q; want %q", req.Msg.IssueKey, want)
			}
			return connect.NewResponse(&pb.AcquireTrackerIssueLeaseResponse{IsAcquired: true}), nil
		},
		release: func(_ context.Context, req *connect.Request[pb.ReleaseTrackerIssueLeaseRequest]) (*connect.Response[pb.ReleaseTrackerIssueLeaseResponse], error) {
			seen++
			if req.Msg.IssueKey != want {
				t.Fatalf("upstream release key = %q; want %q", req.Msg.IssueKey, want)
			}
			return connect.NewResponse(&pb.ReleaseTrackerIssueLeaseResponse{IsReleased: true}), nil
		},
	}
	reporter := &stubAuthStateReporter{}
	resolveErr := error(nil)
	selectedRef := contentkey.KeyRef{ScopeKind: scope.Kind, ScopeID: scope.ID, Version: 1}
	s := New(Config{AuthStateReporter: reporter, TrackerIssueLeaseUpstream: upstream, TrackerIssueLeaseKeys: manager, TrackerIssueLeaseKeyScope: func(_ context.Context, origin string) (contentkey.KeyRef, error) {
		if origin != "https://github.com/example/repo" {
			t.Fatalf("resolver origin = %q", origin)
		}
		return selectedRef, resolveErr
	}})
	request := trackerLeaseRequest(strings.Repeat("a", 32))
	exercise := func(t *testing.T) {
		t.Helper()
		if _, err := s.AcquireTrackerIssueLease(t.Context(), connect.NewRequest(request)); err != nil {
			t.Fatal(err)
		}
		release := trackerLeaseRelease(request)
		if _, err := s.ReleaseTrackerIssueLease(t.Context(), connect.NewRequest(release)); err != nil {
			t.Fatal(err)
		}
		if request.IssueKey != "linear:ISSUE-1" || release.IssueKey != "linear:ISSUE-1" {
			t.Fatal("caller plaintext request mutated")
		}
	}
	t.Run("legacy without org key", func(t *testing.T) { exercise(t) })
	addVersion(1)
	want = digest
	t.Run("version one", func(t *testing.T) { exercise(t) })
	addVersion(2)
	if _, ref, ok := manager.SealingKey(roster.snapshot.Scopes[0].Scope); !ok || ref.Version != 2 {
		t.Fatalf("rotation did not advance sealing key: %v %v", ref, ok)
	}
	t.Run("stable after rotation", func(t *testing.T) { exercise(t) })
	selectedRef.Version = 2
	t.Run("scope resolver cannot select a later version", func(t *testing.T) { exercise(t) })
	manager.Invalidate()
	t.Run("stable while rotation refresh pending", func(t *testing.T) { exercise(t) })
	previousRef := selectedRef
	selectedRef = contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "another-personal-owner", Version: 1}
	want = request.IssueKey
	t.Run("unrelated available key cannot replace missing selected owner key", func(t *testing.T) { exercise(t) })
	selectedRef = previousRef
	want = digest
	resolveErr = errors.New("organization lookup failed")
	t.Run("resolver failure never forwards plaintext", func(t *testing.T) {
		before := seen
		if _, err := s.AcquireTrackerIssueLease(t.Context(), connect.NewRequest(request)); err == nil {
			t.Fatal("acquire accepted unresolved organization")
		}
		if _, err := s.ReleaseTrackerIssueLease(t.Context(), connect.NewRequest(trackerLeaseRelease(request))); err == nil {
			t.Fatal("release accepted unresolved organization")
		}
		if seen != before {
			t.Fatal("unresolved lease forwarded")
		}
	})
	resolveErr = nil
	reporter.state.NeedsLogin = true
	t.Run("local cache uses plaintext", func(t *testing.T) {
		if _, err := s.AcquireTrackerIssueLease(t.Context(), connect.NewRequest(request)); err != nil {
			t.Fatal(err)
		}
		if _, ok := s.trackerIssueLeases.entries[trackerIssueLeaseKey{request.IssueKey, request.Purpose}]; !ok {
			t.Fatal("local cache did not retain plaintext key")
		}
		reporter.state.NeedsLogin = false
		if _, err := s.ReleaseTrackerIssueLease(t.Context(), connect.NewRequest(trackerLeaseRelease(request))); err != nil {
			t.Fatal(err)
		}
		if len(s.trackerIssueLeases.entries) != 0 {
			t.Fatal("signed-in release did not clear plaintext local cache")
		}
	})
}
