package chatpicker

import (
	"context"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type menuTimelineClient struct {
	chatPickerStub
	resp *pb.GetChatTranscriptResponse
	req  *pb.GetChatTranscriptRequest
}

func (c *menuTimelineClient) GetChatTranscript(_ context.Context, req *pb.GetChatTranscriptRequest) (*pb.GetChatTranscriptResponse, error) {
	c.req = req
	if c.resp == nil {
		return &pb.GetChatTranscriptResponse{}, nil
	}
	return c.resp, nil
}

func TestChatPickerNeededFromYouMenuQuestion_ChatPicker_AC262001(t *testing.T) {
	tests := []struct {
		name     string
		resp     *pb.GetChatTranscriptResponse
		sentence string
		want     string
	}{
		{
			name: "trailing menu question replaces final assistant text",
			resp: &pb.GetChatTranscriptResponse{
				FinalAssistantText: "4",
				Messages: []*pb.ChatMessage{
					{Role: "assistant", Kind: "text", Text: "4"},
					{
						Role: "assistant",
						Kind: "question",
						Text: "Allow creation of this file?",
						Question: &pb.ChatQuestion{
							Id:   "agy-approval-1",
							Text: "Allow creation of this file?",
						},
					},
				},
			},
			sentence: "“Served sentence?”",
			want:     "Allow creation of this file?",
		},
		{
			name: "trailing text message falls back to final assistant text",
			resp: &pb.GetChatTranscriptResponse{
				FinalAssistantText: "4",
				Messages: []*pb.ChatMessage{
					{
						Role:     "assistant",
						Kind:     "question",
						Question: &pb.ChatQuestion{Text: "Earlier question?"},
					},
					{Role: "assistant", Kind: "text", Text: "4"},
				},
			},
			sentence: "“Served sentence?”",
			want:     "4",
		},
		{
			name: "trailing blank question falls back to final assistant text",
			resp: &pb.GetChatTranscriptResponse{
				FinalAssistantText: "4",
				Messages: []*pb.ChatMessage{
					{
						Role:     "assistant",
						Kind:     "question",
						Question: &pb.ChatQuestion{Text: "   "},
					},
				},
			},
			sentence: "“Served sentence?”",
			want:     "4",
		},
		{
			name:     "empty response falls back to served attention sentence",
			resp:     &pb.GetChatTranscriptResponse{},
			sentence: "“Served sentence?”",
			want:     "Served sentence?",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := &menuTimelineClient{resp: tc.resp}
			m := newTestModel(c, context.Background(), "s", "")
			s := &pb.Session{
				Id:               "s",
				PrDisplayHeadSha: "abc",
				Attention: &pb.SessionAttention{
					Kind:         pb.AttentionKind_ATTENTION_KIND_QUESTION,
					TargetChatId: "agy-1",
					Since:        timestamppb.New(time.Unix(100, 0)),
					Sentence:     tc.sentence,
				},
			}
			model, cmd := m.Update(SessionMsg{Session: s})
			m = applyTimelineCmd(model.(Model), cmd)

			if c.req == nil {
				t.Fatal("GetChatTranscript was not called")
			}
			if !c.req.GetShouldIncludeActivity() {
				t.Fatal("GetChatTranscript ShouldIncludeActivity = false, want true")
			}
			if c.req.GetMaxMessages() != 1 {
				t.Fatalf("GetChatTranscript MaxMessages = %d, want 1", c.req.GetMaxMessages())
			}
			if got := m.neededQuestion(); got != tc.want {
				t.Fatalf("neededQuestion() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestChatPickerNeededFromYouMenuQuestionPendingQuestion(t *testing.T) {
	tests := []struct {
		name string
		resp *pb.GetChatTranscriptResponse
		want string
	}{
		{
			name: "trailing question",
			resp: &pb.GetChatTranscriptResponse{
				FinalAssistantText: "4",
				Messages: []*pb.ChatMessage{
					{
						Kind:     "question",
						Question: &pb.ChatQuestion{Text: "Allow creation of this file?"},
					},
				},
			},
			want: "Allow creation of this file?",
		},
		{
			name: "blank question text falls back to final assistant text",
			resp: &pb.GetChatTranscriptResponse{
				FinalAssistantText: "4",
				Messages: []*pb.ChatMessage{
					{
						Kind:     "question",
						Question: &pb.ChatQuestion{Text: " \t\n "},
					},
				},
			},
			want: "4",
		},
		{
			name: "nil question payload falls back to final assistant text",
			resp: &pb.GetChatTranscriptResponse{
				FinalAssistantText: "4",
				Messages:           []*pb.ChatMessage{{Kind: "question"}},
			},
			want: "4",
		},
		{
			name: "trailing text message falls back to final assistant text",
			resp: &pb.GetChatTranscriptResponse{
				FinalAssistantText: "4",
				Messages: []*pb.ChatMessage{
					{Kind: "question", Question: &pb.ChatQuestion{Text: "Earlier?"}},
					{Kind: "text", Text: "4"},
				},
			},
			want: "4",
		},
		{
			name: "empty response",
			resp: &pb.GetChatTranscriptResponse{},
			want: "",
		},
		{
			name: "nil response",
			resp: nil,
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := pendingQuestion(tc.resp); got != tc.want {
				t.Fatalf("pendingQuestion() = %q, want %q", got, tc.want)
			}
		})
	}
}
