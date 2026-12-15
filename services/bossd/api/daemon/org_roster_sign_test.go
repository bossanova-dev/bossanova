package server

import (
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

type organizationSigningCalls struct{ calls int }

func (s *organizationSigningCalls) SignOrganizationEntry(_ context.Context, raw []byte) (orgroster.Record, error) {
	s.calls++
	e, err := orgroster.Decode(raw)
	if err != nil {
		return orgroster.Record{}, err
	}
	return orgroster.Sign(e, ed25519.NewKeyFromSeed(make([]byte, 32)))
}

func (s *organizationSigningCalls) SignViewerStatement(_ context.Context, _ func(string) ([]byte, error)) ([]byte, []byte, error) {
	return nil, nil, nil
}
func TestSignOrganizationRosterEntry_Sessions_AC286401(t *testing.T) {
	entry, err := orgroster.Encode(orgroster.Entry{OrganizationID: "org", Kind: orgroster.KindFound, Subject: orgroster.Subject{UserID: "user", Role: orgroster.RoleAdmin, RosterRoot: make([]byte, 32)}, SignerUserID: "user", SignerDeviceID: "device"})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []domain.CallerKind{domain.CallerOperator, domain.CallerAgentChat, domain.CallerDaemonChild, domain.CallerUnattested} {
		t.Run(string(kind), func(t *testing.T) {
			h := newOperatorMergeHarness(t, headPin)
			signer := &organizationSigningCalls{}
			h.srv.rosterSigner = signer
			c := serveGated(t, h, domain.CallerPrincipal{Kind: kind, AgentSessionID: "agent"}, nil)
			result, err := c.SignOrganizationRosterEntry(t.Context(), connect.NewRequest(&pb.SignOrganizationRosterEntryRequest{UnsignedEntry: entry}))
			if kind != domain.CallerOperator {
				if connect.CodeOf(err) != connect.CodePermissionDenied || signer.calls != 0 {
					t.Fatalf("refused caller reached signer: %v calls %d", err, signer.calls)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			key := ed25519.NewKeyFromSeed(make([]byte, 32))
			if !ed25519.Verify(key.Public().(ed25519.PublicKey), result.Msg.SignedEntry, result.Msg.Signature) {
				t.Fatal("invalid signature")
			}
		})
	}
}

type organizationTrustCalls struct {
	org  string
	head [32]byte
}

func (s *organizationTrustCalls) TrustHead(_ context.Context, org string, head [32]byte) (uint64, error) {
	s.org, s.head = org, head
	return 4, nil
}

func TestTrustOrganizationRosterHeadIsOperatorOnly(t *testing.T) {
	head := make([]byte, 32)
	head[0] = 9
	for _, kind := range []domain.CallerKind{domain.CallerOperator, domain.CallerAgentChat, domain.CallerDaemonChild, domain.CallerUnattested} {
		t.Run(string(kind), func(t *testing.T) {
			h := newOperatorMergeHarness(t, headPin)
			trust := &organizationTrustCalls{}
			h.srv.organizationRosterTrust = trust
			c := serveGated(t, h, domain.CallerPrincipal{Kind: kind, AgentSessionID: "agent"}, nil)
			result, err := c.TrustOrganizationRosterHead(t.Context(), connect.NewRequest(&pb.TrustOrganizationRosterHeadRequest{OrganizationId: "org", EntryHash: head}))
			if kind != domain.CallerOperator {
				if connect.CodeOf(err) != connect.CodePermissionDenied || trust.org != "" {
					t.Fatalf("refused caller reached trust: %v", err)
				}
				return
			}
			if err != nil || result.Msg.Seq != 4 || trust.org != "org" || trust.head != [32]byte(head) {
				t.Fatalf("trust = %v %v %+v", result, err, trust)
			}
			if _, err := c.TrustOrganizationRosterHead(t.Context(), connect.NewRequest(&pb.TrustOrganizationRosterHeadRequest{OrganizationId: "org", EntryHash: head[:8]})); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("short head = %v, want invalid argument", err)
			}
		})
	}
}

type failingOrgSigner struct {
	err error
}

func (s failingOrgSigner) SignOrganizationEntry(context.Context, []byte) (orgroster.Record, error) {
	return orgroster.Record{}, s.err
}

func (s failingOrgSigner) SignViewerStatement(context.Context, func(string) ([]byte, error)) ([]byte, []byte, error) {
	return nil, nil, nil
}

func TestSignOrganizationRosterEntryPreservesUnknownEntryKind(t *testing.T) {
	var seqRaw [8]byte
	binary.BigEndian.PutUint64(seqRaw[:], 1)
	var createdRaw [8]byte
	binary.BigEndian.PutUint64(createdRaw[:], 1700100001)
	prevHash := make([]byte, 32)
	fields := [][]byte{
		{orgroster.EntryVersion},
		[]byte("org"),
		seqRaw[:],
		prevHash,
		[]byte("future_org_kind"),
		[]byte("user"),
		[]byte(orgroster.RoleAdmin),
		nil,
		createdRaw[:],
		[]byte("user"),
		[]byte("device"),
	}
	raw := append([]byte(nil), orgroster.DomainEntry...)
	for _, f := range fields {
		raw = binary.BigEndian.AppendUint32(raw, uint32(len(f)))
		raw = append(raw, f...)
	}

	s := &Server{rosterSigner: &organizationSigningCalls{}}
	_, err := s.SignOrganizationRosterEntry(t.Context(), connect.NewRequest(&pb.SignOrganizationRosterEntryRequest{UnsignedEntry: raw}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("SignOrganizationRosterEntry(unknown org kind) code = %v, want CodeFailedPrecondition (err=%v)", connect.CodeOf(err), err)
	}
	if !errors.Is(err, orgroster.ErrUnknownEntryKind) {
		t.Fatalf("SignOrganizationRosterEntry(unknown org kind) err = %v, want orgroster.ErrUnknownEntryKind", err)
	}

	validEntry, err := orgroster.Encode(orgroster.Entry{
		OrganizationID: "org",
		Kind:           orgroster.KindFound,
		Subject:        orgroster.Subject{UserID: "user", Role: orgroster.RoleAdmin, RosterRoot: make([]byte, 32)},
		SignerUserID:   "user",
		SignerDeviceID: "device",
	})
	if err != nil {
		t.Fatal(err)
	}
	s.rosterSigner = failingOrgSigner{err: fmt.Errorf("%w: unknown kind %q", core.ErrUnknownEntryKind, "future_device_kind")}
	_, err = s.SignOrganizationRosterEntry(t.Context(), connect.NewRequest(&pb.SignOrganizationRosterEntryRequest{UnsignedEntry: validEntry}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !errors.Is(err, core.ErrUnknownEntryKind) {
		t.Fatalf("SignOrganizationRosterEntry(unknown device kind) err = %v (code %v), want CodeFailedPrecondition wrapping core.ErrUnknownEntryKind", err, connect.CodeOf(err))
	}
}
