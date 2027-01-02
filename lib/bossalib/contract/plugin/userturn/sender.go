package userturn

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/recurser/bossalib/contract/plugin/agentruntime"
)

// Sender is who sent a turn that no person wrote.
type Sender struct {
	// ChatID is the sending chat's agent session id. Empty for a script of no
	// known chat, and for a session Bossanova did not start.
	ChatID string
	// Name is the sending chat's title, or "" when it is not known.
	Name string
	// IsScript marks a script: one the receiving chat runs, or one of no known chat.
	IsScript bool
}

const (
	ownScript = "a script of this chat"
	anyScript = "a script"
)

const sentByLine = `^Message from (?:("(?:[^"\\\n]|\\.)*") \(chat ([^\s()]+)\)|chat ([^\s():]+)|(` + ownScript + `|` + anyScript + `)):`

var (
	// sentByRe is the header SentBy writes above a message.
	sentByRe = regexp.MustCompile(sentByLine + `\n\n`)
	// titleSentByRe is that header in a title, which may have lost its newlines.
	titleSentByRe = regexp.MustCompile(sentByLine + `(?:\s+|$)`)
)

// Title is a chat's title from text, which may be a title already or the chat's
// first message. It is the message's own first line, not the one SentBy wrote.
func Title(text string) string {
	return agentruntime.TruncateSummary(agentruntime.FirstLine(WithoutSentBy(agentruntime.StripXMLTags(text))))
}

// WithoutSentBy takes the line SentBy wrote off a title.
func WithoutSentBy(title string) string {
	return titleSentByRe.ReplaceAllString(title, "")
}

// SentBy is text with a line above it that says who sent it, for the agent that
// gets it and for Classify, which takes the line off again. A command keeps its
// place at the start of the turn, where the agent looks for it, and so says
// nothing of its sender.
func SentBy(s Sender, targetChatID, text string) string {
	trimmed := strings.TrimSpace(text)
	isCommand := strings.HasPrefix(trimmed, "/") && !leadingPath.MatchString(trimmed)
	if trimmed == "" || isCommand || codexSkillRe.MatchString(trimmed) {
		return text
	}
	return "Message from " + s.words(targetChatID) + ":\n\n" + text
}

func (s Sender) words(targetChatID string) string {
	switch {
	case s.ChatID == "":
		return anyScript
	case s.ChatID == targetChatID:
		return ownScript
	case strings.TrimSpace(s.Name) == "":
		return "chat " + s.ChatID
	}
	// A quoted title holding a newline stays on the line.
	return fmt.Sprintf("%q (chat %s)", strings.TrimSpace(s.Name), s.ChatID)
}

// sentBy takes the line SentBy wrote off text.
func sentBy(text string) (*Sender, string) {
	m := sentByRe.FindStringSubmatch(text)
	if m == nil {
		return nil, text
	}
	rest := text[len(m[0]):]
	switch {
	case m[4] != "":
		return &Sender{IsScript: true}, rest
	case m[3] != "":
		return &Sender{ChatID: m[3]}, rest
	}
	name, err := strconv.Unquote(m[1])
	if err != nil {
		return nil, text
	}
	return &Sender{ChatID: m[2], Name: name}, rest
}
