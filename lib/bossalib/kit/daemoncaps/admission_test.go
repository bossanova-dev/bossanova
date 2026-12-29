package daemoncaps

import (
	"slices"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestAdmissionOfExhaustive_TerminalEncryption_AC295801(t *testing.T) {
	fields := commandOneof.Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		entry, ok := commandAdmission[field.Number()]
		if !ok {
			t.Errorf("unclassified command %s", field.Name())
			continue
		}
		cmd := &pb.OrchestratorCommand{}
		m := cmd.ProtoReflect()
		m.Set(field, m.NewField(field))
		if got := AdmissionOf(cmd); got != entry.class {
			t.Errorf("AdmissionOf(%s) = %v, want %v", field.Name(), got, entry.class)
		}
	}
	for _, tt := range []struct {
		admission Admission
		want      string
	}{
		{AdmitSystem, "system"},
		{AdmitHeaderObserve, "header-observe"},
		{AdmitSigned, "signed"},
		{AdmitSignedSealed, "signed-sealed"},
		{Admission(-1), "unknown"},
	} {
		if got := tt.admission.String(); got != tt.want {
			t.Errorf("String(%d) = %q, want %q", tt.admission, got, tt.want)
		}
	}
}

func TestAdmissionOfFailsClosed(t *testing.T) {
	if got := AdmissionOf(nil); got != AdmitSignedSealed {
		t.Fatalf("AdmissionOf(nil) = %v, want AdmitSignedSealed", got)
	}
	if got := AdmissionOf(&pb.OrchestratorCommand{}); got != AdmitSignedSealed {
		t.Fatalf("AdmissionOf(unset) = %v, want AdmitSignedSealed", got)
	}
	t.Run("unknown arm panics at table init", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("admissionTable did not panic on unknown arm")
			}
		}()
		admissionTable(commandOneof, map[protoreflect.Name]admissionEntry{
			"not_a_real_command": {class: AdmitSigned},
		})
	})
	t.Run("system arm without reason panics at table init", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("admissionTable did not panic on system arm without reason")
			}
		}()
		admissionTable(commandOneof, map[protoreflect.Name]admissionEntry{
			"webhook": {class: AdmitSystem},
		})
	})
}

func TestAdmissionOfSystemArms(t *testing.T) {
	want := []string{
		"agent_credential_available",
		"agent_credential_devices_changed",
		"apply_agent_account_sync",
		"apply_agent_account_usage",
		"command_cancel",
		"device_join_requested",
		"device_roster_changed",
		"launch_trigger_session",
		"organization_roster_head",
		"peer_message",
		"remove_synced_agent_account",
		"run_trigger_gate",
		"sync_session_webhook_full_orgs",
		"webhook",
	}
	var got []string
	fields := commandOneof.Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		entry := commandAdmission[field.Number()]
		if entry.class == AdmitSystem {
			got = append(got, string(field.Name()))
			if entry.reason == "" {
				t.Errorf("system arm %s has empty reason", field.Name())
			}
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("system arms = %v, want %v", got, want)
	}
}

func TestAdmissionOfHeaderObserveAndContentObserve(t *testing.T) {
	contentObserve := []string{
		"attach",
		"get_chat_transcript",
		"get_cron_job",
		"get_note",
		"list_cron_jobs",
		"list_github_callbacks",
		"list_notes",
		"list_tracker_issues",
	}
	for _, number := range StreamCommands() {
		fieldNumber := protoreflect.FieldNumber(number)
		field := commandOneof.Fields().ByNumber(fieldNumber)
		cmd := &pb.OrchestratorCommand{}
		m := cmd.ProtoReflect()
		m.Set(field, m.NewField(field))
		got := AdmissionOf(cmd)
		access, ok := OrchestratorCommandAccess(cmd)
		if !ok {
			t.Fatalf("unclassified access for %s", field.Name())
		}
		if got == AdmitHeaderObserve {
			if access != AccessObserve || OrchestratorCommandCarriesContent(cmd) {
				t.Errorf("AdmitHeaderObserve arm %s has access=%v carriesContent=%v", field.Name(), access, OrchestratorCommandCarriesContent(cmd))
			}
		}
		if access == AccessObserve {
			want := AdmitHeaderObserve
			if OrchestratorCommandCarriesContent(cmd) {
				want = AdmitSigned
			}
			if got != want {
				t.Errorf("observe arm %s admission = %v, want %v", field.Name(), got, want)
			}
		}
	}
	for _, name := range contentObserve {
		field := commandOneof.Fields().ByName(protoreflect.Name(name))
		cmd := &pb.OrchestratorCommand{}
		m := cmd.ProtoReflect()
		m.Set(field, m.NewField(field))
		if got := AdmissionOf(cmd); got != AdmitSigned {
			t.Errorf("content-observe arm %s admission = %v, want AdmitSigned", name, got)
		}
	}
}

