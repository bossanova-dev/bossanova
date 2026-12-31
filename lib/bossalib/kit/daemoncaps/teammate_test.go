package daemoncaps

import (
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// teammateCommandDecisions records, for every OrchestratorCommand variant, whether
// a teammate may run it on another member's machine. It is read against the
// descriptor below, so a new variant fails the test until someone decides it.
var teammateCommandDecisions = map[bool][]protoreflect.Name{
	true: {
		"stop",
		"attach",
		"wake_chat", // without force_fresh; see the force_fresh case below
		"get_chat_transcript",
		"send_chat_message",
		"answer_chat_question",
		"stop_chat",
		"withdraw_held_reply",
		"read_chat_file",
		"answer_human_task",
		"cancel_human_task",
		"assign_human_task",
		"list_chats",
		"list_trashed_chats",
		"get_session_statuses",
		"list_check_snapshots",
		"get_session_timeline",
		"get_proof_page_key",
		"get_chat_statuses",
		"report_chat_status",
		"update_chat_title",
	},
	false: {
		"pause",
		"restore_chat",
		"resume",
		"transfer",
		"webhook",
		"merge",
		"archive",
		"record_chat",
		"delete_chat",
		"create_session",
		"list_repos",
		"list_agents",
		"list_agent_models",
		"list_addable_agents",
		"save_agent",
		"remove_agent",
		"get_daemon_software",
		"update_daemon_software",
		"restart_daemon",
		"start_agent_sign_in",
		"get_agent_sign_in",
		"submit_agent_sign_in_code",
		"cancel_agent_sign_in",
		"list_repo_prs",
		"list_tracker_issues",
		"switch_account",
		"list_accounts",
		"get_repo",
		"get_repo_setup",
		"check_session_moves",
		"peer_message",
		"get_merge_order",
		"run_merge_order",
		"update_repo",
		"get_daemon_settings",
		"update_daemon_settings",
		"remove_repo",
		"list_cron_jobs",
		"create_cron_job",
		"update_cron_job",
		"delete_cron_job",
		"run_cron_job_now",
		"add_account",
		"refresh_account",
		"update_account",
		"remove_account",
		"test_account",
		"list_plugins",
		"get_cron_job",
		"repair_doctor",
		"close_session",
		"resurrect_session",
		"remove_session",
		"empty_trash",
		"retry_session",
		"update_session",
		"link_session_pr",
		"create_github_callback",
		"list_github_callbacks",
		"delete_github_callback",
		"create_note",
		"get_note",
		"list_notes",
		"update_note",
		"delete_note",
		"broadcast",
		"command_cancel",
		"move_session",
		"launch_trigger_session",
		"run_trigger_gate",
		"dismiss_session_alert",
		"resume_session_run",
		"mark_draft_ready",
		"send_back_to_repair",
		"start_session_serve",
		"stop_session_serve",
		"operator_merge_session",
		"apply_agent_account_sync",
		"remove_synced_agent_account",
		"apply_agent_account_usage",
		"agent_credential_available",
		"agent_credential_devices_changed",
		"list_session_labels",
		"create_session_label",
		"update_session_label",
		"delete_session_label",
		"set_session_labels",
		"device_roster_changed",
		"organization_roster_head",
		"device_join_requested",
		"sync_session_webhook_full_orgs",
	},
}

func TestTeammateMayRunClassifiesEveryCommand(t *testing.T) {
	decisions := make(map[protoreflect.Name]bool)
	for allowed, names := range teammateCommandDecisions {
		for _, name := range names {
			if _, exists := decisions[name]; exists {
				t.Fatalf("duplicate command decision %s", name)
			}
			decisions[name] = allowed
		}
	}
	desc := pb.File_bossanova_v1_stream_proto.Messages().ByName("OrchestratorCommand")
	if desc == nil {
		t.Fatal("OrchestratorCommand descriptor not found")
	}
	oneof := desc.Oneofs().ByName("cmd")
	if oneof == nil {
		t.Fatal("OrchestratorCommand.cmd oneof not found")
	}
	fields := oneof.Fields()
	seen := make(map[protoreflect.Name]bool, fields.Len())
	for i := range fields.Len() {
		field := fields.Get(i)
		seen[field.Name()] = true
		want, decided := decisions[field.Name()]
		if !decided {
			t.Errorf("OrchestratorCommand.%s has no teammate decision: add it to TeammateMayRun's allow-list or to the owner-only half of teammateCommandDecisions", field.Name())
			continue
		}
		msg := (&pb.OrchestratorCommand{}).ProtoReflect()
		msg.Set(field, msg.NewField(field))
		cmd, ok := msg.Interface().(*pb.OrchestratorCommand)
		if !ok {
			t.Fatalf("reflected message is %T, want *pb.OrchestratorCommand", msg.Interface())
		}
		if got := TeammateMayRun(cmd); got != want {
			t.Errorf("TeammateMayRun(%s) = %v, want %v", field.Name(), got, want)
		}
	}
	for name := range decisions {
		if !seen[name] {
			t.Errorf("teammateCommandDecisions names %q, which is not an OrchestratorCommand variant", name)
		}
	}

	fresh := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_WakeChat{WakeChat: &pb.WakeChatCommand{ForceFresh: true}}}
	if TeammateMayRun(fresh) {
		t.Error("TeammateMayRun(wake_chat with force_fresh) = true, want false: a fresh wake starts a new conversation")
	}
	if TeammateMayRun(&pb.OrchestratorCommand{}) {
		t.Error("TeammateMayRun(no command) = true, want false")
	}
}
