package devices

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var trustResetCalls []*pb.TrustRosterResetRequest

func (s *deviceCommandStub) TrustRosterReset(_ context.Context, r *pb.TrustRosterResetRequest) (*pb.TrustRosterResetResponse, error) {
	trustResetCalls = append(trustResetCalls, r)
	if s.trustResetErr != nil {
		return nil, s.trustResetErr
	}
	return &pb.TrustRosterResetResponse{ResetAt: timestamppb.New(time.Unix(1765800000, 0)), HeadSeq: 3}, nil
}

func TestDevicesListShowsPendingReset_DeviceRoster_AC302005(t *testing.T) {
	s := &deviceCommandStub{list: &pb.ListRosterDevicesResponse{
		OwnDeviceId:             "self",
		MembershipStatus:        "reset_pending",
		PendingResetAt:          timestamppb.New(time.Unix(1765800000, 0)),
		PendingResetSeq:         3,
		PendingResetFingerprint: "ABCD-EFGH-IJKL-MNOP",
		PendingResetDeviceKind:  "browser",
		Devices:                 []*pb.RosterDevice{{DeviceId: "new", Kind: "browser", Fingerprint: "ABCD-EFGH-IJKL-MNOP", IsPending: true}},
	}}
	out, err := executeDevices(s, "", "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"This account's devices were reset on 2025-12-15 12:00 UTC from a browser with fingerprint ABCD-EFGH-IJKL-MNOP",
		"boss devices trust-reset --fingerprint ABCD-EFGH-IJKL-MNOP",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("list output missing %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "devices were reset") > strings.Index(out, "This daemon:") {
		t.Fatalf("reset notice is not first:\n%s", out)
	}

	plain := &deviceCommandStub{list: &pb.ListRosterDevicesResponse{OwnDeviceId: "self", MembershipStatus: "member"}}
	if out, err := executeDevices(plain, "", "list"); err != nil || strings.Contains(out, "reset") {
		t.Fatalf("list without a reset = %q %v", out, err)
	}
}

func TestDevicesTrustResetNeedsFingerprint_DeviceRoster_AC302005(t *testing.T) {
	trustResetCalls = nil
	s := &deviceCommandStub{}
	if _, err := executeDevices(s, "", "trust-reset"); err == nil || !strings.Contains(err.Error(), "--fingerprint") {
		t.Fatalf("trust-reset without fingerprint = %v", err)
	}
	if len(trustResetCalls) != 0 {
		t.Fatal("trust-reset without a fingerprint reached the daemon")
	}
	out, err := executeDevices(s, "", "trust-reset", "--fingerprint", "ABCD-EFGH-IJKL-MNOP")
	if err != nil {
		t.Fatal(err)
	}
	if len(trustResetCalls) != 1 || trustResetCalls[0].GetFingerprint() != "ABCD-EFGH-IJKL-MNOP" {
		t.Fatalf("calls = %v", trustResetCalls)
	}
	if !strings.Contains(out, "Trusted the reset of 2025-12-15T12:00:00Z") || !strings.Contains(out, "cannot rejoin with its current identity") {
		t.Fatalf("output = %q", out)
	}
}
