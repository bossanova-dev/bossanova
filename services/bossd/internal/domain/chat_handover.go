package domain

import "time"

// ChatHandover is one agent taking a chat over from another. The chat keeps its
// id; what it ran on before is kept here.
type ChatHandover struct {
	ID     int64
	ChatID string // AgentChat.ID
	// The From fields are the chat's own fields until the handover.
	FromAgentName         string
	FromProviderSessionID *string
	FromAccountID         *string
	FromModel, FromEffort string
	ToAgentName           string
	// IsAutomatic means nobody asked: the first agent was at its limit.
	IsAutomatic bool
	Facts       []HandoverFact
	CreatedAt   time.Time
}

// HandoverFact is one line of what the new agent was given, for a person.
type HandoverFact struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// ChatLimitWait is a chat at its usage limit that goes on by itself once the
// limit ends.
type ChatLimitWait struct {
	AgentSessionID, SessionID string
	ResumeAt                  time.Time
}
