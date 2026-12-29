package deviceroster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"testing"
	"time"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

type ownerJoinMemStore struct {
	snap domain.DeviceRosterSnapshot
}

func (s *ownerJoinMemStore) Get(context.Context) (domain.DeviceRosterSnapshot, error) {
	return s.snap, nil
}

func (s *ownerJoinMemStore) Set(_ context.Context, snap domain.DeviceRosterSnapshot) error {
	s.snap = snap
	return nil
}

type ownerJoinMemRemote struct {
	records []core.Record
	head    *core.Head
}

func (r *ownerJoinMemRemote) List(_ context.Context, since uint64) (Listing, error) {
	if r.head == nil {
		return Listing{}, nil
	}
	if since > uint64(len(r.records)) {
		return Listing{Head: r.head}, nil
	}
	return Listing{Records: append([]core.Record(nil), r.records[since:]...), Head: r.head}, nil
}

func (r *ownerJoinMemRemote) Append(_ context.Context, rec core.Record, expected *core.Head) error {
	if (expected == nil) != (r.head == nil) {
		return ErrHeadMismatch
	}
	if expected != nil && *expected != *r.head {
		return ErrHeadMismatch
	}
	nextHead, _, err := core.CheckNext("usr_member", r.head, rec)
	if err != nil {
		return err
	}
	r.records = append(r.records, rec)
	h := nextHead
	r.head = &h
	return nil
}

type ownerJoinFakeJoinRemote struct {
	req       JoinRequest
	responded []JoinStep
	completed []string
	listCalls int
}

func (f *ownerJoinFakeJoinRemote) Create(context.Context, string) (JoinRequest, error) {
	return f.req, nil
}
func (f *ownerJoinFakeJoinRemote) List(context.Context) ([]JoinRequest, error) {
	f.listCalls++
	return []JoinRequest{f.req}, nil
}
func (f *ownerJoinFakeJoinRemote) Get(context.Context, string) (JoinRequest, error) {
	return f.req, nil
}
func (f *ownerJoinFakeJoinRemote) Respond(_ context.Context, _ string, step JoinStep) (JoinRequest, error) {
	f.responded = append(f.responded, step)
	switch step.Kind {
	case "commit":
		f.req.Commit = bytes.Clone(step.Value)
		f.req.ApproverSigningPub = bytes.Clone(step.SigningPub)
		f.req.State = "committed"
	case "requester":
		f.req.RequesterNonce = bytes.Clone(step.Value)
	case "approver":
		f.req.ApproverNonce = bytes.Clone(step.Value)
		f.req.State = "revealed"
	case "owner_approval":
		f.req.OwnerApprovalSignature = bytes.Clone(step.Value)
		f.req.OwnerApproverDeviceID = step.DeviceID
	case "deny":
		f.req.State = "canceled"
	}
	return f.req, nil
}
func (f *ownerJoinFakeJoinRemote) Complete(_ context.Context, id string, _ bool) (JoinRequest, error) {
	f.completed = append(f.completed, id)
	f.req.State = "completed"
	return f.req, nil
}

func newTestMemberService(t *testing.T, userID string, seed byte, remote *ownerJoinMemRemote, joinRemote JoinRemote, verifier func(context.Context, string, string, string) (ed25519.PublicKey, error)) (*Service, string) {
	t.Helper()
	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
	pub := priv.Public().(ed25519.PublicKey)
	devID, err := core.DeviceID(pub)
	if err != nil {
		t.Fatalf("DeviceID: %v", err)
	}
	genesisEntry, err := core.Encode(core.Entry{
		UserScope:  userID,
		Seq:        0,
		Kind:       core.KindGenesis,
		DeviceID:   devID,
		DeviceKind: core.DeviceKindDaemon,
		Label:      "member-daemon",
		SigningPub: pub,
		CloudID:    "dmn_1",
		CreatedAt:  1,
		Signer:     devID,
	})
	if err != nil {
		t.Fatalf("Encode genesis: %v", err)
	}
	genesisRec := core.Record{Entry: genesisEntry, Signature: ed25519.Sign(priv, genesisEntry)}
	head, _, err := core.CheckNext(userID, nil, genesisRec)
	if err != nil {
		t.Fatalf("CheckNext genesis: %v", err)
	}
	remote.records = []core.Record{genesisRec}
	remote.head = &head

	svc, err := New(Config{
		UserScope:          userID,
		DaemonID:           "dmn_1",
		IdentityKey:        priv,
		Remote:             remote,
		JoinRemote:         joinRemote,
		Store:              &ownerJoinMemStore{},
		OrgAdminSigningKey: verifier,
	})
	if err != nil {
		t.Fatalf("New service: %v", err)
	}
	if err := svc.Sync(context.Background()); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	return svc, devID
}

