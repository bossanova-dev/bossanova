package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net/http/httptest"
	"sync"
	"testing"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"github.com/rs/zerolog"
)

type terminalRosterStore struct{ snapshot domain.DeviceRosterSnapshot }

func (s *terminalRosterStore) Get(context.Context) (domain.DeviceRosterSnapshot, error) {
	return s.snapshot, nil
}
func (s *terminalRosterStore) Set(_ context.Context, v domain.DeviceRosterSnapshot) error {
	s.snapshot = v
	return nil
}

type terminalRosterCloud struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	mu          sync.Mutex
	records     []core.Record
	alter       bool
	badMetadata bool
}

func (s *terminalRosterCloud) ListDaemonDeviceRoster(_ context.Context, req *connect.Request[pb.ListDaemonDeviceRosterRequest]) (*connect.Response[pb.ListDaemonDeviceRosterResponse], error) {
	if req.Header().Get("Authorization") != "Bearer roster-token" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("token missing"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := &pb.ListDaemonDeviceRosterResponse{}
	for i, record := range s.records {
		if uint64(i) < req.Msg.SinceSeq {
			continue
		}
		hash := core.EntryHash(record.Entry)
		signature := append([]byte(nil), record.Signature...)
		if s.alter {
			signature[0] ^= 1
		}
		out.Entries = append(out.Entries, &pb.DeviceRosterEntry{Seq: uint64(i), Entry: record.Entry, Signature: signature, EntryHash: hash[:]})
	}
	if len(s.records) > 0 {
		hash := core.EntryHash(s.records[len(s.records)-1].Entry)
		out.Head = &pb.DeviceRosterHead{Seq: uint64(len(s.records) - 1), EntryHash: hash[:]}
	}
	if s.badMetadata && len(out.Entries) > 0 {
		out.Entries[0].Seq++
	}
	return connect.NewResponse(out), nil
}

func (s *terminalRosterCloud) AppendDaemonDeviceRosterEntry(_ context.Context, req *connect.Request[pb.AppendDaemonDeviceRosterEntryRequest]) (*connect.Response[pb.AppendDaemonDeviceRosterEntryResponse], error) {
	if req.Header().Get("Authorization") != "Bearer roster-token" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("token missing"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var head *core.Head
	if len(s.records) > 0 {
		head = &core.Head{Seq: uint64(len(s.records) - 1), Hash: core.EntryHash(s.records[len(s.records)-1].Entry)}
		if !bytes.Equal(head.Hash[:], req.Msg.ExpectedPrevHash) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("stale head"))
		}
	}
	record := core.Record{Entry: req.Msg.Entry, Signature: req.Msg.Signature}
	if _, _, err := core.CheckNext("user", head, record); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	s.records = append(s.records, record)
	return connect.NewResponse(&pb.AppendDaemonDeviceRosterEntryResponse{}), nil
}

func terminalRosterFixture(t *testing.T) (*terminalRosterCloud, *DeviceRosterRemote) {
	t.Helper()
	cloud := &terminalRosterCloud{}
	_, handler := bossanovav1connect.NewOrchestratorServiceHandler(cloud)
	http := httptest.NewServer(handler)
	t.Cleanup(http.Close)
	return cloud, &DeviceRosterRemote{Client: bossanovav1connect.NewOrchestratorServiceClient(http.Client(), http.URL), Token: func() string { return "roster-token" }}
}

func terminalRosterService(t *testing.T, remote *DeviceRosterRemote, seed byte, carried ...core.Device) *deviceroster.Service {
	t.Helper()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, 32))
	s, err := deviceroster.New(deviceroster.Config{UserScope: "user", DaemonID: "daemon", IdentityKey: key, Remote: remote, Store: &terminalRosterStore{}, Logger: zerolog.Nop(), CarryOver: func(context.Context) ([]core.Device, error) { return carried, nil }})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func terminalRosterBrowser(t *testing.T) (core.Device, *ecdh.PrivateKey) {
	t.Helper()
	sealing, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signing := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32))
	public := signing.Public().(ed25519.PublicKey)
	id, err := core.DeviceID(public)
	if err != nil {
		t.Fatal(err)
	}
	return core.Device{ID: id, Kind: core.DeviceKindBrowser, CloudID: "registry-browser", SigningPub: public, SealingPub: sealing.PublicKey().Bytes()}, sealing
}

