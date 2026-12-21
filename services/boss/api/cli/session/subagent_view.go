package session

import pb "github.com/recurser/bossalib/gen/bossanova/v1"

// mainPoolLabel is how the subagent column reads when no-model subagents run on
// the same pool as the main agent.
const mainPoolLabel = "main"

// sessionSubagentLabel renders where a session's no-model subagents run:
// "main" for the agent's own pool, else the pool and the model id it sends.
func sessionSubagentLabel(sess *pb.Session) string {
	return poolWithModel(sess.GetSubagentPool(), sess.GetSubagentModel())
}

// chatSubagentLabel renders a chat's OWN subagent binding. "session" means the
// chat has none and runs its subagents where its session does (see
// `boss show`), which is what the daemon records for a chat that never chose.
func chatSubagentLabel(chat *pb.AgentChat) string {
	if chat.SubagentPool == nil {
		return "session"
	}
	return poolWithModel(chat.GetSubagentPool(), chat.GetSubagentModel())
}

func poolWithModel(pool, model string) string {
	switch {
	case pool == "":
		return mainPoolLabel
	case model == "":
		return pool
	default:
		return pool + " (" + model + ")"
	}
}
