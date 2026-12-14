package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"

	"connectrpc.com/connect"
	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/streamseal"
)

func appendOrganizationMemberDevice(t *testing.T, member *pb.OrganizationMemberRoster, key ed25519.PrivateKey, entry device.Entry) {
	t.Helper()
	signer, err := device.DeviceID(key.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	entry.UserScope, entry.Seq, entry.PrevHash, entry.Signer, entry.CreatedAt = member.UserId, member.Head.Seq+1, member.Head.EntryHash, signer, member.Head.Seq+2
	record, err := device.Sign(entry, key)
	if err != nil {
		t.Fatal(err)
	}
	hash := device.EntryHash(record.Entry)
	member.Entries = append(member.Entries, &pb.DeviceRosterEntry{Seq: entry.Seq, Entry: record.Entry, Signature: record.Signature, EntryHash: hash[:]})
	member.Head = &pb.DeviceRosterHead{Seq: entry.Seq, EntryHash: hash[:]}
}

func TestOrgRosterRevocationRejectsSignedCommands_DeviceRoster_AC286501(t *testing.T) {
	for _, alias := range []bool{false, true} {
		for _, broken := range []bool{false, true} {
			t.Run(fmt.Sprintf("alias=%v/failed-refresh=%v", alias, broken), func(t *testing.T) {
				roster, cloud, store, signer, _ := organizationSyncFixture(t)
				key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{61}, 32))
				deviceID, err := device.DeviceID(key.Public().(ed25519.PublicKey))
				if err != nil {
					t.Fatal(err)
				}
				box, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{62}, 32))
				if err != nil {
					t.Fatal(err)
				}
				appendOrganizationMemberDevice(t, cloud.members[1], signer, device.Entry{Kind: device.KindAdd, DeviceID: deviceID, CloudID: "teammate-viewer", DeviceKind: device.DeviceKindBrowser, SigningPub: key.Public().(ed25519.PublicKey), SealingPub: box.PublicKey().Bytes()})
				if err := roster.Sync(t.Context()); err != nil {
					t.Fatal(err)
				}
				id := deviceID
				if alias {
					id = "teammate-viewer"
				}
				fixture := newProofKeyFixture(t, config.CloudControlFull)
				fixture.client.organizationRoster = roster
				fixture.client.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: roster}, newViewerCommandNonceStub(), proofKeyDaemon, clocktest.New(fixture.now))
				signed := func(n byte) *pb.OrchestratorCommand {
					return fixture.signed(t, key, proofKeyDaemon, id, proofKeyNonce(n), proofKeyHead)
				}
				if result := fixture.dispatch(t, signed(41)); !result.GetOk() {
					t.Fatalf("active teammate refused: %v", result)
				}
				controls, handler, _ := targetClient()
				controls.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
				controls.deviceRoster = stubEnrolledRoster{hasOther: true}
				controls.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: roster}, newViewerCommandNonceStub(), "daemon", clocktest.New(fixture.now))
				control := func(n byte) *pb.OrchestratorCommand {
					arm := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sa"}}}
					return signTestViewerCommand(t, key, "daemon", id, bytes.Repeat([]byte{n}, streamseal.ViewerCommandNonceSize), fixture.now, arm, arm)
				}
				if result := controls.dispatchCommand(t.Context(), control(45), nil).GetResult(); !result.GetOk() {
					t.Fatalf("active teammate control refused: %v", result)
				}
				previous := store.snapshots["org"].Members["teammate"].Head
				appendOrganizationMemberDevice(t, cloud.members[1], signer, device.Entry{Kind: device.KindRevoke, DeviceID: deviceID})
				if broken {
					cloud.members[1].Entries = nil
				}
				push := &pb.OrchestratorCommand{CommandId: "roster-push", Cmd: &pb.OrchestratorCommand_OrganizationRosterHead{OrganizationRosterHead: &pb.OrganizationRosterHeadCommand{OrganizationId: "org"}}}
				result := fixture.client.dispatchCommand(t.Context(), push, nil).GetResult()
				if !result.GetOk() {
					t.Fatalf("refresh request rejected: %v", result)
				}
				if result := fixture.dispatch(t, signed(43)); result.GetOk() {
					t.Fatal("pending refresh retained signed command authority")
				}
				if err := roster.Sync(t.Context()); (err != nil) != broken {
					t.Fatalf("refresh err=%v broken=%v", err, broken)
				}
				if broken && store.snapshots["org"].Members["teammate"].Head.Seq != previous.Seq {
					t.Fatal("failed refresh replaced rollback pin")
				}
				if result := fixture.dispatch(t, signed(42)); result.GetOk() {
					t.Fatal("revoked teammate signed proof-key command accepted")
				}
				if result := controls.dispatchCommand(t.Context(), control(46), nil).GetResult(); result.GetOk() || handler.stopCalls.Load() != 1 {
					t.Fatalf("revoked teammate signed control command reached handler: %v", result)
				}
				// A duplicate or old notification cannot restore the revoked key.
				fixture.client.dispatchCommand(t.Context(), push, nil)
				if result := fixture.dispatch(t, signed(44)); result.GetOk() {
					t.Fatal("old notification restored revoked key")
				}
			})
		}
	}
}

