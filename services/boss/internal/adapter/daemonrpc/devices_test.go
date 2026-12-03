package daemonrpc

import (
	"testing"

	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

func TestDeviceApprovalDeadline(t *testing.T) {
	if got := deadlineFor(bossanovav1connect.DaemonServiceBeginDeviceJoinApprovalProcedure); got != slowRPCDeadline {
		t.Fatalf("comparison exchange deadline = %v, want slow RPC deadline %v", got, slowRPCDeadline)
	}
}
