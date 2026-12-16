package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/proofseal"
	"github.com/recurser/bossd/internal/streamseal"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"
)

type proofKeySessionStub map[string]*models.Session

func (s proofKeySessionStub) Get(_ context.Context, id string) (*models.Session, error) {
	if sess, ok := s[id]; ok {
		return sess, nil
	}
	return nil, domain.ErrNotFound
}

type proofKeyLinkStub []domain.ProofPageLink

func (s proofKeyLinkStub) GetByHead(_ context.Context, repoID string, prNumber int, headSHA string) (domain.ProofPageLink, error) {
	for _, link := range s {
		if link.RepoID == repoID && link.PRNumber == prNumber && link.HeadSHA == headSHA {
			return link, nil
		}
	}
	return domain.ProofPageLink{}, domain.ErrNotFound
}

type proofKeyViewer struct {
	id      string
	box     *ecdh.PrivateKey
	signing ed25519.PrivateKey
}

func newProofKeyViewer(t *testing.T, id string, seed byte) proofKeyViewer {
	t.Helper()
	box, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, signing := viewerCommandTestKeyPair(seed)
	return proofKeyViewer{id, box, signing}
}

type proofKeyFixture struct {
	now      time.Time
	pageKey  []byte
	identity ed25519.PrivateKey
	viewer   proofKeyViewer
	client   *StreamClient
}

const (
	proofKeyDaemon  = "daemon-1"
	proofKeySession = "session-1"
	proofKeyHead    = "1111111111111111111111111111111111111111"
)

func newProofKeyFixture(t *testing.T, mode config.CloudControlMode, approved ...proofKeyViewer) *proofKeyFixture {
	t.Helper()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	_, identity, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pageKey := bytes.Repeat([]byte{0xfb, 0xff}, 16)
	approvals := &viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{}}
	for _, v := range approved {
		approvals.approvals[v.id] = &domain.ViewerDeviceApproval{
			ViewerDeviceID: v.id, PublicKey: v.box.PublicKey().Bytes(), SigningPublicKey: v.signing.Public().(ed25519.PublicKey),
		}
	}
	pr := 12
	client := NewStreamClient(StreamClientConfig{
		CloudControl:   fixedCloudControl(mode),
		TargetObjects:  dispatcherTargetFixture{},
		ViewerCommands: NewViewerCommandVerifier(approvals, newViewerCommandNonceStub(), proofKeyDaemon, clocktest.New(now)),
		ProofPageKeys: ProofPageKeyConfig{
			IdentityKey: identity,
			Sessions:    proofKeySessionStub{proofKeySession: {ID: proofKeySession, RepoID: "repo-1", PRNumber: &pr}},
			Links: proofKeyLinkStub{{
				RepoID: "repo-1", PRNumber: 12, HeadSHA: proofKeyHead,
				PageURL: "https://review.example/review/acme/web/12?head=" + proofKeyHead + "#k=" + proofseal.FragmentKey(pageKey),
			}},
			SealingKeys: approvals,
		},
		DaemonID: proofKeyDaemon,
		Logger:   zerolog.Nop(),
	})
	f := &proofKeyFixture{now: now, pageKey: pageKey, identity: identity, client: client}
	if len(approved) > 0 {
		f.viewer = approved[0]
	}
	return f
}

func proofKeyCommand(head string) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_GetProofPageKey{GetProofPageKey: &pb.GetProofPageKeyCommand{SessionId: proofKeySession, HeadSha: head}}}
}

// signed is the command bosso relays: the browser's signed arm with a command id.
func (f *proofKeyFixture) signed(t *testing.T, signer ed25519.PrivateKey, daemonID, deviceID string, nonce []byte, head string) *pb.OrchestratorCommand {
	t.Helper()
	relayed := proofKeyCommand(head)
	relayed.CommandId = "cmd-key"
	return signTestViewerCommand(t, signer, daemonID, deviceID, nonce, f.now.Add(-time.Second), proofKeyCommand(head), relayed)
}

func (f *proofKeyFixture) dispatch(t *testing.T, cmd *pb.OrchestratorCommand) *pb.CommandResult {
	t.Helper()
	out := make(chan *pb.DaemonEvent, 1)
	event := f.client.dispatchCommand(context.Background(), cmd, out)
	if event == nil {
		event = recvEvent(t, out)
	}
	wire, err := proto.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(wire, f.pageKey) || bytes.Contains(wire, []byte(proofseal.FragmentKey(f.pageKey))) {
		t.Fatal("the daemon event carries the plaintext page key")
	}
	return event.GetResult()
}

func proofKeyNonce(b byte) []byte { return bytes.Repeat([]byte{b}, streamseal.ViewerCommandNonceSize) }

