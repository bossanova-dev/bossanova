package server

import (
	"bytes"
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

type resetRosterDevices struct {
	RosterDevices
	reset    core.Reset
	trusted  []string
	trustErr error
	pending  bool
}

func (r *resetRosterDevices) Devices(context.Context) (deviceroster.RosterDetails, error) {
	status := deviceroster.Status{State: deviceroster.NotMember}
	if r.pending {
		reset := r.reset
		status = deviceroster.Status{State: deviceroster.ResetPending, PendingReset: &reset}
	}
	return deviceroster.RosterDetails{Status: status, Devices: []deviceroster.DeviceDetails{{Device: core.Device{ID: "new-browser", Kind: core.DeviceKindBrowser, SealingPub: bytes.Repeat([]byte{7}, core.SealingKeySize), Pending: r.pending}}}}, nil
}

func (r *resetRosterDevices) TrustReset(_ context.Context, fingerprint string) (core.Reset, error) {
	r.trusted = append(r.trusted, fingerprint)
	if r.trustErr != nil {
		return core.Reset{}, r.trustErr
	}
	return r.reset, nil
}

func TestTrustRosterResetAndPendingList_DeviceRoster_AC302004(t *testing.T) {
	reset := core.Reset{Seq: 4, CreatedAt: 1765800000, DeviceKind: core.DeviceKindBrowser, Fingerprint: "ABCD-EFGH-IJKL-MNOP"}
	roster := &resetRosterDevices{reset: reset, pending: true}
	h := newOperatorMergeHarness(t, headPin)
	h.srv.rosterDevices = roster
	ctx := context.Background()

	operator := serveGated(t, h, domain.CallerPrincipal{Kind: domain.CallerOperator}, nil)
	list, err := operator.ListRosterDevices(ctx, connect.NewRequest(&pb.ListRosterDevicesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	msg := list.Msg
	if msg.GetMembershipStatus() != deviceroster.ResetPending || msg.GetPendingResetSeq() != 4 || msg.GetPendingResetFingerprint() != reset.Fingerprint ||
		msg.GetPendingResetDeviceKind() != "browser" || !msg.GetPendingResetAt().AsTime().Equal(time.Unix(1765800000, 0)) {
		t.Fatalf("list = %+v", msg)
	}
	if len(msg.GetDevices()) != 1 || !msg.GetDevices()[0].GetIsPending() || msg.GetDevices()[0].GetIsActive() {
		t.Fatalf("devices = %+v", msg.GetDevices())
	}

	if _, err := operator.TrustRosterReset(ctx, connect.NewRequest(&pb.TrustRosterResetRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("empty fingerprint code = %v", connect.CodeOf(err))
	}
	roster.trustErr = deviceroster.ErrResetFingerprintMismatch
	if _, err := operator.TrustRosterReset(ctx, connect.NewRequest(&pb.TrustRosterResetRequest{Fingerprint: "WRONG"})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("wrong fingerprint code = %v", connect.CodeOf(err))
	}
	roster.trustErr = nil
	resp, err := operator.TrustRosterReset(ctx, connect.NewRequest(&pb.TrustRosterResetRequest{Fingerprint: reset.Fingerprint}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Msg.GetHeadSeq() != 4 || !resp.Msg.GetResetAt().AsTime().Equal(time.Unix(1765800000, 0)) {
		t.Fatalf("trust response = %+v", resp.Msg)
	}
	if got := roster.trusted; len(got) != 2 || got[1] != reset.Fingerprint {
		t.Fatalf("trusted fingerprints = %v", got)
	}

	// A pending reset never falls back to legacy local approval.
	if err := h.srv.refuseLegacyApproval(ctx); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("legacy approval under a pending reset = %v, want FailedPrecondition", err)
	}
}

func TestTrustRosterResetIsOperatorOnly_DeviceRoster_AC302004(t *testing.T) {
	roster := &resetRosterDevices{pending: true}
	h := newOperatorMergeHarness(t, headPin)
	h.srv.rosterDevices = roster
	agent := serveGated(t, h, domain.CallerPrincipal{Kind: domain.CallerAgentChat, AgentSessionID: "agent"}, nil)
	if _, err := agent.TrustRosterReset(context.Background(), connect.NewRequest(&pb.TrustRosterResetRequest{Fingerprint: "ABCD-EFGH-IJKL-MNOP"})); err == nil {
		t.Fatal("agent chat trusted a reset")
	}
	if len(roster.trusted) != 0 {
		t.Fatal("refused caller reached the roster")
	}
}
