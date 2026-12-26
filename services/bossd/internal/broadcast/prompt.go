package broadcast

import (
	"fmt"
	"strings"

	"github.com/recurser/bossd/internal/domain"
)

// BuildBroadcastPrompt renders the prompt a broadcast delivers to a target
// chat: one line saying who sent it, then the message verbatim. originTitle is
// the sending chat's title, or "" when this daemon does not know it. A chat that
// hears its own broadcast, as when its subscription fires, is told so.
//
// The header must always precede the body. Server.SendChatMessage runs a
// submitted single-line "/boss switch ..." as a control command, so a broadcast
// delivered as its bare body could execute in the target chat.
//
// The broadcast id lets the receiving agent recognise a repeat: delivery is
// at-least-once.
//
// b.Message is a secret payload: it is never logged or copied into a delivery
// diagnostic.
func BuildBroadcastPrompt(b *domain.Broadcast, targetChatID, originTitle string) string {
	return fmt.Sprintf("Broadcast from %s · id %s\n\n%s\n", sender(b.OriginChatID, targetChatID, originTitle), b.ID, b.Message)
}

func sender(originChatID *string, targetChatID, title string) string {
	if originChatID == nil || strings.TrimSpace(*originChatID) == "" {
		return "operator"
	}
	if *originChatID == targetChatID {
		return "this chat"
	}
	chat := "chat " + *originChatID
	if title = strings.TrimSpace(title); title == "" {
		return chat
	}
	// %q keeps a title holding a newline on the header line.
	return fmt.Sprintf("%q (%s)", title, chat)
}