func TestAdmissionOfSignedSealedArms(t *testing.T) {
	want := []string{
		"add_account",
		"answer_chat_question",
		"answer_human_task",
		"broadcast",
		"create_cron_job",
		"create_note",
		"create_session",
		"save_agent",
		"send_chat_message",
		"update_account",
		"update_cron_job",
		"update_note",
	}
	var got []string
	for _, number := range StreamCommands() {
		fieldNumber := protoreflect.FieldNumber(number)
		field := commandOneof.Fields().ByNumber(fieldNumber)
		if commandAdmission[fieldNumber].class == AdmitSignedSealed {
			got = append(got, string(field.Name()))
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("signed-sealed arms = %v, want %v", got, want)
	}
}

func TestRequiresSealedBody(t *testing.T) {
	for name, tc := range map[string]struct {
		cmd  *pb.OrchestratorCommand
		want bool
	}{
		"trigger gate":          {&pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_RunTriggerGate{RunTriggerGate: &pb.RunTriggerGateCommand{GateCommand: "rm -rf /"}}}, true},
		"trigger launch":        {&pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_LaunchTriggerSession{LaunchTriggerSession: &pb.LaunchTriggerSessionCommand{Prompt: "p"}}}, true},
		"chat send":             {&pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_SendChatMessage{SendChatMessage: &pb.SendChatMessageCommand{}}}, true},
		"unclassified arm":      {&pb.OrchestratorCommand{}, true},
		"webhook":               {&pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Webhook{Webhook: &pb.WebhookEvent{}}}, false},
		"account sync":          {&pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ApplyAgentAccountSync{ApplyAgentAccountSync: &pb.ApplyAgentAccountSyncCommand{}}}, false},
		"remove synced account": {&pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_RemoveSyncedAgentAccount{RemoveSyncedAgentAccount: &pb.RemoveSyncedAgentAccountCommand{}}}, false},
		"stop":                  {&pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{}}}, false},
		"header observe":        {&pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListChats{ListChats: &pb.ListChatsCommand{}}}, false},
	} {
		if got := RequiresSealedBody(tc.cmd); got != tc.want {
			t.Errorf("%s: RequiresSealedBody = %v, want %v", name, got, tc.want)
		}
	}
}

func TestIsSealedPeerBroadcast(t *testing.T) {
	broadcast := func(origin, chat string, sealed bool) *pb.OrchestratorCommand {
		bc := &pb.BroadcastCommand{OriginDaemonId: origin, OriginChatId: chat}
		if sealed {
			bc.SealedBody = &pb.SealedBody{}
		}
		return &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Broadcast{Broadcast: bc}}
	}
	for name, tc := range map[string]struct {
		cmd  *pb.OrchestratorCommand
		want bool
	}{
		"chat broadcast":           {broadcast("daemon-a", "chat-a", true), true},
		"operator shell broadcast": {broadcast("daemon-a", "", true), true},
		"unsealed":                 {broadcast("daemon-a", "chat-a", false), false},
		"no origin daemon":         {broadcast("", "chat-a", true), false},
		"not a broadcast":          {&pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{}}}, false},
	} {
		if got := IsSealedPeerBroadcast(tc.cmd); got != tc.want {
			t.Errorf("%s: IsSealedPeerBroadcast = %v, want %v", name, got, tc.want)
		}
	}
}

func TestTerminalAdmissionOfExhaustive_TerminalEncryption_AC296301(t *testing.T) {
	fields := terminalOneof.Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		entry, ok := terminalAdmission[field.Number()]
		if !ok {
			t.Errorf("unclassified terminal message %s", field.Name())
			continue
		}
		if entry.class == AdmitSystem && entry.reason == "" {
			t.Errorf("system terminal arm %s has empty reason", field.Name())
		}
		msg := &pb.TerminalClientMessage{}
		m := msg.ProtoReflect()
		m.Set(field, m.NewField(field))
		if got := TerminalAdmissionOf(msg); got != entry.class {
			t.Errorf("TerminalAdmissionOf(%s) = %v, want %v", field.Name(), got, entry.class)
		}
	}
}

func TestTerminalAdmissionOfArms(t *testing.T) {
	tests := []struct {
		name string
		msg  *pb.TerminalClientMessage
		want Admission
	}{
		{"ready", &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_Ready{}}, AdmitSystem},
		{"ping", &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_Ping{}}, AdmitSystem},
		{"close", &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_Close{}}, AdmitSystem},
		{"attach", &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_Attach{}}, AdmitSignedSealed},
		{"input", &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_Input{}}, AdmitSignedSealed},
		{"resize", &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_Resize{}}, AdmitSignedSealed},
		{"upload_start", &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadStart{}}, AdmitSignedSealed},
		{"upload_chunk", &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadChunk{}}, AdmitSignedSealed},
		{"upload_finish", &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadFinish{}}, AdmitSignedSealed},
		{"upload_cancel", &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadCancel{}}, AdmitSignedSealed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := TerminalAdmissionOf(tt.msg); got != tt.want {
				t.Fatalf("TerminalAdmissionOf(%s) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

func TestTerminalAdmissionOfFailsClosed(t *testing.T) {
	if got := TerminalAdmissionOf(nil); got != AdmitSignedSealed {
		t.Fatalf("TerminalAdmissionOf(nil) = %v, want AdmitSignedSealed", got)
	}
	if got := TerminalAdmissionOf(&pb.TerminalClientMessage{}); got != AdmitSignedSealed {
		t.Fatalf("TerminalAdmissionOf(unset) = %v, want AdmitSignedSealed", got)
	}
	t.Run("unknown terminal arm panics at table init", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("admissionTable did not panic on unknown terminal arm")
			}
		}()
		admissionTable(terminalOneof, map[protoreflect.Name]admissionEntry{
			"not_a_real_terminal_arm": {class: AdmitSignedSealed},
		})
	})
	t.Run("system terminal arm without reason panics at table init", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("admissionTable did not panic on system terminal arm without reason")
			}
		}()
		admissionTable(terminalOneof, map[protoreflect.Name]admissionEntry{
			"ping": {class: AdmitSystem},
		})
	})
}

func TestDeviceVerificationRequiredReason(t *testing.T) {
	const want = "verify this device in Security settings"
	if DeviceVerificationRequiredReason != want {
		t.Fatalf("DeviceVerificationRequiredReason = %q, want %q", DeviceVerificationRequiredReason, want)
	}
}
