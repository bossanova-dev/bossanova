package settings

import (
	"strings"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestSecurityDevicesShowsPendingReset_DeviceRoster_AC302005(t *testing.T) {
	roster := rosterWith(&pb.RosterDevice{DeviceId: "new", Kind: "browser", IsPending: true})
	roster.MembershipStatus = "reset_pending"
	roster.PendingResetAt = timestamppb.New(time.Unix(1765800000, 0))
	roster.PendingResetSeq = 3
	roster.PendingResetFingerprint = "ABCD-EFGH-IJKL-MNOP"
	roster.PendingResetDeviceKind = "browser"
	m, _ := openDevicesModel(t, &fakeDevicesClient{roster: roster, joins: &pb.ListLocalDeviceJoinRequestsResponse{}})
	m.SetWidth(400)

	view := strings.Join(strings.Fields(stripANSI(m.View().Content)), " ")
	for _, want := range []string{
		"This account's devices were reset on 2025-12-15 12:00 UTC from a browser with fingerprint ABCD-EFGH-IJKL-MNOP",
		"boss devices trust-reset --fingerprint ABCD-EFGH-IJKL-MNOP",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing %q:\n%s", want, view)
		}
	}

	plain, _ := openDevicesModel(t, &fakeDevicesClient{roster: rosterWith(&pb.RosterDevice{DeviceId: "own", IsActive: true}), joins: &pb.ListLocalDeviceJoinRequestsResponse{}})
	plain.SetWidth(400)
	if strings.Contains(plain.View().Content, "were reset") {
		t.Fatal("reset notice shown without a pending reset")
	}
}
