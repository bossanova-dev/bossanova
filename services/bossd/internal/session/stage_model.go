package session

import (
	"cmp"
	"strings"

	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/domain"
)

// stageModels is the Claude model a factory stage's main chat runs on when
// nothing names one. Build and epic chats are absent: they stay on the user's
// own default model.
var stageModels = map[string]string{"plan": "sonnet", "verify": "sonnet", "repair": "sonnet"}

// defaultStageModel returns the model for a stage's main chat, or "" to leave
// the launch unnamed. A model pinned in the daemon's plugin settings is a
// choice the default must not override, and another agent's CLI would reject a
// Claude id.
func defaultStageModel(agentName, stage string) string {
	if agentName != "claude" || pinnedModel(agentName) != "" {
		return ""
	}
	return stageModels[stage]
}

func pinnedModel(agentName string) string {
	settings, err := config.Load()
	if err != nil {
		return ""
	}
	return config.PluginConfigString(&settings, agentName, "model")
}

// FirstRunModel is the model a session's first chat launches on: the one the
// session names, else for an unattended run its prompt's stage default.
func FirstRunModel(agentName, plan, named string, unattended bool) string {
	if named != "" || !unattended {
		return named
	}
	return defaultStageModel(agentName, promptStage(plan))
}

// ChatModel is the model a chat launches on: its own first. Without one, a
// Claude verify or repair chat takes the daemon's pinned model, else its stage
// default, and never the session's, which belongs to the session's main chat.
// Every other chat takes the session's when it runs the session's agent.
func ChatModel(model, agentName string, role domain.AgentChatRole, sessionAgentName, sessionModel string) string {
	if model != "" {
		return model
	}
	if stageDefault := stageModels[string(role)]; stageDefault != "" && agentName == "claude" {
		return cmp.Or(pinnedModel(agentName), stageDefault)
	}
	return EffectiveModelForAgent(sessionAgentName, sessionModel, agentName)
}

// launchRole is the role a chat launches as: a resumed row's, else the caller's.
func launchRole(resumed *domain.AgentChat, asked domain.AgentChatRole) domain.AgentChatRole {
	if resumed != nil && resumed.Role != domain.AgentChatRoleUnknown {
		return resumed.Role
	}
	return asked
}

// promptStage returns the factory stage a prompt's leading `/boss-<stage>`
// token invokes, or "".
func promptStage(prompt string) string {
	fields := strings.Fields(prompt)
	if len(fields) == 0 {
		return ""
	}
	stage, ok := strings.CutPrefix(fields[0], "/boss-")
	if !ok {
		return ""
	}
	return stage
}
