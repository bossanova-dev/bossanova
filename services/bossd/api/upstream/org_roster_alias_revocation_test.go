package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"testing"

	"connectrpc.com/connect"
	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/streamseal"
	"google.golang.org/protobuf/proto"
)

type aliasRevocationOrganizations struct {
	bossanovav1connect.OrchestratorServiceClient
	clouds map[string]*organizationSyncCloud
	failed string
	omit   bool
}

func (c aliasRevocationOrganizations) ListOrganizations(context.Context, *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	if c.omit {
		return connect.NewResponse(&pb.ListOrganizationsResponse{Organizations: []*pb.Organization{{Id: "other-org"}}}), nil
	}
	return connect.NewResponse(&pb.ListOrganizationsResponse{Organizations: []*pb.Organization{{Id: "org"}, {Id: "other-org"}}}), nil
}

func (c aliasRevocationOrganizations) ListOrganizationRosterEntries(ctx context.Context, req *connect.Request[pb.ListOrganizationRosterEntriesRequest]) (*connect.Response[pb.ListOrganizationRosterEntriesResponse], error) {
	if req.Msg.OrganizationId == c.failed {
		return nil, errors.New("organization unavailable")
	}
	response, err := c.clouds[req.Msg.OrganizationId].ListOrganizationRosterEntries(ctx, req)
	if err == nil {
		response.Msg.Head.OrganizationId = req.Msg.OrganizationId
	}
	return response, err
}

func (c aliasRevocationOrganizations) ListOrganizationMemberRosters(ctx context.Context, req *connect.Request[pb.ListOrganizationMemberRostersRequest]) (*connect.Response[pb.ListOrganizationMemberRostersResponse], error) {
	return c.clouds[req.Msg.OrganizationId].ListOrganizationMemberRosters(ctx, req)
}

func TestOrgRosterRevocationAcrossOrganizationsRejectsEveryIdentity(t *testing.T) {
	roster, cloud, _, memberKey, _ := organizationSyncFixture(t)
	database := dbtest.New(t)
	roster.StoreForScope = func(scope string) OrganizationRosterStore { return db.NewOrganizationRosterHeadStore(database, scope) }
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{71}, 32))
	id, err := device.DeviceID(key.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	box, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{72}, 32))
	if err != nil {
		t.Fatal(err)
	}
	appendOrganizationMemberDevice(t, cloud.members[1], memberKey, device.Entry{Kind: device.KindAdd, DeviceID: id, CloudID: "shared-viewer", DeviceKind: device.DeviceKindBrowser, SigningPub: key.Public().(ed25519.PublicKey), SealingPub: box.PublicKey().Bytes()})
	other := &organizationSyncCloud{members: []*pb.OrganizationMemberRoster{proto.CloneOf(cloud.members[0]), proto.CloneOf(cloud.members[1])}}
	ownerKey, _, _ := organizationSyncUser(t, "owner", 41)
	var previous [32]byte
	for _, record := range cloud.records {
		entry, err := org.Decode(record.Entry)
		if err != nil {
			t.Fatal(err)
		}
		entry.OrganizationID, entry.PrevHash = "other-org", previous[:]
		if entry.Seq == 0 {
			entry.PrevHash = nil
		}
		record, err = org.Sign(entry, ownerKey)
		if err != nil {
			t.Fatal(err)
		}
		other.records = append(other.records, record)
		previous = org.EntryHash(record.Entry)
	}
	roster.Client = aliasRevocationOrganizations{OrchestratorServiceClient: roster.Client, clouds: map[string]*organizationSyncCloud{"org": cloud, "other-org": other}}
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	proof := newProofKeyFixture(t, config.CloudControlFull)
	proof.client.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: roster}, newViewerCommandNonceStub(), proofKeyDaemon, clocktest.New(proof.now))
	controls, handler, _ := targetClient()
	controls.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
	controls.deviceRoster = stubEnrolledRoster{hasOther: true}
	controls.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: roster}, newViewerCommandNonceStub(), "daemon", clocktest.New(proof.now))
	check := func(want bool, nonce byte) {
		t.Helper()
		for i, name := range []string{id, "shared-viewer"} {
			command := proof.signed(t, key, proofKeyDaemon, name, proofKeyNonce(nonce+byte(i)), proofKeyHead)
			if result := proof.dispatch(t, command); result.GetOk() != want {
				t.Fatalf("proof admission name=%s want=%v result=%v", name, want, result)
			}
			arm := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sa"}}}
			command = signTestViewerCommand(t, key, "daemon", name, bytes.Repeat([]byte{nonce + byte(i)}, streamseal.ViewerCommandNonceSize), proof.now, arm, arm)
			if result := controls.dispatchCommand(t.Context(), command, nil).GetResult(); result.GetOk() != want {
				t.Fatalf("control admission name=%s want=%v result=%v", name, want, result)
			}
		}
	}
	check(true, 101)
	appendOrganizationMemberDevice(t, cloud.members[1], memberKey, device.Entry{Kind: device.KindRevoke, DeviceID: id})
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	check(false, 111)
	client := roster.Client.(aliasRevocationOrganizations)
	client.failed = "org"
	roster.Client = client
	if err := roster.Sync(t.Context()); err == nil {
		t.Fatal("unavailable organization refreshed")
	}
	check(false, 121)
	client.omit = true
	roster = &OrganizationRosterSync{Client: client, Token: roster.Token, UserToken: roster.UserToken, Owner: roster.Owner, OwnerRoster: roster.OwnerRoster, StoreForScope: roster.StoreForScope}
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	proof.client.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: roster}, newViewerCommandNonceStub(), proofKeyDaemon, clocktest.New(proof.now))
	controls.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: roster}, newViewerCommandNonceStub(), "daemon", clocktest.New(proof.now))
	check(false, 131)
	if handler.stopCalls.Load() != 2 {
		t.Fatal("inactive key reached control handler")
	}
}
