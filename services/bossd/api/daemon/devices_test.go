package server

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	"github.com/recurser/bossalib/contract/daemon/callerorigin"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

type rosterDeviceCalls struct {
	RosterDevices
	began, confirmed, localApproved, denied, revoked int
	recoverySet, recoveryPrepared, recoverySubmitted int
}

func (r *rosterDeviceCalls) BeginJoin(context.Context, string) (string, error) {
	r.began++
	return "012345", nil
}
func (r *rosterDeviceCalls) ConfirmJoin(context.Context, string, string) error {
	r.confirmed++
	return nil
}
func (r *rosterDeviceCalls) ApproveLocalJoin(context.Context, string, string) error {
	r.localApproved++
	return nil
}
func (r *rosterDeviceCalls) DenyJoin(context.Context, string) error {
	r.denied++
	return nil
}
func (r *rosterDeviceCalls) SignRevoke(context.Context, string) error { r.revoked++; return nil }
func (r *rosterDeviceCalls) Devices(context.Context) (deviceroster.RosterDetails, error) {
	return deviceroster.RosterDetails{Devices: []deviceroster.DeviceDetails{{Device: core.Device{ID: "device", Kind: core.DeviceKindBrowser, Active: true}}}}, nil
}
func (r *rosterDeviceCalls) SetRecoveryKey(context.Context, ed25519.PublicKey) error {
	r.recoverySet++
	return nil
}
func (r *rosterDeviceCalls) PrepareRecoveryAdd(context.Context, string) ([]byte, error) {
	r.recoveryPrepared++
	return []byte("entry"), nil
}
func (r *rosterDeviceCalls) SubmitRecoveryAdd(context.Context, core.Record) error {
	r.recoverySubmitted++
	return nil
}
func TestCallerGateRosterDeviceTrustGate_DeviceRoster_AC284901_AC285504(t *testing.T) {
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
				_, e = c.ApproveLocalDeviceJoin(ctx, connect.NewRequest(&pb.ApproveLocalDeviceJoinRequest{Id: "join", RequesterPayload: "payload"}))
				errs = append(errs, e)
				_, e = c.DenyDeviceJoinRequest(ctx, connect.NewRequest(&pb.DenyDeviceJoinRequestRequest{Id: "join"}))
				errs = append(errs, e)
				_, e = c.RevokeRosterDevice(ctx, connect.NewRequest(&pb.RevokeRosterDeviceRequest{DeviceId: "device"}))
				errs = append(errs, e)
				_, e = c.SetRecoveryKey(ctx, connect.NewRequest(&pb.SetRecoveryKeyRequest{PublicKey: make([]byte, 32)}))
				errs = append(errs, e)
				_, e = c.PrepareRecoveryAdd(ctx, connect.NewRequest(&pb.PrepareRecoveryAddRequest{}))
				errs = append(errs, e)
				_, e = c.SubmitRecoveryAdd(ctx, connect.NewRequest(&pb.SubmitRecoveryAddRequest{Entry: []byte("entry")}))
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
				if calls.began != expected || calls.confirmed != expected || calls.localApproved != expected || calls.revoked != expected || calls.recoverySet != expected || calls.recoveryPrepared != expected || calls.recoverySubmitted != expected {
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

func TestLocalDeviceJoinMapsEmailAndOrganizationName(t *testing.T) {
	t.Parallel()
	got := localDeviceJoin(deviceroster.JoinRequest{
		ID:                   "jr-1",
		State:                "pending",
		RequesterDisplayName: "Ada Lovelace",
		RequesterEmail:       "ada@acme.dev",
		RequesterDeviceLabel: "Safari on MacBook",
		IsOtherUser:          true,
		OrganizationName:     "Acme",
	})
	if got.GetRequesterEmail() != "ada@acme.dev" || got.GetOrganizationName() != "Acme" {
		t.Fatalf("localDeviceJoin = (email=%q, org=%q), want (ada@acme.dev, Acme)", got.GetRequesterEmail(), got.GetOrganizationName())
	}
}

var _ RosterDevices = (*deviceroster.Service)(nil)

type waitingRosterDevices struct {
	RosterDevices
	wait deviceroster.ApprovalWait
}

func (r waitingRosterDevices) Devices(context.Context) (deviceroster.RosterDetails, error) {
	return deviceroster.RosterDetails{OwnFingerprint: "OWNF-INGE-RPRI-NTOW", Status: deviceroster.Status{State: deviceroster.NotMember, HasHead: true}, ApprovalWait: r.wait}, nil
}

func TestListRosterDevicesReportsOwnApprovalWait(t *testing.T) {
	wait := deviceroster.ApprovalWait{State: deviceroster.ApprovalWaiting, RequestID: "jr-1", Code: "654321"}
	s := &Server{rosterDevices: waitingRosterDevices{wait: wait}}
	res, err := s.ListRosterDevices(context.Background(), connect.NewRequest(&pb.ListRosterDevicesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	got := res.Msg.GetApprovalWait()
	if got.GetState() != "waiting" || got.GetRequestId() != "jr-1" || got.GetCode() != "654321" || got.GetMessage() != wait.Message() {
		t.Fatalf("approval wait = %+v", got)
	}

	if fp := res.Msg.GetOwnFingerprint(); fp != "OWNF-INGE-RPRI-NTOW" {
		t.Fatalf("own fingerprint outside the roster = %q", fp)
	}

	s.rosterDevices = waitingRosterDevices{}
	res, err = s.ListRosterDevices(context.Background(), connect.NewRequest(&pb.ListRosterDevicesRequest{}))
	if err != nil || res.Msg.ApprovalWait != nil {
		t.Fatalf("no wait: approval_wait = %+v, %v; want unset", res.Msg.ApprovalWait, err)
	}
}

type failingRosterDevices struct {
	RosterDevices
	err error
}

func (r failingRosterDevices) Devices(context.Context) (deviceroster.RosterDetails, error) {
	return deviceroster.RosterDetails{}, r.err
}

func TestDeviceErrorPreservesUnknownEntryKindSentinel(t *testing.T) {
	deviceErr := fmt.Errorf("%w: unknown kind %q", core.ErrUnknownEntryKind, "future_kind")
	mapped := deviceError(deviceErr)
	if connect.CodeOf(mapped) != connect.CodeFailedPrecondition {
		t.Fatalf("deviceError(core.ErrUnknownEntryKind) code = %v, want CodeFailedPrecondition", connect.CodeOf(mapped))
	}
	if !errors.Is(mapped, core.ErrUnknownEntryKind) {
		t.Fatalf("deviceError(core.ErrUnknownEntryKind) did not preserve sentinel: %v", mapped)
	}

	orgErr := fmt.Errorf("%w: unknown kind %q", orgroster.ErrUnknownEntryKind, "future_org_kind")
	mappedOrg := deviceError(orgErr)
	if connect.CodeOf(mappedOrg) != connect.CodeFailedPrecondition {
		t.Fatalf("deviceError(orgroster.ErrUnknownEntryKind) code = %v, want CodeFailedPrecondition", connect.CodeOf(mappedOrg))
	}
	if !errors.Is(mappedOrg, orgroster.ErrUnknownEntryKind) {
		t.Fatalf("deviceError(orgroster.ErrUnknownEntryKind) did not preserve sentinel: %v", mappedOrg)
	}

	s := &Server{rosterDevices: failingRosterDevices{err: deviceErr}}
	_, err := s.ListRosterDevices(context.Background(), connect.NewRequest(&pb.ListRosterDevicesRequest{}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !errors.Is(err, core.ErrUnknownEntryKind) {
		t.Fatalf("ListRosterDevices err = %v (code %v), want CodeFailedPrecondition wrapping core.ErrUnknownEntryKind", err, connect.CodeOf(err))
	}
}