func TestRosterSealedAttachesAcrossDaemons_DeviceRoster_AC284701_AC284702__TerminalEncryption_AC285201(t *testing.T) {
	for _, mode := range []string{"sign add", "carry over signed", "carry over legacy"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			_, remote := terminalRosterFixture(t)
			browser, key := terminalRosterBrowser(t)
			if mode == "carry over legacy" {
				browser.SigningPub = nil
				browser.ID, _ = core.LegacyDeviceID(browser.SealingPub)
			}
			var carried []core.Device
			if mode != "sign add" {
				carried = []core.Device{browser}
			}
			root := terminalRosterService(t, remote, 1, carried...)
			peer := terminalRosterService(t, remote, 2)
			if err := root.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			if mode == "sign add" {
				if err := root.SignAdd(ctx, browser); err != nil {
					t.Fatal(err)
				}
			}
			if err := peer.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			var outputs []chan *pb.TerminalServerMessage
			for i, s := range []*deviceroster.Service{root, peer} {
				h := newTestHarness(t)
				identity := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{byte(i + 1)}, 32))
				h.client.sealing = TerminalSealingConfig{DaemonID: "daemon", IdentityKey: identity, Approvals: s}
				out := make(chan *pb.TerminalServerMessage, 16)
				outputs = append(outputs, out)
				id := []string{browser.ID, browser.CloudID}[i]
				h.client.handleAttach(ctx, &pb.TerminalAttachCommand{AttachId: "roster", ChatId: "claude-1", ViewerDeviceId: id}, out)
				defer h.client.closeAllAttaches()
				box := (<-out).GetSealedKey()
				if box == nil {
					t.Fatal("roster attach refused")
				}
				if _, err := streamseal.OpenAttachKey(key, identity.Public().(ed25519.PublicKey), streamseal.AttachContext{DaemonID: "daemon", ViewerDeviceID: id, AttachID: "roster", ChatID: "claude-1"}, streamseal.SealedAttachKey{Box: box.Box, Signature: box.Signature}); err != nil {
					t.Fatal(err)
				}
				h.client.handleAttach(ctx, &pb.TerminalAttachCommand{AttachId: "unknown", ChatId: "claude-1", ViewerDeviceId: "unknown"}, out)
				if exit := (<-out).GetExited(); exit == nil || exit.Reason != viewerNotApproved {
					t.Fatalf("unknown device accepted: %v", exit)
				}
			}
			if err := root.SignRevoke(ctx, browser.ID); err != nil {
				t.Fatal(err)
			}
			if err := peer.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			for _, out := range outputs {
				if exit := (<-out).GetExited(); exit == nil || exit.Reason != viewerNotApproved {
					t.Fatalf("live attach not revoked: %v", exit)
				}
			}

		})
	}
}

func TestRosterRemoteRejectsMetadataAndForgedChain_DeviceRoster_AC284703(t *testing.T) {
	ctx := context.Background()
	cloud, remote := terminalRosterFixture(t)
	root := terminalRosterService(t, remote, 1)
	if err := root.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	browser, _ := terminalRosterBrowser(t)
	if err := root.SignAdd(ctx, browser); err != nil {
		t.Fatal(err)
	}
	for _, metadata := range []bool{false, true} {
		cloud.mu.Lock()
		cloud.alter = !metadata
		cloud.badMetadata = metadata
		cloud.mu.Unlock()
		victim := terminalRosterService(t, remote, 3)
		if err := victim.Sync(ctx); err == nil {
			t.Fatal("forged chain accepted")
		}
		if _, err := victim.Get(ctx, browser.ID); err == nil {
			t.Fatal("forged chain approved browser")
		}
	}
}

func TestRosterJoinNotificationRecordsOnlyPendingID(t *testing.T) {
	_, remote := terminalRosterFixture(t)
	s := terminalRosterService(t, remote, 1)
	c := newDispatcherClient(nil, nil, nil)
	c.deviceRoster = s
	cmd := &pb.OrchestratorCommand{CommandId: "join-hint", Cmd: &pb.OrchestratorCommand_DeviceJoinRequested{DeviceJoinRequested: &pb.DeviceJoinRequestedCommand{JoinRequestId: "pending-join"}}}
	if result := c.dispatchCommand(context.Background(), cmd, nil).GetResult(); !result.GetOk() {
		t.Fatalf("join notification: %v", result)
	}
	if ids := s.PendingJoinRequests(); len(ids) != 1 || ids[0] != "pending-join" {
		t.Fatalf("pending joins: %v", ids)
	}
	if s.Status().State != deviceroster.Unverified {
		t.Fatal("notification authored roster trust")
	}
}

func frameDeviceRosterEntry(fields ...[]byte) []byte {
	buf := append([]byte(nil), core.DomainEntry...)
	for _, f := range fields {
		buf = binary.BigEndian.AppendUint32(buf, uint32(len(f)))
		buf = append(buf, f...)
	}
	return buf
}

