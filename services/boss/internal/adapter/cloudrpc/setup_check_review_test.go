package cloudrpc

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestRemoteClient_MarkSetupChecksReviewedReturnsUnimplemented(t *testing.T) {
	t.Parallel()
	c, _ := newTestRemote(t)

	resp, err := c.MarkSetupChecksReviewed(context.Background(), &pb.MarkSetupChecksReviewedRequest{
		WorkspacePath: "/tmp/repo",
	})
	if resp != nil {
		t.Fatalf("resp = %v, want nil", resp)
	}
	if err == nil {
		t.Fatal("MarkSetupChecksReviewed on RemoteClient returned nil error, want CodeUnimplemented")
	}
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want %v (err: %v)", connect.CodeOf(err), connect.CodeUnimplemented, err)
	}
	const wantMsg = "setup reviews are host-local; run boss init check --mark-reviewed on the host"
	if !strings.Contains(err.Error(), wantMsg) {
		t.Fatalf("error = %q, want %q", err.Error(), wantMsg)
	}
}
