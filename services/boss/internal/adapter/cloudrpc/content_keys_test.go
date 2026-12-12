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

type spoofedOrgListOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	wraps       []*pb.ContentKeyWrap
	wrapsErr    error
	orgs        []*pb.Organization
	listOrgsErr error
}

func (s *spoofedOrgListOrchestrator) ListContentKeyWraps(_ context.Context, _ *connect.Request[pb.ListContentKeyWrapsRequest]) (*connect.Response[pb.ListContentKeyWrapsResponse], error) {
	if s.wrapsErr != nil {
		return nil, s.wrapsErr
	}
	return connect.NewResponse(&pb.ListContentKeyWrapsResponse{Wraps: s.wraps}), nil
}

func (s *spoofedOrgListOrchestrator) ListOrganizations(_ context.Context, _ *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	if s.listOrgsErr != nil {
		return nil, s.listOrgsErr
	}
	return connect.NewResponse(&pb.ListOrganizationsResponse{Organizations: s.orgs}), nil
}

func (s *spoofedOrgListOrchestrator) GetContentKeyRotationState(_ context.Context, _ *connect.Request[pb.GetContentKeyRotationStateRequest]) (*connect.Response[pb.GetContentKeyRotationStateResponse], error) {
	return connect.NewResponse(&pb.GetContentKeyRotationStateResponse{LatestKeyVersion: 0, IsRotationDue: false}), nil
}

func TestRemoteContentKeysRefusesListOrganizationsDowngrade(t *testing.T) {
	sealing, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	userSigning := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{31}, ed25519.SeedSize))
	roster, devID := contentKeyTestRoster(t, "user-p", userSigning, sealing)
	userKey := bytes.Repeat([]byte{0xab}, contentkey.KeySize)
	userRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user-p", Version: 1}
	wrap, err := contentkey.Wrap(userKey, userRef, devID, sealing.PublicKey().Bytes(), devID, userSigning)
	if err != nil {
		t.Fatal(err)
	}

	server := &spoofedOrgListOrchestrator{wraps: []*pb.ContentKeyWrap{contentKeyTestProto(wrap)}}
	_, handler := bossanovav1connect.NewOrchestratorServiceHandler(server)
	host := httptest.NewServer(handler)
	defer host.Close()

	newKeys := func(t *testing.T) *RemoteContentKeys {
		t.Helper()
		client := NewRemote(host.URL, "token", nil)
		cache, err := client.NewContentKeys(ContentKeyDevice{ID: devID, SealingKey: sealing}, ContentKeyRosters{User: roster})
		if err != nil {
			t.Fatal(err)
		}
		if err := cache.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		return cache
	}

	t.Run("ListOrganizations unimplemented fails closed", func(t *testing.T) {
		server.listOrgsErr = connect.NewError(connect.CodeUnimplemented, errors.New("unimplemented"))
		server.orgs = nil
		cache := newKeys(t)
		res, err := cache.SealingKey(t.Context(), "org-personal")
		if err == nil || res.status == sealingKeyLegacy {
			t.Fatalf("SealingKey = (%+v, %v), want error and non-legacy status", res, err)
		}
	})

	t.Run("omitted organization fails closed", func(t *testing.T) {
		server.listOrgsErr = nil
		server.orgs = []*pb.Organization{}
		cache := newKeys(t)
		res, err := cache.SealingKey(t.Context(), "org-personal")
		if err != nil || res.status != sealingKeyRotationPending {
			t.Fatalf("SealingKey = (%+v, %v), want rotation_pending", res, err)
		}
	})

	t.Run("spoofed is_personal false with zero rotation state fails closed", func(t *testing.T) {
		server.listOrgsErr = nil
		server.wrapsErr = nil
		server.orgs = []*pb.Organization{{Id: "org-personal", IsPersonal: false}}
		cache := newKeys(t)
		res, err := cache.SealingKey(t.Context(), "org-personal")
		if err != nil || res.status != sealingKeyRotationPending {
			t.Fatalf("SealingKey = (%+v, %v), want rotation_pending", res, err)
		}
	})

	t.Run("failed Refresh preserves heldScopes against legacy downgrade", func(t *testing.T) {
		server.listOrgsErr = nil
		server.wrapsErr = nil
		server.orgs = []*pb.Organization{{Id: "org-personal", IsPersonal: false}}
		cache := newKeys(t)
		server.wrapsErr = errors.New("injected wrap failure")
		if err := cache.Refresh(t.Context()); err == nil {
			t.Fatal("Refresh succeeded despite wrapsErr")
		}
		res, err := cache.SealingKey(t.Context(), "org-personal")
		if err != nil || res.status != sealingKeyRotationPending {
			t.Fatalf("SealingKey after failed refresh (is_personal=false) = (%+v, %v), want rotation_pending", res, err)
		}
		server.orgs = []*pb.Organization{{Id: "org-personal", IsPersonal: true}}
		cache.mu.Lock()
		cache.personalOrgs = nil
		cache.mu.Unlock()
		res, err = cache.SealingKey(t.Context(), "org-personal")
		if err != nil || res.status != sealingKeyRotationPending {
			t.Fatalf("SealingKey after failed refresh (is_personal=true) = (%+v, %v), want rotation_pending", res, err)
		}
	})
}

