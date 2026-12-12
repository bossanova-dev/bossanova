package upstream

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
)

func TestRosterCommandKeys(t *testing.T) {
	ctx := t.Context()
	_, remote := terminalRosterFixture(t)
	roster := terminalRosterService(t, remote, 1)
	browser, _ := terminalRosterBrowser(t)
	keys := RosterCommandKeys{Roster: roster}
	if _, err := keys.Get(ctx, browser.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unverified roster answered: %v", err)
	}
	if err := roster.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := roster.SignAdd(ctx, browser); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{browser.ID, browser.CloudID} {
		approval, err := keys.Get(ctx, id)
		if err != nil || !bytes.Equal(approval.SigningPublicKey, browser.SigningPub) {
			t.Fatalf("active roster signer %s: %+v %v", id, approval, err)
		}
	}
	if err := roster.SignRevoke(ctx, browser.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{browser.ID, browser.CloudID, "unknown"} {
		if _, err := keys.Get(ctx, id); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("inactive signer %s answered: %v", id, err)
		}
	}
}

type rosterCommandKeyStub struct {
	key ed25519.PublicKey
	err error
}

func (s rosterCommandKeyStub) SigningKey(context.Context, string) (ed25519.PublicKey, error) {
	return s.key, s.err
}

func TestRosterCommandKeysUnavailable(t *testing.T) {
	for name, reader := range map[string]RosterCommandKeyReader{
		"unwired":     nil,
		"unavailable": rosterCommandKeyStub{err: errors.New("roster unavailable")},
		"missing":     rosterCommandKeyStub{},
		"malformed":   rosterCommandKeyStub{key: make([]byte, ed25519.PublicKeySize-1)},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := (RosterCommandKeys{Roster: reader}).Get(t.Context(), "device"); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("unusable signer answered: %v", err)
			}
		})
	}
}

func TestAuthorizeCommandRosterSigned_DeviceRoster_AC285801(t *testing.T) {
	for _, kind := range []string{"active", "signing-only", "sealing-only", "cloud-alias", "missing", "mismatch", "unknown", "revoked", "replay", "revoke-next-command"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			_, remote := terminalRosterFixture(t)
			roster := terminalRosterService(t, remote, 1)
			if err := roster.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			browser, _ := terminalRosterBrowser(t)
			if kind == "signing-only" {
				browser.Kind = core.DeviceKindCLI
				browser.SealingPub = nil
			}
			if kind == "sealing-only" {
				browser.SigningPub = nil
				var err error
				browser.ID, err = core.LegacyDeviceID(browser.SealingPub)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := roster.SignAdd(ctx, browser); err != nil {
				t.Fatal(err)
			}
			c, handler, _ := targetClient()
			c.cloudControl = targetPolicy{machine: config.CloudControlSigned}
			now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
			c.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Roster: roster}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
			arm := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sa"}}}
			private := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
			deviceID := browser.ID
			if kind == "cloud-alias" {
				deviceID = browser.CloudID
			}
			if kind == "unknown" {
				deviceID = "unknown"
			}
			command := signTestViewerCommand(t, private, "daemon", deviceID, bytes.Repeat([]byte{1}, streamseal.ViewerCommandNonceSize), now, arm, arm)
			switch kind {
			case "missing":
				command.ViewerSignature = nil
			case "mismatch":
				command.GetStop().SessionId = "sb"
			case "revoked":
				if err := roster.SignRevoke(ctx, browser.ID); err != nil {
					t.Fatal(err)
				}
			case "replay", "revoke-next-command":
				if _, refusal := c.authorizeCommand(ctx, command); refusal != nil {
					t.Fatalf("active signer refused: %v", refusal)
				}
				if kind == "revoke-next-command" {
					if err := roster.SignRevoke(ctx, browser.ID); err != nil {
						t.Fatal(err)
					}
					command = signTestViewerCommand(t, private, "daemon", deviceID, bytes.Repeat([]byte{2}, streamseal.ViewerCommandNonceSize), now, arm, arm)
				}
			}
			result := c.dispatchCommand(ctx, command, nil).GetResult()
			allowed := kind == "active" || kind == "cloud-alias" || kind == "signing-only"
			if result.GetOk() != allowed || (handler.stopCalls.Load() == 1) != allowed {
				t.Fatalf("allowed=%v result=%v handler calls=%d", allowed, result, handler.stopCalls.Load())
			}
			if !allowed && result.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
				t.Fatalf("unexpected refusal: %v", result)
			}
			if (kind == "unknown" || kind == "revoked" || kind == "revoke-next-command" || kind == "sealing-only") && !strings.Contains(result.GetError(), streamseal.ErrViewerSignatureUnknownDevice.Error()) {
				t.Fatalf("wrong device refusal: %v", result)
			}
		})
	}
}