func TestDispatchGetProofPageKeySealsTheKeyToTheSigningViewerOnly(t *testing.T) {
	viewer := newProofKeyViewer(t, "viewer-1", 0x11)
	other := newProofKeyViewer(t, "viewer-2", 0x22)
	f := newProofKeyFixture(t, config.CloudControlPrivate, viewer, other)
	nonce := proofKeyNonce(0x42)

	result := f.dispatch(t, f.signed(t, viewer.signing, proofKeyDaemon, viewer.id, nonce, proofKeyHead))
	got := result.GetGetProofPageKey()
	if !result.GetOk() || got.GetHeadSha() != proofKeyHead || got.GetDaemonId() != proofKeyDaemon {
		t.Fatalf("result = %v, want the sealed key under private cloud control", result)
	}
	pc := streamseal.ProofPageKeyContext{
		DaemonID: proofKeyDaemon, ViewerDeviceID: viewer.id, SessionID: proofKeySession,
		PRNumber: 12, HeadSHA: proofKeyHead, RequestNonce: nonce,
	}
	sealed := streamseal.SealedProofPageKey{Box: got.GetBox(), Signature: got.GetSignature()}
	key, err := streamseal.OpenProofPageKey(viewer.box, f.identity.Public().(ed25519.PublicKey), pc, sealed)
	if err != nil || !bytes.Equal(key, f.pageKey) {
		t.Fatalf("signing viewer opened %x, %v; want the page key", key, err)
	}
	pc.ViewerDeviceID = other.id
	if _, err := streamseal.OpenProofPageKey(other.box, f.identity.Public().(ed25519.PublicKey), pc, sealed); err == nil {
		t.Fatal("another approved viewer opened a box sealed to the signing viewer")
	}
}

func TestDispatchGetProofPageKeyRefusals(t *testing.T) {
	viewer := newProofKeyViewer(t, "viewer-1", 0x11)
	stranger := newProofKeyViewer(t, "viewer-9", 0x99)
	for name, tc := range map[string]struct {
		cmd  func(*proofKeyFixture) *pb.OrchestratorCommand
		code pb.CommandResult_ErrorCode
	}{
		"unsigned request": {
			cmd:  func(*proofKeyFixture) *pb.OrchestratorCommand { return proofKeyCommand(proofKeyHead) },
			code: pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION,
		},
		"signature from another device's key": {
			cmd: func(f *proofKeyFixture) *pb.OrchestratorCommand {
				return f.signed(t, stranger.signing, proofKeyDaemon, viewer.id, proofKeyNonce(1), proofKeyHead)
			},
			code: pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION,
		},
		"unapproved device": {
			cmd: func(f *proofKeyFixture) *pb.OrchestratorCommand {
				return f.signed(t, stranger.signing, proofKeyDaemon, stranger.id, proofKeyNonce(2), proofKeyHead)
			},
			code: pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION,
		},
		"wrong daemon id": {
			cmd: func(f *proofKeyFixture) *pb.OrchestratorCommand {
				return f.signed(t, viewer.signing, "daemon-2", viewer.id, proofKeyNonce(3), proofKeyHead)
			},
			code: pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION,
		},
		"relayed head differs from the signed head": {
			cmd: func(f *proofKeyFixture) *pb.OrchestratorCommand {
				cmd := f.signed(t, viewer.signing, proofKeyDaemon, viewer.id, proofKeyNonce(4), proofKeyHead)
				cmd.GetGetProofPageKey().HeadSha = "2222222222222222222222222222222222222222"
				return cmd
			},
			code: pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION,
		},
		"head with no page": {
			cmd: func(f *proofKeyFixture) *pb.OrchestratorCommand {
				return f.signed(t, viewer.signing, proofKeyDaemon, viewer.id, proofKeyNonce(5), "3333333333333333333333333333333333333333")
			},
			code: pb.CommandResult_ERROR_CODE_NOT_FOUND,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newProofKeyFixture(t, config.CloudControlFull, viewer)
			result := f.dispatch(t, tc.cmd(f))
			if result.GetOk() || result.GetErrorCode() != tc.code || result.GetGetProofPageKey() != nil {
				t.Fatalf("result = %v, want refusal %s with no key", result, tc.code)
			}
		})
	}
}

func TestDispatchGetProofPageKeyRefusesAReplayedNonce(t *testing.T) {
	viewer := newProofKeyViewer(t, "viewer-1", 0x11)
	f := newProofKeyFixture(t, config.CloudControlFull, viewer)
	cmd := f.signed(t, viewer.signing, proofKeyDaemon, viewer.id, proofKeyNonce(7), proofKeyHead)
	if first := f.dispatch(t, cmd); !first.GetOk() {
		t.Fatalf("first request = %v", first)
	}
	replay := f.dispatch(t, proto.Clone(cmd).(*pb.OrchestratorCommand))
	if replay.GetOk() || replay.GetGetProofPageKey() != nil {
		t.Fatalf("replayed request = %v, want refusal", replay)
	}
}