func TestDeviceRosterRemoteListDefersUnknownEntryKindToVerify(t *testing.T) {
	ctx := context.Background()
	cloud, remote := terminalRosterFixture(t)
	rootKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32))
	rootID, err := core.DeviceID(rootKey.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	root := terminalRosterService(t, remote, 1)
	if err := root.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	genesis := cloud.records[0]
	genesisHash := core.EntryHash(genesis.Entry)

	buildUnknown := func(seq uint64, prev []byte) []byte {
		var seqBuf, createdBuf [8]byte
		binary.BigEndian.PutUint64(seqBuf[:], seq)
		binary.BigEndian.PutUint64(createdBuf[:], 1700000010+seq)
		return frameDeviceRosterEntry(
			[]byte{core.EntryVersion},
			[]byte("user"),
			seqBuf[:],
			prev,
			[]byte("future_kind"),
			[]byte(rootID),
			nil, nil, nil, nil, nil, nil,
			createdBuf[:],
			[]byte(rootID),
		)
	}

	unknown1Raw := buildUnknown(1, genesisHash[:])
	forgedRec := core.Record{Entry: unknown1Raw, Signature: make([]byte, ed25519.SignatureSize)}
	signedRec := core.Record{Entry: unknown1Raw, Signature: ed25519.Sign(rootKey, unknown1Raw)}

	t.Run("list_returns_unknown_kind_and_forged_sync_fails_signature_not_upgrade", func(t *testing.T) {
		cloud.mu.Lock()
		cloud.records = []core.Record{genesis, forgedRec}
		cloud.mu.Unlock()

		listing, err := remote.List(ctx, 0)
		records, head := listing.Records, listing.Head
		if err != nil {
			t.Fatalf("List(forged unknown kind) err = %v, want nil (deferred to Verify)", err)
		}
		if len(records) != 2 || head == nil || head.Seq != 1 {
			t.Fatalf("List returned %d records, head=%+v, want 2 records at seq 1", len(records), head)
		}

		// Member roster wire decoder also defers unknown kind to Verify.
		h0 := core.EntryHash(genesis.Entry)
		h1 := core.EntryHash(forgedRec.Entry)
		snap, err := decodeMemberRoster(&pb.OrganizationMemberRoster{
			UserId: "user",
			Head:   &pb.DeviceRosterHead{Seq: 1, EntryHash: h1[:]},
			Entries: []*pb.DeviceRosterEntry{
				{Seq: 0, Entry: genesis.Entry, Signature: genesis.Signature, EntryHash: h0[:]},
				{Seq: 1, Entry: forgedRec.Entry, Signature: forgedRec.Signature, EntryHash: h1[:]},
			},
		})
		if err != nil || len(snap.Entries) != 2 {
			t.Fatalf("decodeMemberRoster(forged unknown kind) = (%d entries, %v), want 2 entries and nil err", len(snap.Entries), err)
		}

		victim := terminalRosterService(t, remote, 2)
		err = victim.Sync(ctx)
		if !errors.Is(err, core.ErrBadSignature) || errors.Is(err, core.ErrUnknownEntryKind) {
			t.Fatalf("Sync(forged unknown kind) err = %v, want ErrBadSignature (not ErrUnknownEntryKind)", err)
		}
	})

	t.Run("forged_unknown_kind_at_genesis_fails_invalid_genesis_not_upgrade", func(t *testing.T) {
		unknown0Raw := buildUnknown(0, nil)
		forgedGenesis := core.Record{Entry: unknown0Raw, Signature: ed25519.Sign(rootKey, unknown0Raw)}
		cloud.mu.Lock()
		cloud.records = []core.Record{forgedGenesis}
		cloud.mu.Unlock()

		victim := terminalRosterService(t, remote, 3)
		err := victim.Sync(ctx)
		if !errors.Is(err, core.ErrInvalidGenesis) || errors.Is(err, core.ErrUnknownEntryKind) {
			t.Fatalf("Sync(unknown kind at seq 0) err = %v, want ErrInvalidGenesis (not ErrUnknownEntryKind)", err)
		}
	})

	t.Run("validly_signed_unknown_kind_fails_with_upgrade_sentinel", func(t *testing.T) {
		cloud.mu.Lock()
		cloud.records = []core.Record{genesis, signedRec}
		cloud.mu.Unlock()

		victim := terminalRosterService(t, remote, 4)
		err := victim.Sync(ctx)
		if !errors.Is(err, core.ErrUnknownEntryKind) {
			t.Fatalf("Sync(signed unknown kind) err = %v, want ErrUnknownEntryKind", err)
		}
	})
}
