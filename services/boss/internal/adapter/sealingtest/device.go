// Package sealingtest gives CLI command tests a cloud client that holds real
// content keys, so sealed request types go out sealed instead of being refused,
// and gives the test's fake orchestrator what it needs to serve those keys and
// read what arrives.
package sealingtest

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/cloudrpc"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
)

// UserID is the account every Device belongs to.
const UserID = "user-1"

// Device is one enrolled CLI device whose verified rosters admit it to each
// organization it was made for, holding a content key for each.
type Device struct {
	id      string
	sealing *ecdh.PrivateKey
	user    *deviceroster.Roster
	orgs    map[string]*orgroster.Roster
	keys    map[string][]byte
	wraps   []*pb.ContentKeyWrap
}

// NewDevice enrolls a device as the founding admin of every organization in
// organizationIDs and wraps a fresh version-1 content key for each to it.
func NewDevice(t testing.TB, organizationIDs ...string) *Device {
	t.Helper()
	signing := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, ed25519.SeedSize))
	pub, ok := signing.Public().(ed25519.PublicKey)
	if !ok {
		t.Fatal("ed25519 public key has an unexpected type")
	}
	sealing, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	deviceID, err := deviceroster.DeviceID(pub)
	if err != nil {
		t.Fatal(err)
	}
	userRec, err := deviceroster.Sign(deviceroster.Entry{
		UserScope: UserID, Kind: deviceroster.KindGenesis,
		DeviceID: deviceID, DeviceKind: deviceroster.DeviceKindCLI,
		SigningPub: pub, SealingPub: sealing.PublicKey().Bytes(), Signer: deviceID,
	}, signing)
	if err != nil {
		t.Fatal(err)
	}
	user, err := deviceroster.Verify(UserID, []deviceroster.Record{userRec}, nil)
	if err != nil {
		t.Fatal(err)
	}
	d := &Device{id: deviceID, sealing: sealing, user: user, orgs: map[string]*orgroster.Roster{}, keys: map[string][]byte{}}
	for i, orgID := range organizationIDs {
		d.orgs[orgID] = foundOrganization(t, orgID, user, deviceID, signing)
		key := bytes.Repeat([]byte{byte(i + 5)}, contentkey.KeySize)
		d.keys[orgID] = key
		d.wraps = append(d.wraps, wrapFor(t, key, orgID, deviceID, sealing, signing))
	}
	return d
}

func foundOrganization(t testing.TB, orgID string, user *deviceroster.Roster, deviceID string, signing ed25519.PrivateKey) *orgroster.Roster {
	t.Helper()
	root := user.GenesisHash()
	rec, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: orgID, Kind: orgroster.KindFound,
		Subject:      orgroster.Subject{UserID: UserID, Role: orgroster.RoleAdmin, RosterRoot: root[:]},
		SignerUserID: UserID, SignerDeviceID: deviceID,
	}, signing)
	if err != nil {
		t.Fatal(err)
	}
	roster, err := orgroster.Verify(orgID, []orgroster.Record{rec}, nil, orgroster.UserRostersFunc(func(string, [32]byte) (*deviceroster.Roster, error) {
		return user, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	return roster
}

func wrapFor(t testing.TB, key []byte, orgID, deviceID string, sealing *ecdh.PrivateKey, signing ed25519.PrivateKey) *pb.ContentKeyWrap {
	t.Helper()
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: orgID, Version: 1}
	wrap, err := contentkey.Wrap(key, ref, deviceID, sealing.PublicKey().Bytes(), deviceID, signing)
	if err != nil {
		t.Fatal(err)
	}
	return &pb.ContentKeyWrap{
		KeyRef:            &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope(wrap.Ref.ScopeKind), ScopeId: wrap.Ref.ScopeID, KeyVersion: wrap.Ref.Version},
		RecipientDeviceId: wrap.RecipientDeviceID,
		SignerDeviceId:    wrap.SignerDeviceID,
		WrapBox:           bytes.Clone(wrap.Box),
		Signature:         bytes.Clone(wrap.Signature),
	}
}

// Wraps returns the content-key wraps a KeyServer serves for this device.
func (d *Device) Wraps() []*pb.ContentKeyWrap { return d.wraps }

// Remote returns a RemoteClient for url whose content-key cache holds this
// device's keys. url must serve d.Wraps through a KeyServer.
func (d *Device) Remote(t testing.TB, url string) *cloudrpc.RemoteClient {
	t.Helper()
	remote := cloudrpc.NewRemote(url, "tok", nil)
	cache, err := remote.NewContentKeys(
		cloudrpc.ContentKeyDevice{ID: d.id, SealingKey: d.sealing},
		cloudrpc.ContentKeyRosters{User: d.user, Organizations: d.orgs, Members: map[string]*deviceroster.Roster{UserID: d.user}},
	)
	if err != nil {
		t.Fatalf("NewContentKeys: %v", err)
	}
	if err := cache.Refresh(context.Background()); err != nil {
		t.Fatalf("content keys refresh: %v", err)
	}
	return remote
}