type blockedMemberRosterClient struct {
	bossanovav1connect.OrchestratorServiceClient
	cloud   *organizationSyncCloud
	entered chan struct{}
	release chan struct{}
}

func (c *blockedMemberRosterClient) ListOrganizationMemberRosters(ctx context.Context, req *connect.Request[pb.ListOrganizationMemberRostersRequest]) (*connect.Response[pb.ListOrganizationMemberRostersResponse], error) {
	close(c.entered)
	<-c.release
	return c.cloud.ListOrganizationMemberRosters(ctx, req)
}
func (c *blockedMemberRosterClient) ListOrganizationRosterEntries(ctx context.Context, req *connect.Request[pb.ListOrganizationRosterEntriesRequest]) (*connect.Response[pb.ListOrganizationRosterEntriesResponse], error) {
	return c.cloud.ListOrganizationRosterEntries(ctx, req)
}

func TestOrgRosterRevocationPendingRefreshRefusesWithoutNetworkWait(t *testing.T) {
	roster, cloud, _, key, teammate := organizationSyncFixture(t)
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		client := &blockedMemberRosterClient{OrchestratorServiceClient: roster.Client, cloud: cloud, entered: make(chan struct{}), release: make(chan struct{})}
		roster.Client = client
		done := make(chan error, 1)
		go func() { done <- roster.SyncOrganization(t.Context(), "org") }()
		<-client.entered
		defer func() {
			close(client.release)
			if err := <-done; err != nil {
				t.Error(err)
			}
		}()
		c, _, _ := targetClient()
		c.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
		c.deviceRoster = stubEnrolledRoster{hasOther: true}
		fixture := newProofKeyFixture(t, config.CloudControlFull)
		c.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: roster}, newViewerCommandNonceStub(), "daemon", clocktest.New(fixture.now))
		arm := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sa"}}}
		command := signTestViewerCommand(t, key, "daemon", teammate.Devices()[0].ID, bytes.Repeat([]byte{51}, streamseal.ViewerCommandNonceSize), fixture.now, arm, arm)
		result := make(chan *pb.CommandResult, 1)
		go func() { result <- c.dispatchCommand(t.Context(), command, nil).GetResult() }()
		synctest.Wait()
		select {
		case r := <-result:
			if r.GetOk() {
				t.Fatal("pending authority admitted teammate")
			}
		default:
			t.Fatal("command admission waited for network refresh")
		}
	})
}

type failedOrganizationListClient struct {
	bossanovav1connect.OrchestratorServiceClient
}

