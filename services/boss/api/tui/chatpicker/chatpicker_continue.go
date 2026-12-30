package chatpicker

import (
	"slices"

	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpc"
)

// The other agents that can go on with a chat, offered below the accounts of
// its own in the switch picker.

// agentTitle is the agent's name for a person: "Codex", or the plugin's name
// for one the person added.
func agentTitle(name string) string {
	if provider, ok := ui.ProviderFor(name); ok {
		return provider.Name
	}
	return name
}

// otherAgents are the agents of this computer that could go on with the chat
// being switched.
func (m Model) otherAgents() []rpc.AgentInfo {
	own := ""
	for _, chat := range m.chats {
		if chat.GetAgentSessionId() == m.switchTargetChatID {
			own = m.chatAgentName(chat)
		}
	}
	if own == "" {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(m.agents), func(agent rpc.AgentInfo) bool { return agent.Name == own || agent.Name == "" })
}

// selectedOtherAgent is the agent under the picker's cursor, or "" on an
// account.
func (m Model) selectedOtherAgent() string {
	idx := m.switchAccountTable.Cursor() - len(m.switchAccounts)
	if currentID, _ := m.currentSwitchAccount(); shouldShowUnmanagedSwitchOption(m.switchAccounts, currentID) {
		idx--
	}
	others := m.otherAgents()
	if idx < 0 || idx >= len(others) {
		return ""
	}
	return others[idx].Name
}

func (m Model) switchQuestion() string {
	if len(m.otherAgents()) > 0 {
		return "Switch this chat to which account or agent? Another agent is given the work so far."
	}
	return "Switch this chat to which account?"
}

func (m Model) switchConfirmQuestion() string {
	if m.switchContinueAgent != "" {
		return "This chat is mid-turn. Stop it and continue with " + agentTitle(m.switchContinueAgent) + "?"
	}
	return "This chat is mid-turn. Switch account and interrupt it?"
}

func (m Model) switchingLabel() string {
	if m.switchContinueAgent != "" {
		return "Continuing with " + agentTitle(m.switchContinueAgent) + "…"
	}
	return "Switching account…"
}
