package server

import (
	"context"
	"unicode/utf8"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

// How much of a question a notification carries, in characters. Apple limits
// the whole notification to 4 KB.
const (
	noticeTextLimit   = 400
	noticeDetailLimit = 400
	noticeOptionLimit = 120
	noticeLabelLimit  = 120
)

// WaitingQuestion reads the question a chat waits on, cut to fit a
// notification, or nil when it waits on none that can be read.
func (s *Server) WaitingQuestion(ctx context.Context, sessionID, agentSessionID string) *pb.ChatQuestion {
	resp, err := s.GetChatTranscript(ctx, connect.NewRequest(&pb.GetChatTranscriptRequest{
		SessionId: sessionID, AgentSessionId: agentSessionID, MaxMessages: 1, ShouldIncludeActivity: true,
	}))
	if err != nil || len(resp.Msg.GetMessages()) == 0 {
		return nil
	}
	messages := resp.Msg.GetMessages()
	question := messages[len(messages)-1].GetQuestion()
	if isUnreadPrompt(question) {
		return nil
	}
	return noticeQuestion(question)
}

// noticeQuestion keeps every option in its place, since an answer names one by
// its index, and marks a detail it cut so nobody approves half a command.
func noticeQuestion(question *pb.ChatQuestion) *pb.ChatQuestion {
	if question == nil {
		return nil
	}
	notice := proto.CloneOf(question)
	notice.Text, _ = clip(notice.GetText(), noticeTextLimit)
	notice.Title, _ = clip(notice.GetTitle(), noticeLabelLimit)
	notice.Warning, _ = clip(notice.GetWarning(), noticeLabelLimit)
	detail, isCut := clip(notice.GetDetail(), noticeDetailLimit)
	notice.Detail, notice.IsDetailTruncated = detail, notice.GetIsDetailTruncated() || isCut
	notice.FreeText = ""
	for i, option := range notice.GetOptions() {
		notice.Options[i], _ = clip(option, noticeOptionLimit)
	}
	return notice
}

// clip cuts s to at most limit characters, the last of them an ellipsis.
func clip(s string, limit int) (_ string, isCut bool) {
	if utf8.RuneCountInString(s) <= limit {
		return s, false
	}
	return string([]rune(s)[:limit-1]) + "…", true
}
