package main

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

func TestPaneStates(t *testing.T) {
	s := newTestServer(t, "signed-in")
	for _, tt := range []struct {
		pane                          string
		isAsking, isWorking, hasLimit bool
	}{
		{pane: "idle"},
		{pane: "working", isWorking: true},
		{pane: "choices", isAsking: true},
		{pane: "permission", isAsking: true},
		{pane: "limited", hasLimit: true},
	} {
		t.Run(tt.pane, func(t *testing.T) {
			pane := paneCapture(t, tt.pane)
			asking, _ := s.HasQuestionPrompt(t.Context(), &bossanovav1.HasQuestionPromptRequest{PaneContent: pane})
			working, _ := s.HasWorkingIndicator(t.Context(), &bossanovav1.HasWorkingIndicatorRequest{PaneContent: pane})
			limit, _ := s.DetectUsageLimit(t.Context(), &bossanovav1.DetectUsageLimitRequest{PaneContent: pane})
			if asking.GetHasPrompt() != tt.isAsking || working.GetIsWorking() != tt.isWorking || limit.GetLimited() != tt.hasLimit {
				t.Errorf("asking %v, working %v, limited %v", asking.GetHasPrompt(), working.GetIsWorking(), limit.GetLimited())
			}
			if limit.GetLimited() && limit.GetResetAt() == nil {
				t.Error("limit has no reset time")
			}
		})
	}
}

// The menu on screen names the question, and the question's file says the rest.
func TestAQuestionIsReadAndAnswered_Chat_AC540502(t *testing.T) {
	s := newTestServer(t, "signed-in")
	data, err := os.ReadFile("testdata/choices.json")
	if err != nil {
		t.Fatal(err)
	}
	var q state.Question
	if err := json.Unmarshal(data, &q); err != nil {
		t.Fatal(err)
	}
	if err := s.runner.dir.SavePending("kjhm9p", q); err != nil {
		t.Fatal(err)
	}
	pane := paneCapture(t, "choices")
	read, err := s.ReadQuestionMenu(t.Context(), &bossanovav1.ReadQuestionMenuRequest{PaneContent: pane})
	if err != nil || !slices.Equal(read.GetQuestion().GetOptions(), q.Options) || !read.GetQuestion().GetIsMultiSelect() {
		t.Fatalf("question = %v, %v", read.GetQuestion(), err)
	}
	// Asked before the agent's first word, it still waits for an answer.
	chat, _ := s.runner.dir.Chat(chatID)
	transcript, err := chat.OpenTranscript()
	if err != nil {
		t.Fatal(err)
	}
	if err := transcript.Add(state.Record{Kind: state.RecordUser, Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if last, err := s.LastTurnIsUser(t.Context(), &bossanovav1.LastTurnIsUserRequest{AgentSessionId: chatID}); err != nil || last.GetIsUser() {
		t.Errorf("question counts as answered: %v, %v", last, err)
	}
	plan := func(id string) *bossanovav1.PlanQuestionAnswerResponse {
		resp, err := s.PlanQuestionAnswer(t.Context(), &bossanovav1.PlanQuestionAnswerRequest{
			PaneContent: pane, QuestionId: id,
			Answer: &bossanovav1.PlanQuestionAnswerRequest_Choices{Choices: &bossanovav1.QuestionChoices{OptionIndexes: []uint32{0, 2}, Text: "extra large"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp := plan(read.GetQuestion().GetId())
	if len(resp.GetInputs()) != 2 || resp.GetInputs()[0].GetText() != "#kjhm9p=1,3;extra large" || resp.GetInputs()[1].GetKey() != "Enter" || !resp.GetIsFinalStep() {
		t.Errorf("plan = %v", resp)
	}
	if other := plan("menu-aaaaaa"); len(other.GetInputs()) != 0 || other.GetIsQuestionPending() {
		t.Errorf("plan for another question = %v", other)
	}
}