func TestContentKeyRostersRejectsHostedServiceSigner(t *testing.T) {
	rootPriv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, ed25519.SeedSize))
	rootPub := rootPriv.Public().(ed25519.PublicKey)
	rootID, _ := deviceroster.DeviceID(rootPub)
	gwPriv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x22}, ed25519.SeedSize))
	gwPub := gwPriv.Public().(ed25519.PublicKey)
	gwID, _ := deviceroster.DeviceID(gwPub)

	rec0, err := deviceroster.Sign(deviceroster.Entry{
		UserScope:  "user-1",
		Seq:        0,
		Kind:       deviceroster.KindGenesis,
		DeviceID:   rootID,
		DeviceKind: deviceroster.DeviceKindDaemon,
		SigningPub: rootPub,
		CreatedAt:  1,
		Signer:     rootID,
	}, rootPriv)
	if err != nil {
		t.Fatal(err)
	}
	h0 := deviceroster.EntryHash(rec0.Entry)
	rec1, err := deviceroster.Sign(deviceroster.Entry{
		UserScope:  "user-1",
		Seq:        1,
		PrevHash:   h0[:],
		Kind:       deviceroster.KindAdd,
		DeviceID:   gwID,
		DeviceKind: deviceroster.DeviceKindHostedService,
		SigningPub: gwPub,
		SealingPub: bytes.Repeat([]byte{0x33}, deviceroster.SealingKeySize),
		CreatedAt:  2,
		Signer:     rootID,
	}, rootPriv)
	if err != nil {
		t.Fatal(err)
	}
	userRoster, err := deviceroster.Verify("user-1", []deviceroster.Record{rec0, rec1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rosters := ContentKeyRosters{User: userRoster}
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user-1", Version: 1}
	if _, err := rosters.authorize(rootID, ref); err != nil {
		t.Fatalf("daemon signer rejected: %v", err)
	}
	if _, err := rosters.authorize(gwID, ref); err == nil {
		t.Fatal("hosted-service signer unexpectedly authorized")
	}
}

func TestRevokedOrgDevicesSharedHostedService(t *testing.T) {
	gwPriv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x77}, ed25519.SeedSize))
	gwPub := gwPriv.Public().(ed25519.PublicKey)
	gwID, err := deviceroster.DeviceID(gwPub)
	if err != nil {
		t.Fatal(err)
	}
	gwSeal := bytes.Repeat([]byte{0x78}, deviceroster.SealingKeySize)

	buildRoster := func(userID string, seed byte, revokeGW bool) (*deviceroster.Roster, ed25519.PrivateKey, string) {
		priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
		pub := priv.Public().(ed25519.PublicKey)
		devID, err := deviceroster.DeviceID(pub)
		if err != nil {
			t.Fatal(err)
		}
		rec0, err := deviceroster.Sign(deviceroster.Entry{
			UserScope: userID, Seq: 0, Kind: deviceroster.KindGenesis,
			DeviceID: devID, DeviceKind: deviceroster.DeviceKindDaemon,
			SigningPub: pub, SealingPub: bytes.Repeat([]byte{seed}, deviceroster.SealingKeySize),
			CreatedAt: 1, Signer: devID,
		}, priv)
		if err != nil {
			t.Fatal(err)
		}
		h0 := deviceroster.EntryHash(rec0.Entry)
		rec1, err := deviceroster.Sign(deviceroster.Entry{
			UserScope: userID, Seq: 1, PrevHash: h0[:], Kind: deviceroster.KindAdd,
			DeviceID: gwID, DeviceKind: deviceroster.DeviceKindHostedService,
			SigningPub: gwPub, SealingPub: gwSeal, CreatedAt: 2, Signer: devID,
		}, priv)
		if err != nil {
			t.Fatal(err)
		}
		recs := []deviceroster.Record{rec0, rec1}
		if revokeGW {
			h1 := deviceroster.EntryHash(rec1.Entry)
			rec2, err := deviceroster.Sign(deviceroster.Entry{
				UserScope: userID, Seq: 2, PrevHash: h1[:], Kind: deviceroster.KindRevoke,
				DeviceID: gwID, CreatedAt: 3, Signer: devID,
			}, priv)
			if err != nil {
				t.Fatal(err)
			}
			recs = append(recs, rec2)
		}
		r, err := deviceroster.Verify(userID, recs, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r, priv, devID
	}

	aliceRoster, alicePriv, aliceDevID := buildRoster("alice", 0x31, false)
	bobRoster, _, _ := buildRoster("bob", 0x32, true)
	carolRoster, _, carolDevID := buildRoster("carol", 0x33, false)

	aliceRoot := aliceRoster.GenesisHash()
	bobRoot := bobRoster.GenesisHash()
	carolRoot := carolRoster.GenesisHash()
	r0, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-1", Seq: 0, Kind: orgroster.KindFound,
		Subject:   orgroster.Subject{UserID: "alice", Role: orgroster.RoleAdmin, RosterRoot: aliceRoot[:]},
		CreatedAt: 1, SignerUserID: "alice", SignerDeviceID: aliceDevID,
	}, alicePriv)
	if err != nil {
		t.Fatal(err)
	}
	h0 := orgroster.EntryHash(r0.Entry)
	r1, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-1", Seq: 1, PrevHash: h0[:], Kind: orgroster.KindAddMember,
		Subject:   orgroster.Subject{UserID: "bob", Role: orgroster.RoleMember, RosterRoot: bobRoot[:]},
		CreatedAt: 2, SignerUserID: "alice", SignerDeviceID: aliceDevID,
	}, alicePriv)
	if err != nil {
		t.Fatal(err)
	}
	h1 := orgroster.EntryHash(r1.Entry)
	r2, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-1", Seq: 2, PrevHash: h1[:], Kind: orgroster.KindAddMember,
		Subject:   orgroster.Subject{UserID: "carol", Role: orgroster.RoleMember, RosterRoot: carolRoot[:]},
		CreatedAt: 3, SignerUserID: "alice", SignerDeviceID: aliceDevID,
	}, alicePriv)
	if err != nil {
		t.Fatal(err)
	}
	h2 := orgroster.EntryHash(r2.Entry)
	r3, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-1", Seq: 3, PrevHash: h2[:], Kind: orgroster.KindRemoveMember,
		Subject:   orgroster.Subject{UserID: "carol"},
		CreatedAt: 4, SignerUserID: "alice", SignerDeviceID: aliceDevID,
	}, alicePriv)
	if err != nil {
		t.Fatal(err)
	}

	members := map[string]*deviceroster.Roster{
		"alice": aliceRoster,
		"bob":   bobRoster,
		"carol": carolRoster,
	}
	org, err := orgroster.Verify("org-1", []orgroster.Record{r0, r1, r2, r3}, nil, orgroster.UserRostersFunc(func(uid string, root [32]byte) (*deviceroster.Roster, error) {
		return members[uid], nil
	}))
	if err != nil {
		t.Fatal(err)
	}

	rc := &RemoteContentKeys{
		rosters: ContentKeyRosters{
			Organizations: map[string]*orgroster.Roster{"org-1": org},
			Members:       members,
		},
	}
	revoked, ok := rc.revokedOrgDevices("org-1")
	if !ok {
		t.Fatal("revokedOrgDevices invalid")
	}
	if len(revoked) != 1 || revoked[0] != carolDevID {
		t.Fatalf("revokedOrgDevices = %v, want [%s] (excluding active shared gateway %s)", revoked, carolDevID, gwID)
	}

	// When alice also revokes gwID, no active member keeps gwID active, so gwID must be revoked.
	aliceRevoked, _, _ := buildRoster("alice", 0x31, true)
	rc.rosters.Members["alice"] = aliceRevoked
	revokedAll, ok := rc.revokedOrgDevices("org-1")
	if !ok {
		t.Fatal("revokedOrgDevices invalid after all revoked")
	}
	seenGW, seenCarol := false, false
	for _, id := range revokedAll {
		if id == gwID {
			seenGW = true
		}
		if id == carolDevID {
			seenCarol = true
		}
	}
	if !seenGW || !seenCarol || len(revokedAll) != 2 {
		t.Fatalf("revokedOrgDevices after all revoked = %v, want [%s, %s]", revokedAll, carolDevID, gwID)
	}
}

