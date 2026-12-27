package domain

import (
	"errors"
	"time"
)

// HeldReplyState is where a held reply stands:
//
//	waiting -> delivering -> (row deleted: the agent has it)
//	waiting -> failed
//	delivering -> failed | unconfirmed
//
// A reply is delivering only from just before its first keystroke, so a pane
// that cannot take it leaves it waiting, where it can still be withdrawn.
type HeldReplyState string

const (
	// HeldReplyWaiting is sent as soon as the pane can take it.
	HeldReplyWaiting HeldReplyState = "waiting"
	// HeldReplyDelivering is being typed.
	HeldReplyDelivering HeldReplyState = "delivering"
	// HeldReplyFailed is confirmed not sent and never retried.
	HeldReplyFailed HeldReplyState = "failed"
	// HeldReplyUnconfirmed may have reached the agent, so it is never retried.
	HeldReplyUnconfirmed HeldReplyState = "unconfirmed"
)

// HeldReplyAsleep is the Reason of a reply whose chat sleeps and that may not
// wake it.
const HeldReplyAsleep = "The chat is asleep"

// ErrHeldReplyDelivering refuses to withdraw a reply that is being typed.
var ErrHeldReplyDelivering = errors.New("this reply is being sent to the agent now")

// HeldReply is a person's reply the daemon keeps because the agent's terminal
// could not take it.
type HeldReply struct {
	ID             string
	AgentSessionID string
	State          HeldReplyState
	// Reason is a sentence for the person: what the reply waits for, or why it
	// was not sent. It never quotes the pane.
	Reason string
	// Message is the text as typed, without the attachments' paths.
	Message     string
	Attachments []HeldAttachment
	// UploaderID is the only user the attachments resolve for.
	UploaderID         string
	ShouldWakeIfAsleep bool
	// IsFromCloud says the reply came through bosso, so the repository's cloud
	// control is read again before it is typed.
	IsFromCloud bool
	CreatedAt   time.Time
}

// HeldReplyTurn is a waiting reply's place in its chat's queue.
type HeldReplyTurn struct {
	ID                 string
	ShouldWakeIfAsleep bool
	IsFromCloud        bool
}

// HeldAttachment is one uploaded file a held reply names.
type HeldAttachment struct {
	UploadID string `json:"upload_id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
}
