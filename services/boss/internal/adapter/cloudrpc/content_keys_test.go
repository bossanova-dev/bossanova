package cloudrpc

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/99designs/keyring"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

type contentKeysTestServer struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	pages    [][]*pb.ContentKeyWrap
	calls    int
	deviceID string
}

func (s *contentKeysTestServer) ListContentKeyWraps(_ context.Context, req *connect.Request[pb.ListContentKeyWrapsRequest]) (*connect.Response[pb.ListContentKeyWrapsResponse], error) {
	if req.Msg.RecipientDeviceId != s.deviceID {
		return nil, connect.NewError(connect.CodePermissionDenied, nil)
	}
	page := 0
	if req.Msg.PageToken == "next" {
		page = 1
	}
	s.calls++
	resp := &pb.ListContentKeyWrapsResponse{Wraps: s.pages[page]}
	if page+1 < len(s.pages) {
		resp.NextPageToken = "next"
	}
	return connect.NewResponse(resp), nil
}

func contentKeyTestRoster(t *testing.T, scope string, signing ed25519.PrivateKey, sealing *ecdh.PrivateKey) (*deviceroster.Roster, string) {
	t.Helper()
	pub := signing.Public().(ed25519.PublicKey)
	id, err := deviceroster.DeviceID(pub)
	if err != nil {
		t.Fatal(err)
	}
	record, err := deviceroster.Sign(deviceroster.Entry{UserScope: scope, Kind: deviceroster.KindGenesis, DeviceID: id, DeviceKind: deviceroster.DeviceKindCLI, SigningPub: pub, SealingPub: sealing.PublicKey().Bytes(), Signer: id}, signing)
	if err != nil {
		t.Fatal(err)
	}
	roster, err := deviceroster.Verify(scope, []deviceroster.Record{record}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return roster, id
}

func contentKeyTestProto(w contentkey.WrappedKey) *pb.ContentKeyWrap {
	return &pb.ContentKeyWrap{KeyRef: &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope(w.Ref.ScopeKind), ScopeId: w.Ref.ScopeID, KeyVersion: w.Ref.Version}, RecipientDeviceId: w.RecipientDeviceID, SignerDeviceId: w.SignerDeviceID, WrapBox: bytes.Clone(w.Box), Signature: bytes.Clone(w.Signature)}
}

func TestRemoteContentKeysUnwrap(t *testing.T) {
	signing := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{3}, ed25519.SeedSize))
	sealing, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	roster, id := contentKeyTestRoster(t, "user", signing, sealing)
	key := bytes.Repeat([]byte{7}, contentkey.KeySize)
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user", Version: 1}
	wrap, err := contentkey.Wrap(key, ref, id, sealing.PublicKey().Bytes(), id, signing)
	if err != nil {
		t.Fatal(err)
	}
	server := &contentKeysTestServer{pages: [][]*pb.ContentKeyWrap{nil, {contentKeyTestProto(wrap)}}, deviceID: id}
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(server)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	host := httptest.NewServer(mux)
	defer host.Close()
	cache, err := NewRemote(host.URL, "token", nil).NewContentKeys(ContentKeyDevice{ID: id, SealingKey: sealing}, ContentKeyRosters{User: roster})
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, ok := cache.Get(ref)
	if !ok || !bytes.Equal(got, key) || server.calls != 2 {
		t.Fatalf("key=%x, found=%v, pages=%d", got, ok, server.calls)
	}
	got[0] = 0
	if fresh, _ := cache.Get(ref); !bytes.Equal(fresh, key) {
		t.Fatal("caller changed cached key")
	}
	server.pages = [][]*pb.ContentKeyWrap{{contentKeyTestProto(wrap)}}
	server.pages[0][0].Signature[0] ^= 1
	if err := cache.Refresh(context.Background()); err == nil {
		t.Fatal("forged signature accepted")
	}
	if _, ok := cache.Get(ref); ok {
		t.Fatal("failed refresh retained usable cache")
	}
	server.pages[0][0] = contentKeyTestProto(wrap)
	server.pages[0][0].SignerDeviceId = "unlisted-device"
	if err := cache.Refresh(context.Background()); err == nil {
		t.Fatal("unknown signer accepted")
	}
}

