package main

import (
	"context"
	"strings"
	"testing"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"
)

type answerOption func(*bossanovav1.PlanQuestionAnswerRequest)

func pick(index uint32) answerOption {
	return func(r *bossanovav1.PlanQuestionAnswerRequest) {
		r.Answer = &bossanovav1.PlanQuestionAnswerRequest_OptionIndex{OptionIndex: index}
	}
}

func words(text string) answerOption {
	return func(r *bossanovav1.PlanQuestionAnswerRequest) {
		r.Answer = &bossanovav1.PlanQuestionAnswerRequest_Text{Text: text}
	}
}

func ticks(text string, indexes ...uint32) answerOption {
	return func(r *bossanovav1.PlanQuestionAnswerRequest) {
		r.Answer = &bossanovav1.PlanQuestionAnswerRequest_Choices{Choices: &bossanovav1.QuestionChoices{OptionIndexes: indexes, Text: text}}
	}
}

// answerStep is a pane and what is planned on it: named keys, and typed words
// after a "'".
type answerStep struct {
	pane    string
	inputs  string
	isFinal bool
}

func (s answerStep) plan() *bossanovav1.PlanQuestionAnswerResponse {
	var inputs []*bossanovav1.PaneInput
	keys, typed, isTyped := strings.Cut(s.inputs, "'")
	for _, key := range strings.Fields(keys) {
		inputs = append(inputs, paneKey(key))
	}
	if isTyped {
		inputs = append(inputs, paneText(typed))
	}
	return &bossanovav1.PlanQuestionAnswerResponse{IsQuestionPending: true, Inputs: inputs, IsFinalStep: proto.Bool(s.isFinal)}
}

func planOn(t *testing.T, id, pane string, answer answerOption) *bossanovav1.PlanQuestionAnswerResponse {
	t.Helper()
	req := &bossanovav1.PlanQuestionAnswerRequest{QuestionId: id, PaneContent: []byte(pane)}
	answer(req)
	resp, err := newServer(nil, zerolog.Nop()).PlanQuestionAnswer(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// edited is pane with each old, new pair replaced once, for a state of the menu
// no capture holds.
func edited(t *testing.T, pane string, pairs ...string) string {
	t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		next := strings.Replace(pane, pairs[i], pairs[i+1], 1)
		if next == pane {
			t.Fatalf("the pane does not hold %q", pairs[i])
		}
		pane = next
	}
	return pane
}

func TestPlanQuestionAnswer_StepsThroughEachKindOfAnswer_Chat_AC538501(t *testing.T) {
	captured := func(name string) string { return string(readTestdata(t, "panes/"+name+".txt")) }
	single, wrapped := captured("askquestion/single"), captured("askquestion/three_q1_wrapped")
	ticked := edited(t, wrapped, "> 1. [ ]", "  1. [x]", "  3. [ ]", "> 3. [x]")
	approval := captured("question-create-file")
	cases := []struct {
		name   string
		answer answerOption
		steps  []answerStep
	}{
		{"the option under the cursor", pick(0), []answerStep{{single, "Enter", true}}},
		{"another option", pick(2), []answerStep{
			{single, "Down Down", false},
			{edited(t, single, "> 1.", "  1.", "  3.", "> 3."), "Enter", true},
		}},
		{"words", words("Purple"), []answerStep{
			{single, "Down Down Down", false},
			{captured("askquestion/single_on_writein"), "Enter 'Purple", false},
			{captured("askquestion/single_writein_typed"), "Enter", true},
		}},
		{"several options", ticks("", 0, 2), []answerStep{
			{wrapped, "Space Down Down Space", false},
			{ticked, "Enter", true},
		}},
		{"several options and words", ticks("and a sparkle", 0, 2), []answerStep{
			{wrapped, "Space Down Down Space", false},
			{ticked, "Down Down", false},
			{edited(t, ticked, "> 3.", "  3.", "  5.", "> 5."), "Enter 'and a sparkle", false},
			{edited(t, ticked, "> 3.", "  3.", "  5.", "> 5.",
				"  ↑/↓ Navigate · → Next · space Toggle · enter Submit · esc Skip",
				"  Your answer:\n  and a\nsparkle\n  enter Submit · esc Back"), "Enter", true},
		}},
		{"a permission", pick(1), []answerStep{
			{approval, "Down", false},
			{edited(t, approval, "> 1. Yes", "  1. Yes", "  2. Yes", "> 2. Yes"), "Enter", true},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := readAskMenu(t, []byte(tc.steps[0].pane)).GetId()
			for i, step := range tc.steps {
				if got := planOn(t, id, step.pane, tc.answer); !proto.Equal(got, step.plan()) {
					t.Fatalf("step %d: plan = %v, want %v", i+1, got, step.plan())
				}
			}
		})
	}
}

func TestPlanQuestionAnswer_NeverAnswersAnotherQuestion(t *testing.T) {
	q1 := string(readTestdata(t, "panes/askquestion/two_q1.txt"))
	id := readAskMenu(t, []byte(q1)).GetId()
	approval := string(readTestdata(t, "panes/question-create-file.txt"))
	approvalID := readAskMenu(t, []byte(approval)).GetId()
	for name, plan := range map[string]*bossanovav1.PlanQuestionAnswerResponse{
		"the next question":     planOn(t, id, string(readTestdata(t, "panes/askquestion/two_q2.txt")), pick(0)),
		"the call was answered": planOn(t, id, string(readTestdata(t, "panes/askquestion/two_answered.txt")), pick(0)),
		"another file's approval": planOn(t, approvalID, edited(t, approval,
			"/private/tmp/project/hello.txt", "/private/tmp/project/other.txt"), pick(0)),
	} {
		if plan.GetIsQuestionPending() || len(plan.GetInputs()) > 0 {
			t.Errorf("%s: plan = %v, want nothing typed", name, plan)
		}
	}
	typed := string(readTestdata(t, "panes/askquestion/single_writein_typed.txt"))
	if plan := planOn(t, readAskMenu(t, []byte(typed)).GetId(), typed, pick(0)); len(plan.GetInputs()) > 0 || plan.GetReason() == "" {
		t.Errorf("over words typed in the terminal: plan = %v, want a refusal", plan)
	}
}