func TestRevokedOrgDevicesKeepsHostedServiceWithMismatchedSealingKey(t *testing.T) {
	gwPriv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x77}, ed25519.SeedSize))
	gwPub := gwPriv.Public().(ed25519.PublicKey)
	gwID, err := deviceroster.DeviceID(gwPub)
	if err != nil {
		t.Fatal(err)
	}
	genuineSeal := bytes.Repeat([]byte{0x78}, deviceroster.SealingKeySize)
	rogueSeal := bytes.Repeat([]byte{0x79}, deviceroster.SealingKeySize)

	aliceSeal, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x41}, 32))
	if err != nil {
		t.Fatal(err)
	}
	buildRoster := func(userID string, seed byte, ownSeal, gwSeal []byte, revokeGW bool) (*deviceroster.Roster, ed25519.PrivateKey, string) {
		priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
		pub := priv.Public().(ed25519.PublicKey)
		devID, err := deviceroster.DeviceID(pub)
		if err != nil {
			t.Fatal(err)
		}
		rec0, err := deviceroster.Sign(deviceroster.Entry{
			UserScope: userID, Seq: 0, Kind: deviceroster.KindGenesis,
			DeviceID: devID, DeviceKind: deviceroster.DeviceKindDaemon,
			SigningPub: pub, SealingPub: ownSeal, CreatedAt: 1, Signer: devID,
		}, priv)
		if err != nil {
			t.Fatal(err)
		}
		h0 := deviceroster.EntryHash(rec0.Entry)
		rec1, err := deviceroster.Sign(deviceroster.Entry{
			UserScope: userID, Seq: 1, PrevHash: h0[:], Kind: deviceroster.KindAdd,
			DeviceID: gwID, DeviceKind: deviceroster.DeviceKindHostedService,
			SigningPub: gwPub, SealingPub: gwSeal, CreatedAt: 2, Signer: devID,
		}, priv)
		if err != nil {
			t.Fatal(err)
		}
		recs := []deviceroster.Record{rec0, rec1}
		if revokeGW {
			h1 := deviceroster.EntryHash(rec1.Entry)
			rec2, err := deviceroster.Sign(deviceroster.Entry{
				UserScope: userID, Seq: 2, PrevHash: h1[:], Kind: deviceroster.KindRevoke,
				DeviceID: gwID, CreatedAt: 3, Signer: devID,
			}, priv)
			if err != nil {
				t.Fatal(err)
			}
			recs = append(recs, rec2)
		}
		r, err := deviceroster.Verify(userID, recs, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r, priv, devID
	}

	aliceRoster, alicePriv, aliceDevID := buildRoster("alice", 0x41, aliceSeal.PublicKey().Bytes(), genuineSeal, false)
	bobRoster, _, _ := buildRoster("bob", 0x42, bytes.Repeat([]byte{0x42}, deviceroster.SealingKeySize), rogueSeal, true)

	aliceRoot := aliceRoster.GenesisHash()
	bobRoot := bobRoster.GenesisHash()
	r0, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-1", Seq: 0, Kind: orgroster.KindFound,
		Subject:   orgroster.Subject{UserID: "alice", Role: orgroster.RoleAdmin, RosterRoot: aliceRoot[:]},
		CreatedAt: 1, SignerUserID: "alice", SignerDeviceID: aliceDevID,
	}, alicePriv)
	if err != nil {
		t.Fatal(err)
	}
	h0 := orgroster.EntryHash(r0.Entry)
	r1, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-1", Seq: 1, PrevHash: h0[:], Kind: orgroster.KindAddMember,
		Subject:   orgroster.Subject{UserID: "bob", Role: orgroster.RoleMember, RosterRoot: bobRoot[:]},
		CreatedAt: 2, SignerUserID: "alice", SignerDeviceID: aliceDevID,
	}, alicePriv)
	if err != nil {
		t.Fatal(err)
	}
	members := map[string]*deviceroster.Roster{"alice": aliceRoster, "bob": bobRoster}
	org, err := orgroster.Verify("org-1", []orgroster.Record{r0, r1}, nil, orgroster.UserRostersFunc(func(uid string, root [32]byte) (*deviceroster.Roster, error) {
		return members[uid], nil
	}))
	if err != nil {
		t.Fatal(err)
	}

	orgKey := bytes.Repeat([]byte{0xaa}, contentkey.KeySize)
	orgRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 1}
	aliceWrap, err := contentkey.Wrap(orgKey, orgRef, aliceDevID, aliceSeal.PublicKey().Bytes(), aliceDevID, alicePriv)
	if err != nil {
		t.Fatal(err)
	}
	rogueWrap, err := contentkey.Wrap(orgKey, orgRef, gwID, rogueSeal, aliceDevID, alicePriv)
	if err != nil {
		t.Fatal(err)
	}

	server := &sealingKeyMismatchServer{
		wrapsByDevice: map[string][]*pb.ContentKeyWrap{
			aliceDevID: {wireWrapFromWrappedKey(aliceWrap)},
			gwID:       {wireWrapFromWrappedKey(rogueWrap)},
		},
	}
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(server)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	host := httptest.NewServer(mux)
	defer host.Close()

	client := NewRemote(host.URL, "token", nil)
	rc, err := client.NewContentKeys(ContentKeyDevice{ID: aliceDevID, SealingKey: aliceSeal}, ContentKeyRosters{
		User:          aliceRoster,
		Organizations: map[string]*orgroster.Roster{"org-1": org},
		Members:       members,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rc.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}

	revoked, ok := rc.revokedOrgDevices("org-1")
	if !ok || len(revoked) != 1 || revoked[0] != gwID {
		t.Fatalf("revokedOrgDevices = (%v, %t), want [%s]", revoked, ok, gwID)
	}
	res, err := rc.teamSealingKey(t.Context(), "org-1")
	if err != nil {
		t.Fatalf("teamSealingKey: %v", err)
	}
	if res.status != sealingKeyRotationPending {
		t.Fatalf("teamSealingKey status = %v, want sealingKeyRotationPending when revoked hosted-service sealing key mismatches", res.status)
	}
}