func TestDispatchGetProofPageKeyWithoutIdentityKeyIsUnavailable(t *testing.T) {
	viewer := newProofKeyViewer(t, "viewer-1", 0x11)
	f := newProofKeyFixture(t, config.CloudControlFull, viewer)
	f.client.proofPageKeys.IdentityKey = nil
	result := f.dispatch(t, f.signed(t, viewer.signing, proofKeyDaemon, viewer.id, proofKeyNonce(8), proofKeyHead))
	if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
		t.Fatalf("result = %v, want unavailable", result)
	}
}

func TestDispatchGetProofPageKeySignedModeConsumesNonceOnce(t *testing.T) {
	viewer := newProofKeyViewer(t, "viewer-signed", 0x31)
	f := newProofKeyFixture(t, config.CloudControlFull, viewer)
	f.client.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
	f.client.deviceRoster = stubEnrolledRoster{hasOther: true}
	command := f.signed(t, viewer.signing, proofKeyDaemon, viewer.id, proofKeyNonce(0x51), proofKeyHead)
	if result := f.dispatch(t, command); !result.GetOk() {
		t.Fatalf("signed proof-page key refused: %v", result)
	}
	if result := f.dispatch(t, command); result.GetOk() {
		t.Fatal("replayed key request accepted")
	}
}

// useApprovals verifies signatures through keys and resolves sealing keys
// through sealing, the two readers the production wiring gives the client.
func (f *proofKeyFixture) useApprovals(keys RosterCommandKeys, sealing ViewerCommandApprovalReader) {
	f.client.viewerCommands = NewViewerCommandVerifier(keys, newViewerCommandNonceStub(), proofKeyDaemon, clocktest.New(f.now))
	f.client.proofPageKeys.SealingKeys = sealing
}

// newRosterProofKeyFixture reads both signing and sealing keys from the
// locally verified device roster.
func newRosterProofKeyFixture(t *testing.T, roster *deviceroster.Service) *proofKeyFixture {
	t.Helper()
	f := newProofKeyFixture(t, config.CloudControlFull)
	f.useApprovals(RosterCommandKeys{Roster: roster}, roster)
	return f
}

func TestDispatchGetProofPageKeySealsToTheRosterBrowsersSealingKey(t *testing.T) {
	ctx := t.Context()
	_, remote := terminalRosterFixture(t)
	roster := terminalRosterService(t, remote, 1)
	if err := roster.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	browser, sealing := terminalRosterBrowser(t)
	if err := roster.SignAdd(ctx, browser); err != nil {
		t.Fatal(err)
	}
	f := newRosterProofKeyFixture(t, roster)
	signer := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	nonce := proofKeyNonce(0x61)

	result := f.dispatch(t, f.signed(t, signer, proofKeyDaemon, browser.ID, nonce, proofKeyHead))
	if !result.GetOk() {
		t.Fatalf("roster browser's request = %v, want the sealed key", result)
	}
	pc := streamseal.ProofPageKeyContext{
		DaemonID: proofKeyDaemon, ViewerDeviceID: browser.ID, SessionID: proofKeySession,
		PRNumber: 12, HeadSHA: proofKeyHead, RequestNonce: nonce,
	}
	sealed := streamseal.SealedProofPageKey{Box: result.GetGetProofPageKey().GetBox(), Signature: result.GetGetProofPageKey().GetSignature()}
	key, err := streamseal.OpenProofPageKey(sealing, f.identity.Public().(ed25519.PublicKey), pc, sealed)
	if err != nil || !bytes.Equal(key, f.pageKey) {
		t.Fatalf("roster browser opened %x, %v; want the page key", key, err)
	}
}

func TestDispatchGetProofPageKeyRefusesARosterSignerWithNoApprovedSealingKey(t *testing.T) {
	for name, device := range map[string]func(core.Device) core.Device{
		"signing-only device": func(d core.Device) core.Device {
			d.Kind, d.SealingPub = core.DeviceKindCLI, nil
			return d
		},
		"hosted service": func(d core.Device) core.Device {
			d.Kind, d.Label = core.DeviceKindHostedService, "Bossanova hosted MCP gateway"
			return d
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			_, remote := terminalRosterFixture(t)
			roster := terminalRosterService(t, remote, 1)
			if err := roster.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			browser, _ := terminalRosterBrowser(t)
			signerDevice := device(browser)
			if err := roster.SignAdd(ctx, signerDevice); err != nil {
				t.Fatal(err)
			}
			f := newRosterProofKeyFixture(t, roster)
			signer := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
			result := f.dispatch(t, f.signed(t, signer, proofKeyDaemon, signerDevice.ID, proofKeyNonce(0x62), proofKeyHead))
			if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION || result.GetGetProofPageKey() != nil {
				t.Fatalf("result = %v, want a failed-precondition refusal with no key", result)
			}
		})
	}
}