func (failedOrganizationListClient) ListOrganizations(context.Context, *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	return nil, errors.New("organization list unavailable")
}

func TestOrgRosterRevocationFailedMembershipListRefusesSignedCommand(t *testing.T) {
	roster, _, _, key, teammate := organizationSyncFixture(t)
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	fixture := newProofKeyFixture(t, config.CloudControlFull)
	fixture.client.organizationRoster = roster
	fixture.client.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: roster}, newViewerCommandNonceStub(), proofKeyDaemon, clocktest.New(fixture.now))
	signed := func(n byte) *pb.OrchestratorCommand {
		return fixture.signed(t, key, proofKeyDaemon, teammate.Devices()[0].ID, proofKeyNonce(n), proofKeyHead)
	}
	if result := fixture.dispatch(t, signed(71)); !result.GetOk() {
		t.Fatalf("active teammate refused: %v", result)
	}
	roster.Client = failedOrganizationListClient{roster.Client}
	push := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_OrganizationRosterHead{OrganizationRosterHead: &pb.OrganizationRosterHeadCommand{OrganizationId: "org"}}}
	if result := fixture.client.dispatchCommand(t.Context(), push, nil).GetResult(); !result.GetOk() {
		t.Fatal("membership refresh request rejected")
	}
	if err := roster.Sync(t.Context()); err == nil {
		t.Fatal("failed membership refresh succeeded")
	}
	if result := fixture.dispatch(t, signed(72)); result.GetOk() {
		t.Fatal("failed membership list retained command authority")
	}
}

func TestOrgRosterRevocationMissingMemberRefusesSignedCommand(t *testing.T) {
	roster, cloud, store, key, teammate := organizationSyncFixture(t)
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	fixture := newProofKeyFixture(t, config.CloudControlFull)
	fixture.client.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: roster}, newViewerCommandNonceStub(), proofKeyDaemon, clocktest.New(fixture.now))
	signed := func(n byte) *pb.OrchestratorCommand {
		return fixture.signed(t, key, proofKeyDaemon, teammate.Devices()[0].ID, proofKeyNonce(n), proofKeyHead)
	}
	if result := fixture.dispatch(t, signed(81)); !result.GetOk() {
		t.Fatalf("active teammate refused: %v", result)
	}
	previous := store.snapshots["org"].Members["teammate"].Head
	appendOrganizationMemberDevice(t, cloud.members[1], key, device.Entry{Kind: device.KindRevoke, DeviceID: teammate.Devices()[0].ID})
	cloud.members = cloud.members[:1]
	if err := roster.Sync(t.Context()); err == nil {
		t.Fatal("missing active member refresh succeeded")
	}
	if result := fixture.dispatch(t, signed(82)); result.GetOk() {
		t.Fatal("omitted revoked teammate restored signed command authority")
	}
	if store.snapshots["org"].Members["teammate"].Head != previous {
		t.Fatal("rejected omission replaced rollback pin")
	}
}

func TestOrgRosterRevocationLegacyServerRefusesTeammate(t *testing.T) {
	for _, previouslyTrusted := range []bool{false, true} {
		t.Run(fmt.Sprint(previouslyTrusted), func(t *testing.T) {
			roster, cloud, _, key, teammate := organizationSyncFixture(t)
			if previouslyTrusted {
				if err := roster.Sync(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			cloud.legacy = true
			if err := roster.Sync(t.Context()); err == nil {
				t.Fatal("legacy server granted teammate authority")
			}
			fixture := newProofKeyFixture(t, config.CloudControlFull)
			fixture.client.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: roster}, newViewerCommandNonceStub(), proofKeyDaemon, clocktest.New(fixture.now))
			command := fixture.signed(t, key, proofKeyDaemon, teammate.Devices()[0].ID, proofKeyNonce(91), proofKeyHead)
			if result := fixture.dispatch(t, command); result.GetOk() {
				t.Fatal("legacy server admitted teammate signed command")
			}
		})
	}
}
