package cloudrpc

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestRemoteClient_ApplySetupCheckReturnsUnimplemented(t *testing.T) {
	t.Parallel()
	c, _ := newTestRemote(t)

	resp, err := c.ApplySetupCheck(context.Background(), &pb.ApplySetupCheckRequest{
		CheckId:       "dependabot",
		WorkspacePath: "/tmp/repo",
	})
	if resp != nil {
		t.Fatalf("resp = %v, want nil", resp)
	}
	if err == nil {
		t.Fatal("ApplySetupCheck on RemoteClient returned nil error, want CodeUnimplemented")
	}
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want %v (err: %v)", connect.CodeOf(err), connect.CodeUnimplemented, err)
	}
	const wantMsg = "setup fixes are host-local; run boss init apply on the host"
	if !strings.Contains(err.Error(), wantMsg) {
		t.Fatalf("error = %q, want %q", err.Error(), wantMsg)
	}
}