// OpenTrigger reads the content of a trigger body sealed for orgID: its name,
// prompt template, skill name and gate script, as the daemon would see them.
func (d *Device) OpenTrigger(orgID string, body *pb.SealedBody) (*pb.Trigger, error) {
	return Open(d, &pb.Trigger{
		OrganizationId: orgID,
		Launch:         &pb.TriggerLaunchSettings{},
		Gate:           &pb.TriggerGate{},
		SealedBody:     body,
	}, "organization_id")
}

// Open returns msg with the sealed body it carries opened under the key of
// msg's organization_id, as the daemon that receives it would read it.
// identityFields are the header fields the sender bound into the seal.
func Open[T any, M envelope.Message[T]](d *Device, msg M, identityFields ...string) (*T, error) {
	orgField := msg.ProtoReflect().Descriptor().Fields().ByName("organization_id")
	if orgField == nil {
		return nil, fmt.Errorf("%s carries no organization_id", msg.ProtoReflect().Descriptor().FullName())
	}
	orgID := msg.ProtoReflect().Get(orgField).String()
	key, ok := d.keys[orgID]
	if !ok {
		return nil, fmt.Errorf("device holds no key for organization %q", orgID)
	}
	return envelope.Open(msg, identityFields, keyOpener{key: key})
}

// SealTrigger returns tr as the orchestrator stores it: its content sealed
// under its organization's key, which this device must hold.
func (d *Device) SealTrigger(tr *pb.Trigger) (*pb.Trigger, error) {
	key, ok := d.keys[tr.GetOrganizationId()]
	if !ok {
		return nil, fmt.Errorf("device holds no key for organization %q", tr.GetOrganizationId())
	}
	ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: tr.GetOrganizationId(), KeyVersion: 1}
	return envelope.Seal(tr, ref, []string{"organization_id"}, keySealer{key: key})
}

type keySealer struct{ key []byte }

func (s keySealer) Seal(ref *pb.ContentKeyRef, aad, body []byte) (*pb.SealedBody, error) {
	keyRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()), ScopeID: ref.GetScopeId(), Version: ref.GetKeyVersion()}
	sealed, err := contentkey.Seal(s.key, keyRef, aad, body)
	if err != nil {
		return nil, err
	}
	return &pb.SealedBody{KeyRef: proto.CloneOf(ref), Salt: sealed.Salt, Ciphertext: sealed.Ciphertext}, nil
}

type keyOpener struct{ key []byte }

func (o keyOpener) Open(body *pb.SealedBody, aad []byte) ([]byte, error) {
	ref := body.GetKeyRef()
	return contentkey.Open(o.key, contentkey.Sealed{
		Ref:        contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()), ScopeID: ref.GetScopeId(), Version: ref.GetKeyVersion()},
		Salt:       body.GetSalt(),
		Ciphertext: body.GetCiphertext(),
	}, aad)
}

// KeyServer serves the content-key reads a Device's RemoteClient makes. Embed
// it in a fake orchestrator in place of the Unimplemented handler.
type KeyServer struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler

	Wraps []*pb.ContentKeyWrap
}

// ListContentKeyWraps returns the wraps for the requested device and scope.
func (s KeyServer) ListContentKeyWraps(_ context.Context, req *connect.Request[pb.ListContentKeyWrapsRequest]) (*connect.Response[pb.ListContentKeyWrapsResponse], error) {
	var wraps []*pb.ContentKeyWrap
	for _, w := range s.Wraps {
		if w.GetRecipientDeviceId() != req.Msg.GetRecipientDeviceId() {
			continue
		}
		if req.Msg.GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_UNSPECIFIED &&
			(w.GetKeyRef().GetScopeKind() != req.Msg.GetScopeKind() || w.GetKeyRef().GetScopeId() != req.Msg.GetScopeId()) {
			continue
		}
		wraps = append(wraps, w)
	}
	return connect.NewResponse(&pb.ListContentKeyWrapsResponse{Wraps: wraps}), nil
}

// GetContentKeyRotationState reports version 1 current with no rotation due.
func (KeyServer) GetContentKeyRotationState(context.Context, *connect.Request[pb.GetContentKeyRotationStateRequest]) (*connect.Response[pb.GetContentKeyRotationStateResponse], error) {
	return connect.NewResponse(&pb.GetContentKeyRotationStateResponse{LatestKeyVersion: 1}), nil
}
