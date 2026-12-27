package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const (
	unreadPromptIDPrefix = "screen-"
	unreadPromptText     = "The agent is waiting for an answer to this prompt."
	// unreadPromptLines is how much of the terminal's end a prompt nobody could
	// read is shown with: enough for a tall menu and what it asks about.
	unreadPromptLines = 40
)

type promptDetector interface {
	HasQuestionPrompt(context.Context, *pb.HasQuestionPromptRequest) (*pb.HasQuestionPromptResponse, error)
}

// unreadPrompt is the prompt that has taken over the chat's terminal when the
// agent's plugin sees one but cannot read its choices: the end of the terminal
// as drawn, to be answered there. Nil when no prompt holds the terminal; a
// question asked in prose leaves it free, and is the transcript's last message.
func (s *Server) unreadPrompt(ctx context.Context, source transcriptSource) *pb.ChatQuestion {
	detector, ok := source.client.(promptDetector)
	if !ok {
		return nil
	}
	pane, ok := s.sourcePane(ctx, source)
	if !ok {
		return nil
	}
	seen, err := detector.HasQuestionPrompt(ctx, &pb.HasQuestionPromptRequest{PaneContent: []byte(pane)})
	if err != nil || !seen.GetHasPrompt() || !seen.GetBlocksInput() {
		return nil
	}
	shown := strings.Trim(lastLines(strings.TrimRight(pane, " \t\r\n"), unreadPromptLines), "\r\n")
	if shown == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(shown))
	return &pb.ChatQuestion{
		Id: unreadPromptIDPrefix + hex.EncodeToString(sum[:])[:16], Kind: questionKind,
		Text: unreadPromptText, Detail: shown,
	}
}

// isUnreadPrompt reports a question unreadPrompt built. A notification leaves
// it out: it is raw terminal text, and offers nothing to answer.
func isUnreadPrompt(question *pb.ChatQuestion) bool {
	return strings.HasPrefix(question.GetId(), unreadPromptIDPrefix)
}

func endsOnQuestion(messages []*pb.ChatMessage) bool {
	return len(messages) > 0 && messages[len(messages)-1].GetQuestion() != nil
}

func lastLines(text string, count int) string {
	lines := strings.Split(text, "\n")
	return strings.Join(lines[max(len(lines)-count, 0):], "\n")
}
