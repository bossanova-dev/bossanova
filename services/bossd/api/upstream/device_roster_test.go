package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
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
