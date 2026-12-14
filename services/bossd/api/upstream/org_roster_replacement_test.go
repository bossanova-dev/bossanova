package upstream

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"testing"

	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/streamseal"
)

func TestOrgRosterRevocationReplacementRetainsCloudIdentity(t *testing.T) {
	roster, cloud, _, signer, _ := organizationSyncFixture(t)
	keys := make([]ed25519.PrivateKey, 2)
	ids := make([]string, 2)
	for i, seed := range []byte{73, 74} {
		keys[i] = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, 32))
		id, err := device.DeviceID(keys[i].Public().(ed25519.PublicKey))
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
		box, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{seed}, 32))
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			appendOrganizationMemberDevice(t, cloud.members[1], signer, device.Entry{Kind: device.KindRevoke, DeviceID: ids[0]})
		}
		appendOrganizationMemberDevice(t, cloud.members[1], signer, device.Entry{Kind: device.KindAdd, DeviceID: id, CloudID: "replacement-viewer", DeviceKind: device.DeviceKindBrowser, SigningPub: keys[i].Public().(ed25519.PublicKey), SealingPub: box.PublicKey().Bytes()})
		if err := roster.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	proof := newProofKeyFixture(t, config.CloudControlFull)
	proof.client.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: roster}, newViewerCommandNonceStub(), proofKeyDaemon, clocktest.New(proof.now))
	controls, _, _ := targetClient()
	controls.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
	controls.deviceRoster = stubEnrolledRoster{hasOther: true}
	controls.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: roster}, newViewerCommandNonceStub(), "daemon", clocktest.New(proof.now))
	for i, tc := range []struct {
		name string
		key  ed25519.PrivateKey
		want bool
	}{
		{ids[1], keys[1], true}, {"replacement-viewer", keys[1], true}, {ids[0], keys[0], false}, {"replacement-viewer", keys[0], false},
	} {
		command := proof.signed(t, tc.key, proofKeyDaemon, tc.name, proofKeyNonce(byte(141+i)), proofKeyHead)
		if result := proof.dispatch(t, command); result.GetOk() != tc.want {
			t.Fatalf("proof name=%s want=%v result=%v", tc.name, tc.want, result)
		}
		arm := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sa"}}}
		command = signTestViewerCommand(t, tc.key, "daemon", tc.name, bytes.Repeat([]byte{byte(141 + i)}, streamseal.ViewerCommandNonceSize), proof.now, arm, arm)
		if result := controls.dispatchCommand(t.Context(), command, nil).GetResult(); result.GetOk() != tc.want {
			t.Fatalf("control name=%s want=%v result=%v", tc.name, tc.want, result)
		}
	}
}
