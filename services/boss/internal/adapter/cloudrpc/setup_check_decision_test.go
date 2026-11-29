package cloudrpc

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestRemoteClient_SetSetupCheckDecisionReturnsUnimplemented(t *testing.T) {
	t.Parallel()
	c, _ := newTestRemote(t)

	resp, err := c.SetSetupCheckDecision(context.Background(), &pb.SetSetupCheckDecisionRequest{
		CheckId:       "dependabot",
		Action:        pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
		Reason:        "We use Renovate.",
		WorkspacePath: "/tmp/repo",
	})
	if resp != nil {
		t.Fatalf("resp = %v, want nil", resp)
	}
	if err == nil {
		t.Fatal("SetSetupCheckDecision on RemoteClient returned nil error, want CodeUnimplemented")
	}
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want %v (err: %v)", connect.CodeOf(err), connect.CodeUnimplemented, err)
	}
	const wantMsg = "setup decisions are host-local; run boss init decline on the host"
	if !strings.Contains(err.Error(), wantMsg) {
		t.Fatalf("error = %q, want %q", err.Error(), wantMsg)
	}
}
