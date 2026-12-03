package server

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/daemon/callerorigin"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

type rosterDeviceCalls struct {
	RosterDevices
	began, confirmed, revoked int
}

func (r *rosterDeviceCalls) BeginJoin(context.Context, string) (string, error) {
	r.began++
	return "012345", nil
}
func (r *rosterDeviceCalls) ConfirmJoin(context.Context, string, string) error {
	r.confirmed++
	return nil
}
func (r *rosterDeviceCalls) SignRevoke(context.Context, string) error { r.revoked++; return nil }
func TestRosterDeviceTrustGate_DeviceRoster_AC284901(t *testing.T) {
	for _, kind := range []domain.CallerKind{domain.CallerOperator, domain.CallerAgentChat, domain.CallerDaemonChild, domain.CallerUnattested} {
		for _, forwarded := range []bool{false, true} {
			t.Run(string(kind)+map[bool]string{true: " forwarded"}[forwarded], func(t *testing.T) {
				h := newOperatorMergeHarness(t, headPin)
				calls := &rosterDeviceCalls{}
				h.srv.rosterDevices = calls
				p := domain.CallerPrincipal{Kind: kind, AgentSessionID: "test-agent"}
				var origin *callerorigin.Assertion
				if forwarded {
					p = sshdOperator
					origin = &callerorigin.Assertion{Kind: callerorigin.Kind(kind), Host: "remote"}
					if kind == domain.CallerAgentChat {
						origin.Kind = callerorigin.KindAgentChat
						origin.AgentSessionID = "test-agent"
					}
					if kind == domain.CallerDaemonChild {
						origin.Kind = callerorigin.KindDaemonChild
					}
					if kind == domain.CallerUnattested {
						origin.Kind = callerorigin.KindUnattested
					}
				}
				c := serveGated(t, h, p, origin)
				ctx := context.Background()
				_, e := c.BeginDeviceJoinApproval(ctx, connect.NewRequest(&pb.BeginDeviceJoinApprovalRequest{Id: "join"}))
				errs := []error{e}
				_, e = c.ConfirmDeviceJoinApproval(ctx, connect.NewRequest(&pb.ConfirmDeviceJoinApprovalRequest{Id: "join", ScannedPayload: "scan"}))
				errs = append(errs, e)
				_, e = c.RevokeRosterDevice(ctx, connect.NewRequest(&pb.RevokeRosterDeviceRequest{DeviceId: "device"}))
				errs = append(errs, e)
				allowed := kind == domain.CallerOperator
				for _, e := range errs {
					assertDeviceCallResult(t, "roster device trust", allowed, &p, e)
					if !allowed && !strings.Contains(e.Error(), "trusted device") {
						t.Fatalf("refusal does not name device trust: %v", e)
					}
				}
				expected := 0
				if allowed {
					expected = 1
				}
				if calls.began != expected || calls.confirmed != expected || calls.revoked != expected {
					t.Fatalf("refused caller reached trust service: %+v", calls)
				}
			})
		}
	}
}
func TestRosterDeviceUnavailable(t *testing.T) {
	s := &Server{}
	_, err := s.ListRosterDevices(context.Background(), connect.NewRequest(&pb.ListRosterDevicesRequest{}))
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatal(err)
	}
}

var _ RosterDevices = (*deviceroster.Service)(nil)
