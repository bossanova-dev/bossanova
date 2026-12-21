package display

import (
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestSyncHoldReasonDropsTerminalControlsFromDeviceLabels(t *testing.T) {
	a := &pb.AgentAccount{CredentialSyncHoldReason: "Not synced to your other machines: lap\x1b[31mtop\n is offline."}
	if got, want := SyncHoldReason(a), "Not synced to your other machines: lap[31mtop is offline."; got != want {
		t.Fatalf("SyncHoldReason = %q, want %q", got, want)
	}
	if got := SyncHoldReason(&pb.AgentAccount{}); got != "" {
		t.Fatalf("SyncHoldReason of an account with no hold = %q, want empty", got)
	}
}
