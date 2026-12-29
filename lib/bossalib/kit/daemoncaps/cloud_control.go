package daemoncaps

import (
	"fmt"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const (
	privateRemedyMode    = pb.CloudControl_CLOUD_CONTROL_READ_ONLY
	privateRemedySetting = "View only"
)

var commandContent = contentTable(commandOneof, map[protoreflect.Name]bool{
	"attach":                true,
	"list_repos":            false,
	"list_agents":           false,
	"list_repo_prs":         false,
	"list_tracker_issues":   true,
	"get_chat_transcript":   true,
	"read_chat_file":        true,
	"list_accounts":         false,
	"get_repo":              false,
	"get_repo_setup":        false,
	"get_merge_order":       false,
	"check_session_moves":   false,
	"get_daemon_settings":   false,
	"list_cron_jobs":        true,
	"list_chats":            false,
	"list_trashed_chats":    false,
	"get_session_statuses":  false,
	"list_check_snapshots":  false,
	"list_plugins":          false,
	"get_cron_job":          true,
	"repair_doctor":         false,
	"list_github_callbacks": true,
	"get_note":              true,
	"list_notes":            true,
	"get_chat_statuses":     false,
	"list_agent_models":     false,
	"list_addable_agents":   false,
	"get_daemon_software":   false,
	"get_agent_sign_in":     false,
	"list_session_labels":   false,
	// The page key leaves the daemon only sealed to a viewer device approved
	// on this machine, so even private mode lets it out.
	"get_proof_page_key": false,
})

var terminalContent = contentTable(terminalOneof, map[protoreflect.Name]bool{
	"attach": true,
	"ready":  false,
	"ping":   false,
	"close":  false,
})

func contentTable(oneof protoreflect.OneofDescriptor, names map[protoreflect.Name]bool) map[protoreflect.FieldNumber]bool {
	table := make(map[protoreflect.FieldNumber]bool, len(names))
	for name, content := range names {
		field := oneof.Fields().ByName(name)
		if field == nil {
			panic(fmt.Sprintf("unknown %s arm %s", oneof.FullName(), name))
		}
		table[field.Number()] = content
	}
	return table
}

// OrchestratorCommandCarriesContent reports whether an observe command returns
// agent content. Unset or unclassified arms fail closed.
func OrchestratorCommandCarriesContent(cmd *pb.OrchestratorCommand) bool {
	return messageCarriesContent(cmd.ProtoReflect(), commandOneof, commandContent)
}

// TerminalMessageCarriesContent reports whether a terminal observe message
// exposes content. Unset or unclassified arms fail closed.
func TerminalMessageCarriesContent(msg *pb.TerminalClientMessage) bool {
	return messageCarriesContent(msg.ProtoReflect(), terminalOneof, terminalContent)
}

func messageCarriesContent(msg protoreflect.Message, oneof protoreflect.OneofDescriptor, table map[protoreflect.FieldNumber]bool) bool {
	field := msg.WhichOneof(oneof)
	if field == nil {
		return true
	}
	content, ok := table[field.Number()]
	return !ok || content
}

// IsSealedPeerBroadcast reports whether cmd is a daemon-to-daemon broadcast
// forwarded from BroadcastEgress with a sealed body (no browser viewer exists
// to attach a ViewerSignature; bossd still verifies the AEAD sealed envelope).
// An operator's shell broadcast carries no origin chat and still qualifies.
func IsSealedPeerBroadcast(cmd *pb.OrchestratorCommand) bool {
	bc := cmd.GetBroadcast()
	return bc != nil && bc.GetOriginDaemonId() != "" && bc.GetSealedBody() != nil
}

// CloudControlAllows is the shared daemon/cloud command decision. Unspecified
// preserves compatibility with old daemons; restricted modes fail closed.
func CloudControlAllows(mode pb.CloudControl, cmd *pb.OrchestratorCommand) bool {
	access, ok := OrchestratorCommandAccess(cmd)
	if mode == pb.CloudControl_CLOUD_CONTROL_SIGNED && (!ok || access == AccessControl) {
		if AdmissionOf(cmd) == AdmitSystem || IsSealedPeerBroadcast(cmd) {
			return true
		}
		return cmd.GetViewerSignature() != nil
	}
	return cloudControlAllows(mode, access, ok, OrchestratorCommandCarriesContent(cmd))
}

// CloudControlRefusesControl reports whether mode refuses cmd because cmd is
// control (or unclassified, which the daemon treats as control). bosso uses it
// to answer such a command itself with CloudControlDisabledText; content
// refusals under private mode are left to the daemon.
func CloudControlRefusesControl(mode pb.CloudControl, cmd *pb.OrchestratorCommand) bool {
	if mode != pb.CloudControl_CLOUD_CONTROL_READ_ONLY && mode != pb.CloudControl_CLOUD_CONTROL_PRIVATE && mode != pb.CloudControl_CLOUD_CONTROL_SIGNED {
		return false
	}
	access, ok := OrchestratorCommandAccess(cmd)
	return (!ok || access == AccessControl) && (mode != pb.CloudControl_CLOUD_CONTROL_SIGNED || (cmd.GetViewerSignature() == nil && AdmissionOf(cmd) != AdmitSystem && !IsSealedPeerBroadcast(cmd)))
}

// CloudControlAllowsTerminal is the terminal equivalent of CloudControlAllows.
func CloudControlAllowsTerminal(mode pb.CloudControl, msg *pb.TerminalClientMessage) bool {
	access, ok := TerminalMessageAccess(msg)
	return cloudControlAllows(mode, access, ok, TerminalMessageCarriesContent(msg))
}

func cloudControlAllows(mode pb.CloudControl, access CommandAccess, classified, content bool) bool {
	switch mode {
	case pb.CloudControl_CLOUD_CONTROL_FULL, pb.CloudControl_CLOUD_CONTROL_UNSPECIFIED:
		return true
	case pb.CloudControl_CLOUD_CONTROL_READ_ONLY, pb.CloudControl_CLOUD_CONTROL_SIGNED:
		return classified && access != AccessControl
	case pb.CloudControl_CLOUD_CONTROL_PRIVATE:
		return classified && (access == AccessHousekeeping || (access == AccessObserve && !content))
	default:
		return false
	}
}

// CloudControlPrivateText explains a content refusal without exposing payloads.
func CloudControlPrivateText(hostname string) string {
	return fmt.Sprintf("Bossanova on %s keeps what agents write on that computer (cloud control is private); choose %s in Bossanova's settings there to share it without allowing remote changes", hostname, privateRemedySetting)
}

// DeviceVerificationRequiredText explains that the caller must verify its
// device before the daemon will run cloud commands under encryption-required mode.
func DeviceVerificationRequiredText(hostname string) string {
	return fmt.Sprintf("Verify this device in Security settings to use %s from the cloud.", hostname)
}
