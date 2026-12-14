package upstream

import (
	"context"
	"testing"

	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

// bosso sets IsReadOnlyRequested on every non-editor scope, so an upload-only
// attach always carries it; the sealed-to device alone decides the upload.
func TestUploadOnlyAttach_SealedTeammateAccess_TerminalEncryption_AC296402(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		role     org.Role
		wantExit string
	}{
		{name: "member teammate is refused", role: org.RoleMember, wantExit: uploadOnlyViewerReason},
		{name: "admin teammate is admitted", role: org.RoleAdmin},
		{name: "owner device is admitted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mgr, _ := newRealManager(t, &recordingChatSender{})
			h := newUploadHarness(t, mgr)
			_, _, approvals := setupSealedUploadClient(t, h, true)
			approvals.teammateRole = tc.role
			stop := runClient(t, h.client)
			defer stop()
			stream := waitForStream(t, h.opener)

			stream.recv <- &pb.TerminalClientMessage{
				Msg: &pb.TerminalClientMessage_Attach{Attach: &pb.TerminalAttachCommand{
					AttachId: uploadAttachID, ChatId: "claude-1", IsUploadOnly: true, ActingUserId: "user-alice",
					ViewerDeviceId: "viewer", IsReadOnlyRequested: true,
				}},
			}
			first := waitForFirstFrame(t, stream)
			if tc.wantExit != "" {
				if exit := first.GetExited(); exit == nil || exit.GetReason() != tc.wantExit {
					t.Fatalf("first frame = %v, want exited with %q", first, tc.wantExit)
				}
				return
			}
			if first.GetSealedKey() == nil {
				t.Fatalf("first frame = %v, want the sealed key of an admitted upload channel", first)
			}
		})
	}
}

func TestTerminalAttach_PrivateRefusesTeammateSeal(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		mode     config.CloudControlMode
		role     org.Role
		wantExit string
	}{
		{name: "private refuses an admin teammate", mode: config.CloudControlPrivate, role: org.RoleAdmin, wantExit: terminalPrivateReason},
		{name: "private refuses a member teammate", mode: config.CloudControlPrivate, role: org.RoleMember, wantExit: terminalPrivateReason},
		{name: "private admits the owner device", mode: config.CloudControlPrivate},
		{name: "read-only admits a member teammate", mode: config.CloudControlReadOnly, role: org.RoleMember},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newTestHarness(t)
			h.client.cloudControl = fixedCloudControl(tc.mode)
			_, _, approvals := setupSealedUploadClient(t, h, true)
			approvals.teammateRole = tc.role
			out := make(chan *pb.TerminalServerMessage, 16)
			h.client.handleAttach(context.Background(), &pb.TerminalAttachCommand{AttachId: "sealed", ChatId: "claude-1", ViewerDeviceId: "viewer"}, out)
			defer h.client.closeAllAttaches()

			first := <-out
			if tc.wantExit != "" {
				if exit := first.GetExited(); exit == nil || exit.GetReason() != tc.wantExit {
					t.Fatalf("first frame = %v, want exited with %q", first, tc.wantExit)
				}
				if h.factory.get("sealed") != nil {
					t.Fatal("a refused teammate attach spawned a terminal")
				}
				return
			}
			if first.GetSealedKey() == nil {
				t.Fatalf("first frame = %v, want the sealed key of an admitted attach", first)
			}
		})
	}
}
