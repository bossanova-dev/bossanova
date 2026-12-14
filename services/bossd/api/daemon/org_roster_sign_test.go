package server

import (
	"context"
	"crypto/ed25519"
	"testing"

	"connectrpc.com/connect"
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