func TestOwnerApprovedJoin(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Joining device keypair & payload.
	newPriv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x61}, ed25519.SeedSize))
	newPub := newPriv.Public().(ed25519.PublicKey)
	newDevID, _ := core.DeviceID(newPub)
	encodedPayload, err := core.EncodeJoinPayload(core.JoinPayload{
		RequestID:  "jr-owner-1",
		DeviceKind: core.DeviceKindDaemon,
		SigningPub: newPub,
		Label:      "New Laptop",
	})
	if err != nil {
		t.Fatalf("EncodeJoinPayload: %v", err)
	}

	// Owner's approving device keypair.
	ownerPriv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x62}, ed25519.SeedSize))
	ownerPub := ownerPriv.Public().(ed25519.PublicKey)
	ownerDevID, _ := core.DeviceID(ownerPub)

	nonceA := bytes.Repeat([]byte{0xaa}, core.NonceSize)
	nonceB := bytes.Repeat([]byte{0xbb}, core.NonceSize)
	commitA, _ := core.Commit(nonceA)

	validSig, err := core.SignOwnerApproval(core.OwnerApproval{
		OrganizationID:   "org_1",
		RequesterUserID:  "usr_member",
		RequestID:        "jr-owner-1",
		RequesterPayload: []byte(encodedPayload),
		RequesterNonce:   nonceB,
		ApproverNonce:    nonceA,
		ApproverDeviceID: ownerDevID,
	}, ownerPriv)
	if err != nil {
		t.Fatalf("SignOwnerApproval: %v", err)
	}

	baseReq := JoinRequest{
		ID:                     "jr-owner-1",
		Payload:                encodedPayload,
		DaemonID:               "dmn_new",
		RequesterUserID:        "usr_member",
		State:                  "revealed",
		OrganizationID:         "org_1",
		OwnerApprovalSignature: validSig,
		OwnerApproverDeviceID:  ownerDevID,
		OwnerApproverUserID:    "usr_owner",
		Commit:                 commitA[:],
		ApproverSigningPub:     ownerPub,
		RequesterNonce:         nonceB,
		ApproverNonce:          nonceA,
		ExpiresAt:              time.Now().Add(5 * time.Minute),
	}

	t.Run("valid owner approval appends and completes", func(t *testing.T) {
		remote := &ownerJoinMemRemote{}
		joinRemote := &ownerJoinFakeJoinRemote{req: baseReq}
		svc, _ := newTestMemberService(t, "usr_member", 0x63, remote, joinRemote, func(_ context.Context, orgID, userID, devID string) (ed25519.PublicKey, error) {
			if orgID == "org_1" && userID == "usr_owner" && devID == ownerDevID {
				return ownerPub, nil
			}
			return nil, errors.New("not an active admin device")
		})

		if err := svc.ProcessOwnerApprovedJoin(ctx, baseReq); err != nil {
			t.Fatalf("ProcessOwnerApprovedJoin: %v", err)
		}
		if len(remote.records) != 2 {
			t.Fatalf("roster record count = %d, want 2 (genesis + add)", len(remote.records))
		}
		added, err := core.Decode(remote.records[1].Entry)
		if err != nil {
			t.Fatalf("Decode added entry: %v", err)
		}
		if added.Kind != core.KindAdd || added.DeviceID != newDevID {
			t.Fatalf("added entry = (%s, %s), want (add, %s)", added.Kind, added.DeviceID, newDevID)
		}
		if len(joinRemote.completed) != 1 || joinRemote.completed[0] != "jr-owner-1" {
			t.Fatalf("completed = %v, want [jr-owner-1]", joinRemote.completed)
		}
	})

	t.Run("rejects non-admin or revoked approver device", func(t *testing.T) {
		remote := &ownerJoinMemRemote{}
		joinRemote := &ownerJoinFakeJoinRemote{req: baseReq}
		svc, _ := newTestMemberService(t, "usr_member", 0x64, remote, joinRemote, func(context.Context, string, string, string) (ed25519.PublicKey, error) {
			return nil, errors.New("approver is not an active organization admin or device is revoked")
		})
		if err := svc.ProcessOwnerApprovedJoin(ctx, baseReq); !errors.Is(err, ErrJoin) {
			t.Fatalf("expected ErrJoin for non-admin/revoked device, got %v", err)
		}
		if len(remote.records) != 1 || len(joinRemote.completed) != 0 {
			t.Fatalf("rejected approval must not append or complete")
		}
	})

	t.Run("rejects mismatched payload", func(t *testing.T) {
		tamperedPayload, _ := core.EncodeJoinPayload(core.JoinPayload{
			RequestID:  "jr-owner-1",
			DeviceKind: core.DeviceKindDaemon,
			SigningPub: newPub,
			Label:      "Tampered Label",
		})
		tampered := baseReq
		tampered.Payload = tamperedPayload

		remote := &ownerJoinMemRemote{}
		joinRemote := &ownerJoinFakeJoinRemote{req: tampered}
		svc, _ := newTestMemberService(t, "usr_member", 0x65, remote, joinRemote, func(context.Context, string, string, string) (ed25519.PublicKey, error) {
			return ownerPub, nil
		})
		if err := svc.ProcessOwnerApprovedJoin(ctx, tampered); !errors.Is(err, ErrJoin) {
			t.Fatalf("expected ErrJoin for mismatched payload, got %v", err)
		}
		if len(remote.records) != 1 || len(joinRemote.completed) != 0 {
			t.Fatalf("mismatched payload must not append or complete")
		}
	})

	t.Run("rejects cross-user replay of another member's approval", func(t *testing.T) {
		replayed := baseReq
		replayed.RequesterUserID = "usr_victim"
		remote := &ownerJoinMemRemote{}
		joinRemote := &ownerJoinFakeJoinRemote{req: replayed}
		svc, _ := newTestMemberService(t, "usr_victim", 0x66, remote, joinRemote, func(context.Context, string, string, string) (ed25519.PublicKey, error) {
			return ownerPub, nil
		})
		if err := svc.ProcessOwnerApprovedJoin(ctx, replayed); !errors.Is(err, ErrJoin) {
			t.Fatalf("expected ErrJoin for cross-user replay, got %v", err)
		}
		if len(remote.records) != 1 || len(joinRemote.completed) != 0 {
			t.Fatalf("cross-user replay must not append or complete")
		}
	})

	t.Run("local approver signs owner approval for is_other_user request", func(t *testing.T) {
		otherReq := JoinRequest{
			ID:                 "jr-owner-1",
			Payload:            encodedPayload,
			RequesterUserID:    "usr_member",
			State:              "revealed",
			IsOtherUser:        true,
			OrganizationID:     "org_1",
			Commit:             commitA[:],
			ApproverSigningPub: ownerPub,
			RequesterNonce:     nonceB,
			ApproverNonce:      nonceA,
			ExpiresAt:          time.Now().Add(5 * time.Minute),
		}
		remote := &ownerJoinMemRemote{}
		joinRemote := &ownerJoinFakeJoinRemote{req: otherReq}
		// Build owner's daemon service using ownerPriv as its identity key.
		ownerSvc, ownerID := newTestMemberService(t, "usr_owner", 0x62, remote, joinRemote, nil)
		// ConfirmJoin with scanned payload (skipping interactive SAS wait) on is_other_user.
		if err := ownerSvc.ConfirmJoin(ctx, "jr-owner-1", encodedPayload); err != nil {
			t.Fatalf("owner ConfirmJoin: %v", err)
		}
		// Must post owner_approval step and NOT append to owner's own roster or call Complete.
		if len(remote.records) != 1 {
			t.Fatalf("owner roster records = %d, want 1 (must not append member device to owner roster)", len(remote.records))
		}
		if len(joinRemote.completed) != 0 {
			t.Fatalf("owner ConfirmJoin must not call Complete; got %v", joinRemote.completed)
		}
		if len(joinRemote.responded) != 1 || joinRemote.responded[0].Kind != "owner_approval" || joinRemote.responded[0].DeviceID != ownerID {
			t.Fatalf("unexpected responded steps: %+v", joinRemote.responded)
		}
		if err := core.VerifyOwnerApproval(core.OwnerApproval{
			OrganizationID:   "org_1",
			RequesterUserID:  "usr_member",
			RequestID:        "jr-owner-1",
			RequesterPayload: []byte(encodedPayload),
			RequesterNonce:   nonceB,
			ApproverNonce:    nonceA,
			ApproverDeviceID: ownerID,
		}, joinRemote.responded[0].Value, ownerPub); err != nil {
			t.Fatalf("owner ConfirmJoin signature failed verification: %v", err)
		}
	})

	t.Run("requester advanceJoin trusts verified org-admin approver during SAS handshake", func(t *testing.T) {
		remote := &ownerJoinMemRemote{}
		req := JoinRequest{
			ID:                  "jr-owner-1",
			Payload:             encodedPayload,
			State:               "committed",
			OrganizationID:      "org_1",
			OwnerApproverUserID: "usr_owner",
			Commit:              commitA[:],
			ApproverSigningPub:  ownerPub,
			ExpiresAt:           time.Now().Add(5 * time.Minute),
		}
		joinRemote := &ownerJoinFakeJoinRemote{req: req}
		svc, _ := newTestMemberService(t, "usr_member", 0x67, remote, joinRemote, func(_ context.Context, orgID, userID, devID string) (ed25519.PublicKey, error) {
			if orgID == "org_1" && userID == "usr_owner" && devID == ownerDevID {
				return ownerPub, nil
			}
			return nil, errors.New("not an active admin device")
		})
		svc.saveJoin("jr-owner-1", joinExchange{
			payload: encodedPayload,
			scope:   svc.currentScope(),
			expires: req.ExpiresAt,
		}, false)

		if err := svc.advanceJoin(ctx, "jr-owner-1"); err != nil {
			t.Fatalf("advanceJoin with verified org admin: %v", err)
		}
		if len(joinRemote.responded) != 1 || joinRemote.responded[0].Kind != "requester" {
			t.Fatalf("expected requester nonce submission, got %+v", joinRemote.responded)
		}

		// Owner reveals nonce; next advanceJoin computes SAS code.
		joinRemote.req.ApproverNonce = nonceA
		joinRemote.req.State = "revealed"
		if err := svc.advanceJoin(ctx, "jr-owner-1"); err != nil {
			t.Fatalf("advanceJoin after approver reveal: %v", err)
		}
		own, ok := svc.ownJoin("jr-owner-1", false)
		if !ok || own.code == "" {
			t.Fatalf("expected non-empty SAS code after owner reveal, got %+v", own)
		}
	})

	t.Run("requester advanceJoin rejects unverified org-admin approver", func(t *testing.T) {
		remote := &ownerJoinMemRemote{}
		req := JoinRequest{
			ID:                  "jr-owner-1",
			Payload:             encodedPayload,
			State:               "committed",
			OrganizationID:      "org_1",
			OwnerApproverUserID: "usr_owner",
			Commit:              commitA[:],
			ApproverSigningPub:  ownerPub,
			ExpiresAt:           time.Now().Add(5 * time.Minute),
		}
		joinRemote := &ownerJoinFakeJoinRemote{req: req}
		svc, _ := newTestMemberService(t, "usr_member", 0x68, remote, joinRemote, func(context.Context, string, string, string) (ed25519.PublicKey, error) {
			return nil, errors.New("not an active admin device")
		})
		svc.saveJoin("jr-owner-1", joinExchange{
			payload: encodedPayload,
			scope:   svc.currentScope(),
			expires: req.ExpiresAt,
		}, false)

		if err := svc.advanceJoin(ctx, "jr-owner-1"); !errors.Is(err, ErrJoin) {
			t.Fatalf("expected ErrJoin for untrusted org admin, got %v", err)
		}
		if len(joinRemote.responded) != 0 {
			t.Fatalf("untrusted approver must not receive requester nonce")
		}
	})

	t.Run("idle pollJoins does not list join requests and RecordJoinRequest triggers owner-join check", func(t *testing.T) {
		remote := &ownerJoinMemRemote{}
		joinRemote := &ownerJoinFakeJoinRemote{req: baseReq}
		svc, _ := newTestMemberService(t, "usr_member", 0x69, remote, joinRemote, func(context.Context, string, string, string) (ed25519.PublicKey, error) {
			return ownerPub, nil
		})
		if svc.Status().State != Member {
			t.Fatalf("expected Member state, got %v", svc.Status().State)
		}
		svc.pollJoins(ctx)
		if joinRemote.listCalls != 0 {
			t.Fatalf("idle pollJoins made %d List calls, want 0", joinRemote.listCalls)
		}
		svc.RecordJoinRequest("jr-owner-1")
		select {
		case <-svc.joinCheck:
		default:
			t.Fatal("RecordJoinRequest did not signal joinCheck")
		}
	})
}
