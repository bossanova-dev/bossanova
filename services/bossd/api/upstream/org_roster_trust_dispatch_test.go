package upstream

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/streamseal"
	"google.golang.org/protobuf/proto"
)

func trustSettingsCommand(head [32]byte, name *string) *pb.OrchestratorCommand {
	return updateDaemonSettingsCommand(&pb.DaemonSettingsUpdate{DaemonName: name, TrustedOrganizationRosterHead: &pb.TrustedOrganizationRosterHead{OrganizationId: "org", EntryHash: head[:]}})
}

func dispatchTrustSettings(t *testing.T, client *StreamClient, ctx context.Context, cmd *pb.OrchestratorCommand) *pb.CommandResult {
	t.Helper()
	out := make(chan *pb.DaemonEvent, 1)
	if ev := client.dispatchUpdateDaemonSettings(ctx, cmd.GetCommandId(), cmd, out); ev != nil {
		return ev.GetResult()
	}
	return recvEvent(t, out).GetResult()
}

func TestDispatchTrustedOrganizationRosterHeadNeedsOwnerDevice(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ctx     func(context.Context) context.Context
		trusted bool
	}{
		{name: "unsigned", ctx: func(ctx context.Context) context.Context { return ctx }},
		{name: "teammate admin", ctx: func(ctx context.Context) context.Context {
			return withSignerDecision(ctx, signerDecision{access: accessEditor, isTeammate: true})
		}},
		{name: "owner viewer", ctx: func(ctx context.Context) context.Context {
			return withSignerDecision(ctx, signerDecision{access: accessViewer})
		}},
		{name: "hosted service", ctx: func(ctx context.Context) context.Context {
			return withSignerDecision(ctx, signerDecision{access: accessEditor})
		}},
		{name: "owner device", ctx: func(ctx context.Context) context.Context {
			return withSignerDecision(ctx, signerDecision{access: accessEditor, canSignRosters: true})
		}, trusted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			member, cloud, store, _ := memberSync(t)
			settings := &fakeDaemonSettings{result: &pb.DaemonSettingsResult{Settings: &pb.DaemonSettings{DaemonName: "studio"}}}
			client := newDaemonSettingsClient(settings, config.CloudControlFull)
			client.organizationRoster = member
			client.viewerCommands = &ViewerCommandVerifier{}
			got := dispatchTrustSettings(t, client, tc.ctx(t.Context()), trustSettingsCommand(organizationHead(cloud.records), proto.String("studio")))
			_, anchored := store.snapshots["org"]
			if got.GetOk() != tc.trusted || anchored != tc.trusted {
				t.Fatalf("ok=%t anchored=%t, want %t: %v", got.GetOk(), anchored, tc.trusted, got)
			}
			if !tc.trusted {
				if got.GetErrorCode() != pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED || settings.update != nil {
					t.Fatalf("refusal = %v, settings update %v", got, settings.update)
				}
				return
			}
			want := &pb.DaemonSettingsUpdate{DaemonName: proto.String("studio")}
			if !proto.Equal(settings.update, want) {
				t.Fatalf("settings handler got %v, want the update without the trust head", settings.update)
			}
		})
	}
}

func TestDispatchTrustedOrganizationRosterHeadAloneReadsSettings(t *testing.T) {
	member, cloud, store, _ := memberSync(t)
	settings := &fakeDaemonSettings{result: &pb.DaemonSettingsResult{Settings: &pb.DaemonSettings{DaemonName: "studio"}}}
	client := newDaemonSettingsClient(settings, config.CloudControlFull)
	client.organizationRoster = member
	ctx := withSignerDecision(t.Context(), signerDecision{access: accessEditor, canSignRosters: true})
	got := dispatchTrustSettings(t, client, ctx, trustSettingsCommand(organizationHead(cloud.records), nil))
	if !got.GetOk() || got.GetDaemonSettings().GetSettings().GetDaemonName() != "studio" || settings.update != nil {
		t.Fatalf("result %v, update %v", got, settings.update)
	}
	if store.snapshots["org"].Anchor == nil {
		t.Fatal("trust head not anchored")
	}
	got = dispatchTrustSettings(t, client, ctx, trustSettingsCommand([32]byte{7}, nil))
	if got.GetOk() || got.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
		t.Fatalf("unknown head = %v, want failed precondition", got)
	}
}

// The hosted MCP gateway key may sign daemon commands, but never which
// organization roster this machine trusts; the owner's own browser still may.
func TestDispatchTrustedOrganizationRosterHeadRefusesHostedService(t *testing.T) {
	ctx := t.Context()
	_, remote := terminalRosterFixture(t)
	roster := terminalRosterService(t, remote, 1)
	if err := roster.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	browser, _ := terminalRosterBrowser(t)
	browserKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	gatewayPub, gatewayKey := viewerCommandTestKeyPair(0x5a)
	gatewayID, err := core.DeviceID(gatewayPub)
	if err != nil {
		t.Fatal(err)
	}
	hosted := core.Device{ID: gatewayID, Kind: core.DeviceKindHostedService, Label: "Bossanova hosted MCP gateway", SigningPub: gatewayPub, SealingPub: bytes.Repeat([]byte{0x5b}, core.SealingKeySize)}
	for _, device := range []core.Device{browser, hosted} {
		if err := roster.SignAdd(ctx, device); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		key     ed25519.PrivateKey
		id      string
		nonce   byte
		trusted bool
	}{
		{name: "hosted service", key: gatewayKey, id: hosted.ID, nonce: 1},
		{name: "owner browser", key: browserKey, id: browser.ID, nonce: 2, trusted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			member, cloud, store, _ := memberSync(t)
			settings := &fakeDaemonSettings{result: &pb.DaemonSettingsResult{Settings: &pb.DaemonSettings{DaemonName: "studio"}}}
			client := newDaemonSettingsClient(settings, config.CloudControlFull)
			client.organizationRoster = member
			client.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Roster: roster}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
			relayed := trustSettingsCommand(organizationHead(cloud.records), nil)
			signed := proto.CloneOf(relayed)
			signed.CommandId = ""
			cmd := signTestViewerCommand(t, tc.key, "daemon", tc.id, bytes.Repeat([]byte{tc.nonce}, streamseal.ViewerCommandNonceSize), now, signed, relayed)
			got := dispatchTrustSettings(t, client, t.Context(), cmd)
			_, anchored := store.snapshots["org"]
			if got.GetOk() != tc.trusted || anchored != tc.trusted {
				t.Fatalf("ok=%t anchored=%t, want %t: %v", got.GetOk(), anchored, tc.trusted, got)
			}
			if !tc.trusted && got.GetErrorCode() != pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED {
				t.Fatalf("refusal = %v", got)
			}
		})
	}
}
