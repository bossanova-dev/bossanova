package daemoncaps

import (
	"github.com/recurser/bossalib/contract/daemon/chatcontrol"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// TeammateMayRun is the allow-list of commands a member of the session's
// organization may run on another member's machine (BOS-1552). Teammates may
// interact with a chat that is already running -- read it, message it, wake it,
// attach to it, interrupt it -- and nothing else. Every other command,
// including any command added later, is owner-only: the default arm is the
// decision for a variant nobody classified, and TestTeammateMayRunClassifiesEveryCommand
// fails until a new variant is listed here or in its owner-only table.
func TeammateMayRun(cmd *pb.OrchestratorCommand) bool {
	if message := cmd.GetSendChatMessage(); message.GetSubmit() {
		// A sealed message cannot be read until the owner's daemon opens it, so
		// it may be an account switch; only the owner may submit one.
		if message.GetSealedBody() != nil {
			return false
		}
		if _, ok := chatcontrol.ParseSwitch(message.GetMessage()); ok {
			return false
		}
	}
	switch c := cmd.GetCmd().(type) {
	case *pb.OrchestratorCommand_Stop,
		*pb.OrchestratorCommand_Attach,
		*pb.OrchestratorCommand_GetChatTranscript,
		*pb.OrchestratorCommand_SendChatMessage,
		*pb.OrchestratorCommand_AnswerChatQuestion,
		*pb.OrchestratorCommand_StopChat,
		*pb.OrchestratorCommand_WithdrawHeldReply,
		*pb.OrchestratorCommand_ReadChatFile,
		*pb.OrchestratorCommand_AnswerHumanTask,
		*pb.OrchestratorCommand_CancelHumanTask,
		*pb.OrchestratorCommand_AssignHumanTask,
		*pb.OrchestratorCommand_ListChats,
		*pb.OrchestratorCommand_ListTrashedChats,
		*pb.OrchestratorCommand_GetSessionStatuses,
		*pb.OrchestratorCommand_ListCheckSnapshots,
		*pb.OrchestratorCommand_GetSessionTimeline,
		*pb.OrchestratorCommand_GetProofPageKey,
		*pb.OrchestratorCommand_GetChatStatuses,
		*pb.OrchestratorCommand_ReportChatStatus,
		*pb.OrchestratorCommand_UpdateChatTitle:
		return true
	case *pb.OrchestratorCommand_WakeChat:
		return !c.WakeChat.GetForceFresh()
	default:
		return false
	}
}
