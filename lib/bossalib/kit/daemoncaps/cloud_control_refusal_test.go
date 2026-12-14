package daemoncaps

import (
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// bosso answers early only where the daemon would refuse with the read-only
// text: never a command the daemon would run, and never a private-mode content
// refusal, whose remedy text differs.
func TestCloudControlRefusesControlMatchesDaemonDecision(t *testing.T) {
	cmds := []*pb.OrchestratorCommand{{}}
	for i := 0; i < commandOneof.Fields().Len(); i++ {
		cmd := &pb.OrchestratorCommand{}
		field := commandOneof.Fields().Get(i)
		cmd.ProtoReflect().Set(field, cmd.ProtoReflect().NewField(field))
		cmds = append(cmds, cmd)
	}
	modes := []pb.CloudControl{pb.CloudControl_CLOUD_CONTROL_UNSPECIFIED, pb.CloudControl_CLOUD_CONTROL_FULL, pb.CloudControl_CLOUD_CONTROL_READ_ONLY, pb.CloudControl_CLOUD_CONTROL_PRIVATE}
	refused := map[pb.CloudControl]int{}
	for _, cmd := range cmds {
		access, classified := OrchestratorCommandAccess(cmd)
		control := !classified || access == AccessControl
		for _, mode := range modes {
			got := CloudControlRefusesControl(mode, cmd)
			allowed := CloudControlAllows(mode, cmd)
			if got && allowed {
				t.Errorf("mode %s cmd %T: refused early but the daemon would run it", mode, cmd.GetCmd())
			}
			if got && !control {
				t.Errorf("mode %s cmd %T: refused early without being control", mode, cmd.GetCmd())
			}
			if !got && !allowed && control {
				t.Errorf("mode %s cmd %T: daemon refuses control but bosso would forward it", mode, cmd.GetCmd())
			}
			if got {
				refused[mode]++
			}
		}
	}
	if refused[pb.CloudControl_CLOUD_CONTROL_READ_ONLY] < 2 || refused[pb.CloudControl_CLOUD_CONTROL_PRIVATE] != refused[pb.CloudControl_CLOUD_CONTROL_READ_ONLY] {
		t.Fatalf("refusal counts = %v", refused)
	}
	if refused[pb.CloudControl_CLOUD_CONTROL_FULL]+refused[pb.CloudControl_CLOUD_CONTROL_UNSPECIFIED] != 0 {
		t.Fatalf("full or unspecified refused: %v", refused)
	}
}

// A proof page key leaves the daemon only sealed to an approved viewer device,
// so every cloud-control mode, private included, lets the request through.
func TestCloudControlAllowsProofPageKeyInEveryMode(t *testing.T) {
	cmd := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_GetProofPageKey{GetProofPageKey: &pb.GetProofPageKeyCommand{SessionId: "s", HeadSha: "h"}}}
	for _, mode := range []pb.CloudControl{pb.CloudControl_CLOUD_CONTROL_FULL, pb.CloudControl_CLOUD_CONTROL_READ_ONLY, pb.CloudControl_CLOUD_CONTROL_PRIVATE} {
		if !CloudControlAllows(mode, cmd) || CloudControlRefusesControl(mode, cmd) {
			t.Errorf("mode %s refused get_proof_page_key", mode)
		}
	}
}

func TestCloudControlSignedWirePresentation(t *testing.T) {
	commands := []*pb.OrchestratorCommand{{},
		{Cmd: &pb.OrchestratorCommand_ListRepos{ListRepos: &pb.ListReposCommand{}}},
		{Cmd: &pb.OrchestratorCommand_CommandCancel{CommandCancel: &pb.CommandCancel{}}},
		{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "s"}}},
	}
	for i, cmd := range commands {
		for _, signed := range []bool{false, true} {
			cmd.ViewerSignature = nil
			if signed {
				cmd.ViewerSignature = &pb.ViewerCommandSignature{}
			}
			want := i == 1 || i == 2 || signed
			if got := CloudControlAllows(pb.CloudControl_CLOUD_CONTROL_SIGNED, cmd); got != want {
				t.Errorf("arm %T signed=%v allowed=%v", cmd.GetCmd(), signed, got)
			}
			if got := CloudControlRefusesControl(pb.CloudControl_CLOUD_CONTROL_SIGNED, cmd); got == want {
				t.Errorf("arm %T signed=%v refused=%v", cmd.GetCmd(), signed, got)
			}
		}
	}
	for _, msg := range []*pb.TerminalClientMessage{
		{Msg: &pb.TerminalClientMessage_Input{Input: &pb.TerminalInputCommand{}}},
		{Msg: &pb.TerminalClientMessage_Resize{Resize: &pb.TerminalResizeCommand{}}},
	} {
		if CloudControlAllowsTerminal(pb.CloudControl_CLOUD_CONTROL_SIGNED, msg) {
			t.Fatalf("plaintext terminal control allowed: %T", msg.GetMsg())
		}
	}
}

func TestCloudControlSyncSessionWebhookFullOrgsRequiresFullOrSigned(t *testing.T) {
	cmd := &pb.OrchestratorCommand{
		Cmd: &pb.OrchestratorCommand_SyncSessionWebhookFullOrgs{
			SyncSessionWebhookFullOrgs: &pb.SyncSessionWebhookFullOrgsCommand{
				OrganizationIds: []string{"org-1"},
			},
		},
	}
	access, ok := OrchestratorCommandAccess(cmd)
	if !ok || access != AccessControl {
		t.Fatalf("OrchestratorCommandAccess(sync_session_webhook_full_orgs) = (%v, %v), want (AccessControl, true)", access, ok)
	}
	for _, mode := range []pb.CloudControl{
		pb.CloudControl_CLOUD_CONTROL_FULL,
		pb.CloudControl_CLOUD_CONTROL_SIGNED,
	} {
		if !CloudControlAllows(mode, cmd) || CloudControlRefusesControl(mode, cmd) {
			t.Errorf("mode %s must allow system arm sync_session_webhook_full_orgs", mode)
		}
	}
	for _, mode := range []pb.CloudControl{
		pb.CloudControl_CLOUD_CONTROL_READ_ONLY,
		pb.CloudControl_CLOUD_CONTROL_PRIVATE,
	} {
		if CloudControlAllows(mode, cmd) || !CloudControlRefusesControl(mode, cmd) {
			t.Errorf("mode %s must refuse sync_session_webhook_full_orgs", mode)
		}
	}
}

func TestDeviceVerificationRequiredText(t *testing.T) {
	got := DeviceVerificationRequiredText("mac-mini")
	want := "Verify this device in Security settings to use mac-mini from the cloud."
	if got != want {
		t.Fatalf("DeviceVerificationRequiredText = %q, want %q", got, want)
	}
}