type sealingKeyMismatchServer struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	wrapsByDevice map[string][]*pb.ContentKeyWrap
}

func (s *sealingKeyMismatchServer) ListContentKeyWraps(_ context.Context, req *connect.Request[pb.ListContentKeyWrapsRequest]) (*connect.Response[pb.ListContentKeyWrapsResponse], error) {
	return connect.NewResponse(&pb.ListContentKeyWrapsResponse{
		Wraps: s.wrapsByDevice[req.Msg.GetRecipientDeviceId()],
	}), nil
}

func (s *sealingKeyMismatchServer) GetContentKeyRotationState(context.Context, *connect.Request[pb.GetContentKeyRotationStateRequest]) (*connect.Response[pb.GetContentKeyRotationStateResponse], error) {
	return connect.NewResponse(&pb.GetContentKeyRotationStateResponse{LatestKeyVersion: 1, IsRotationDue: false}), nil
}

func wireWrapFromWrappedKey(w contentkey.WrappedKey) *pb.ContentKeyWrap {
	return &pb.ContentKeyWrap{
		KeyRef: &pb.ContentKeyRef{
			ScopeKind:  pb.ContentKeyScope(w.Ref.ScopeKind),
			ScopeId:    w.Ref.ScopeID,
			KeyVersion: w.Ref.Version,
		},
		RecipientDeviceId: w.RecipientDeviceID,
		SignerDeviceId:    w.SignerDeviceID,
		WrapBox:           w.Box,
		Signature:         w.Signature,
	}
}