func TestRemoteContentKeysOrganizationSigner(t *testing.T) {
	sealing, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	adminKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{8}, ed25519.SeedSize))
	memberKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, ed25519.SeedSize))
	admin, adminID := contentKeyTestRoster(t, "admin", adminKey, sealing)
	member, memberID := contentKeyTestRoster(t, "user", memberKey, sealing)
	adminRoot := admin.GenesisHash()
	found, err := orgroster.Sign(orgroster.Entry{OrganizationID: "org", Kind: orgroster.KindFound, Subject: orgroster.Subject{UserID: "admin", Role: orgroster.RoleAdmin, RosterRoot: adminRoot[:]}, SignerUserID: "admin", SignerDeviceID: adminID}, adminKey)
	if err != nil {
		t.Fatal(err)
	}
	memberRoot := member.GenesisHash()
	previous := orgroster.EntryHash(found.Entry)
	add, err := orgroster.Sign(orgroster.Entry{OrganizationID: "org", Seq: 1, PrevHash: previous[:], Kind: orgroster.KindAddMember, Subject: orgroster.Subject{UserID: "user", Role: orgroster.RoleMember, RosterRoot: memberRoot[:]}, SignerUserID: "admin", SignerDeviceID: adminID}, adminKey)
	if err != nil {
		t.Fatal(err)
	}
	org, err := orgroster.Verify("org", []orgroster.Record{found, add}, nil, orgroster.UserRostersFunc(func(userID string, root [32]byte) (*deviceroster.Roster, error) {
		if userID == "admin" && root == adminRoot {
			return admin, nil
		}
		return nil, errors.New("unknown user roster")
	}))
	if err != nil {
		t.Fatal(err)
	}
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org", Version: 1}
	key := bytes.Repeat([]byte{7}, contentkey.KeySize)
	wrap, err := contentkey.Wrap(key, ref, memberID, sealing.PublicKey().Bytes(), adminID, adminKey)
	if err != nil {
		t.Fatal(err)
	}
	server := &contentKeysTestServer{pages: [][]*pb.ContentKeyWrap{{contentKeyTestProto(wrap)}}, deviceID: memberID}
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(server)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	host := httptest.NewServer(mux)
	defer host.Close()
	rosters := ContentKeyRosters{User: member, Organizations: map[string]*orgroster.Roster{"org": org}, Members: map[string]*deviceroster.Roster{"admin": admin, "user": member}}
	cache, err := NewRemote(host.URL, "token", nil).NewContentKeys(ContentKeyDevice{ID: memberID, SealingKey: sealing}, rosters)
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, ok := cache.Get(ref); !ok || !bytes.Equal(got, key) {
		t.Fatal("admin's wrap was not opened")
	}

	previous = orgroster.EntryHash(add.Entry)
	removed, err := orgroster.Sign(orgroster.Entry{OrganizationID: "org", Seq: 2, PrevHash: previous[:], Kind: orgroster.KindRemoveMember, Subject: orgroster.Subject{UserID: "user"}, SignerUserID: "admin", SignerDeviceID: adminID}, adminKey)
	if err != nil {
		t.Fatal(err)
	}
	removedRoster, err := orgroster.Verify("org", []orgroster.Record{found, add, removed}, nil, orgroster.UserRostersFunc(func(string, [32]byte) (*deviceroster.Roster, error) { return admin, nil }))
	if err != nil {
		t.Fatal(err)
	}
	removedTrust := rosters
	removedTrust.Organizations = map[string]*orgroster.Roster{"org": removedRoster}
	if err := cache.SetRosters(removedTrust); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.Get(ref); ok {
		t.Fatal("removed member retained cached organization key")
	}
	if err := cache.Refresh(t.Context()); err == nil {
		t.Fatal("removed member accepted an organization wrap")
	}
	if err := cache.SetRosters(rosters); err != nil {
		t.Fatal(err)
	}
	wrap, err = contentkey.Wrap(key, ref, memberID, sealing.PublicKey().Bytes(), memberID, memberKey)
	if err != nil {
		t.Fatal(err)
	}
	server.pages = [][]*pb.ContentKeyWrap{{contentKeyTestProto(wrap)}}
	if err := cache.Refresh(context.Background()); err == nil {
		t.Fatal("non-admin member authorized to wrap an org key")
	}
	if err := cache.SetRosters(ContentKeyRosters{}); err == nil {
		t.Fatal("empty trust accepted")
	}
	if _, ok := cache.Get(ref); ok {
		t.Fatal("invalidated roster retained key")
	}
}