func TestAuthorizeCommandRosterSignedCeiling_DeviceRoster_AC285802(t *testing.T) {
	_, remote := terminalRosterFixture(t)
	roster := terminalRosterService(t, remote, 1)
	ctx := context.Background()
	if err := roster.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	browser, _ := terminalRosterBrowser(t)
	if err := roster.SignAdd(ctx, browser); err != nil {
		t.Fatal(err)
	}
	private := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	for _, mode := range []config.CloudControlMode{config.CloudControlReadOnly, config.CloudControlPrivate} {
		t.Run(string(mode), func(t *testing.T) {
			c, handler, _ := targetClient()
			c.cloudControl = targetPolicy{machine: config.CloudControlSigned, repos: map[string]config.CloudControlMode{"a": mode}}
			c.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Roster: roster}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
			arm := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sa"}}}
			command := signTestViewerCommand(t, private, "daemon", browser.ID, bytes.Repeat([]byte{3}, streamseal.ViewerCommandNonceSize), now, arm, arm)
			result := c.dispatchCommand(t.Context(), command, nil).GetResult()
			if result.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED || handler.stopCalls.Load() != 0 {
				t.Fatalf("signed authority exceeded local ceiling: %v", result)
			}
		})
	}
}

func TestHostedServiceViewerCommandVerification_DeviceRoster_AC294301(t *testing.T) {
	ctx := t.Context()
	_, remote := terminalRosterFixture(t)
	roster := terminalRosterService(t, remote, 1)
	if err := roster.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	gwPub, gwPriv := viewerCommandTestKeyPair(0x5a)
	gwID, err := core.DeviceID(gwPub)
	if err != nil {
		t.Fatal(err)
	}
	hosted := core.Device{
		ID:         gwID,
		Kind:       core.DeviceKindHostedService,
		Label:      "Bossanova hosted MCP gateway",
		SigningPub: gwPub,
		SealingPub: bytes.Repeat([]byte{0x5b}, core.SealingKeySize),
	}
	if err := roster.SignAdd(ctx, hosted); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC)
	verifier := NewViewerCommandVerifier(RosterCommandKeys{Roster: roster}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
	arm := &pb.OrchestratorCommand{
		Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sess-1"}},
	}
	relayed := &pb.OrchestratorCommand{
		CommandId: "cmd-hosted-1",
		Cmd:       &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sess-1"}},
	}
	cmd := signTestViewerCommand(t, gwPriv, "daemon", hosted.ID, bytes.Repeat([]byte{0x11}, streamseal.ViewerCommandNonceSize), now, arm, relayed)

	if err := verifier.Verify(ctx, cmd); err != nil {
		t.Fatalf("active hosted-service signed stop command rejected: %v", err)
	}

	if err := roster.SignRevoke(ctx, hosted.ID); err != nil {
		t.Fatal(err)
	}

	afterRevoke := signTestViewerCommand(t, gwPriv, "daemon", hosted.ID, bytes.Repeat([]byte{0x12}, streamseal.ViewerCommandNonceSize), now, arm, relayed)
	if err := verifier.Verify(ctx, afterRevoke); !errors.Is(err, streamseal.ErrViewerSignatureUnknownDevice) {
		t.Fatalf("revoked hosted-service signed stop command err = %v, want ErrViewerSignatureUnknownDevice", err)
	}
}