func TestLoadContentKeyDevice(t *testing.T) {
	ring := keyring.NewArrayKeyring(nil)
	if _, err := LoadContentKeyDevice(ring, "device"); err == nil {
		t.Fatal("missing device key accepted")
	}
	signing := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{5}, ed25519.SeedSize))
	sealing, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(struct {
		SigningKey []byte `json:"signing_key"`
		SealingKey []byte `json:"sealing_key"`
	}{signing, sealing.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	if err := ring.Set(keyring.Item{Key: "device", Data: raw}); err != nil {
		t.Fatal(err)
	}
	device, err := LoadContentKeyDevice(ring, "device")
	if err != nil {
		t.Fatal(err)
	}
	wantID, err := deviceroster.DeviceID(signing.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	if device.ID != wantID || !bytes.Equal(device.SealingKey.Bytes(), sealing.Bytes()) {
		t.Fatal("loaded wrong device identity")
	}
	if err := ring.Set(keyring.Item{Key: "device", Data: []byte(`{"signing_key":"","sealing_key":""}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadContentKeyDevice(ring, "device"); err == nil {
		t.Fatal("invalid device keys accepted")
	}
}

func TestRemoteContentKeysHistoricalSignerRemoved(t *testing.T) {
	current := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{13}, 32))
	prior := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{14}, 32))
	sealing, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ownID, err := deviceroster.DeviceID(current.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	priorID, err := deviceroster.DeviceID(prior.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	genesis, err := deviceroster.Sign(deviceroster.Entry{UserScope: "user", Kind: deviceroster.KindGenesis, DeviceID: ownID, DeviceKind: deviceroster.DeviceKindCLI, SigningPub: current.Public().(ed25519.PublicKey), SealingPub: sealing.PublicKey().Bytes(), Signer: ownID}, current)
	if err != nil {
		t.Fatal(err)
	}
	root := deviceroster.EntryHash(genesis.Entry)
	add, err := deviceroster.Sign(deviceroster.Entry{UserScope: "user", Seq: 1, PrevHash: root[:], Kind: deviceroster.KindAdd, DeviceID: priorID, DeviceKind: deviceroster.DeviceKindCLI, SigningPub: prior.Public().(ed25519.PublicKey), SealingPub: sealing.PublicKey().Bytes(), Signer: ownID}, current)
	if err != nil {
		t.Fatal(err)
	}
	head := deviceroster.EntryHash(add.Entry)
	revoke, err := deviceroster.Sign(deviceroster.Entry{UserScope: "user", Seq: 2, PrevHash: head[:], Kind: deviceroster.KindRevoke, DeviceID: priorID, Signer: ownID}, current)
	if err != nil {
		t.Fatal(err)
	}
	before, err := deviceroster.Verify("user", []deviceroster.Record{genesis, add}, nil)
	if err != nil {
		t.Fatal(err)
	}
	after, err := deviceroster.Verify("user", []deviceroster.Record{genesis, add, revoke}, nil)
	if err != nil {
		t.Fatal(err)
	}
	oldRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user", Version: 1}
	latestRef := oldRef
	latestRef.Version = 2
	oldKey := bytes.Repeat([]byte{31}, 32)
	newKey := bytes.Repeat([]byte{32}, 32)
	oldWrap, err := contentkey.Wrap(oldKey, oldRef, ownID, sealing.PublicKey().Bytes(), priorID, prior)
	if err != nil {
		t.Fatal(err)
	}
	latestWrap, err := contentkey.Wrap(newKey, latestRef, ownID, sealing.PublicKey().Bytes(), ownID, current)
	if err != nil {
		t.Fatal(err)
	}
	server := &contentKeysTestServer{pages: [][]*pb.ContentKeyWrap{{contentKeyTestProto(oldWrap)}}, deviceID: ownID}
	_, handler := bossanovav1connect.NewOrchestratorServiceHandler(server)
	host := httptest.NewServer(handler)
	defer host.Close()
	client := NewRemote(host.URL, "token", nil)
	for _, warm := range []bool{false, true} {
		name := "cold"
		if warm {
			name = "warm"
		}
		t.Run(name, func(t *testing.T) {
			cache, err := client.NewContentKeys(ContentKeyDevice{ID: ownID, SealingKey: sealing}, ContentKeyRosters{User: before})
			if err != nil {
				t.Fatal(err)
			}
			server.pages = [][]*pb.ContentKeyWrap{{contentKeyTestProto(oldWrap)}}
			if warm {
				if err := cache.Refresh(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if err := cache.SetRosters(ContentKeyRosters{User: after}); err != nil {
				t.Fatal(err)
			}
			server.pages = [][]*pb.ContentKeyWrap{{contentKeyTestProto(oldWrap)}, {contentKeyTestProto(latestWrap)}}
			if err := cache.Refresh(t.Context()); err != nil {
				t.Fatalf("historical signer blocked new version: %v", err)
			}
			if got, ok := cache.Get(latestRef); !ok || !bytes.Equal(got, newKey) {
				t.Fatal("new key missing")
			}
			old, known := cache.Get(oldRef)
			if known != warm || warm && !bytes.Equal(old, oldKey) {
				t.Fatal("historical key was learned without trust or lost after verification")
			}
			server.pages[1][0].Signature[0] ^= 1
			if err := cache.Refresh(t.Context()); err == nil {
				t.Fatal("forged latest wrap accepted")
			}
			if _, ok := cache.Get(latestRef); ok {
				t.Fatal("failed latest verification retained usable key")
			}

			server.pages[1][0].Signature[0] ^= 1
			if err := cache.Refresh(t.Context()); err != nil {
				t.Fatal(err)
			}
			other, _ := contentKeyTestRoster(t, "another-account", current, sealing)
			if err := cache.SetRosters(ContentKeyRosters{User: other}); err != nil {
				t.Fatal(err)
			}
			if _, ok := cache.Get(latestRef); ok {
				t.Fatal("account change retained previous account's key")
			}
		})
	}
}
