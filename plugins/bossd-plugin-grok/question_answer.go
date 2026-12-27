package main

import (
	"context"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/recurser/bossalib/contract/plugin/answertext"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// An answer is entered one step at a time, each planned from a fresh capture,
// so a menu that changed between keys is never answered blind.

const (
	reasonTypingInTerminal = "answer this question in the terminal: someone is typing an answer there"
	reasonNoSuchOption     = "the question has no such option"
	reasonEmptyAnswer      = "choose an option or type an answer"
)

// wantedAnswer is the answer a request carries: the options to choose and the
// words for the free-text row.
type wantedAnswer struct {
	options []uint32
	text    string
}

func readAnswer(req *bossanovav1.PlanQuestionAnswerRequest) wantedAnswer {
	switch answer := req.GetAnswer().(type) {
	case *bossanovav1.PlanQuestionAnswerRequest_OptionIndex:
		return wantedAnswer{options: []uint32{answer.OptionIndex}}
	case *bossanovav1.PlanQuestionAnswerRequest_Text:
		return wantedAnswer{text: answertext.OneLine(answer.Text)}
	case *bossanovav1.PlanQuestionAnswerRequest_Choices:
		return wantedAnswer{options: answer.Choices.GetOptionIndexes(), text: answertext.OneLine(answer.Choices.GetText())}
	}
	return wantedAnswer{}
}

// PlanQuestionAnswer plans the next keys of the answer to the question on
// screen, after checking it is the one named. See the RPC in plugin.proto.
func (s *Server) PlanQuestionAnswer(_ context.Context, req *bossanovav1.PlanQuestionAnswerRequest) (*bossanovav1.PlanQuestionAnswerResponse, error) {
	m, ok := readPane(req.GetPaneContent()).menu()
	if !ok {
		return notPending("the terminal does not show a question"), nil
	}
	if m.question.GetId() != req.GetQuestionId() {
		return notPending("the agent is no longer waiting on this question"), nil
	}
	return m.plan(readAnswer(req)), nil
}

// isTyped reports whether the free-text field holds the words being answered.
// A field too small for them shows only their end.
func (m menu) isTyped(text string) bool {
	return strings.HasSuffix(unspaced(text), unspaced(m.question.GetFreeText()))
}

func (m menu) plan(want wantedAnswer) *bossanovav1.PlanQuestionAnswerResponse {
	q := m.question
	for _, i := range want.options {
		if int(i) >= len(m.keys) {
			return stepRefused(reasonNoSuchOption)
		}
	}
	switch {
	case len(want.options) == 0 && want.text == "":
		return stepRefused(reasonEmptyAnswer)
	case want.text != "" && !q.GetHasFreeText():
		return stepRefused("this question takes one of its options, not typed words")
	case !m.isTyped(want.text):
		return stepRefused(reasonTypingInTerminal)
	case q.GetIsMultiSelect():
		return m.planChoices(want)
	case len(want.options)+min(len(want.text), 1) != 1:
		return stepRefused("the question takes one choice: an option or typed words")
	case want.text != "":
		return m.planText(want.text)
	case m.isTextOpen:
		// Keys go to the free-text field until it is left.
		return plannedStep(false, paneKey("Escape"))
	default:
		return plannedStep(true, paneKey(m.keys[want.options[0]]))
	}
}

// planChoices ticks or unticks the next box that differs from the answer, then
// fills the free-text row, then submits with Enter. The next capture shows what
// each step changed, so a key that went astray is put right before submitting.
func (m menu) planChoices(want wantedAnswer) *bossanovav1.PlanQuestionAnswerResponse {
	for i, key := range m.keys {
		isTicked := slices.Contains(m.question.GetSelectedOptionIndexes(), uint32(i))
		if isTicked == slices.Contains(want.options, uint32(i)) {
			continue
		}
		if m.isTextOpen {
			return plannedStep(false, paneKey("Escape"))
		}
		return plannedStep(false, paneKey(key))
	}
	if want.text != "" {
		return m.planText(want.text)
	}
	return plannedStep(true, paneKey("Enter"))
}

// planText opens the free-text field, types the words into it, then submits.
func (m menu) planText(text string) *bossanovav1.PlanQuestionAnswerResponse {
	switch {
	case !m.isTextOpen && m.isPlan:
		return plannedStep(false, paneKey("s"))
	case !m.isTextOpen:
		return plannedStep(false, paneKey(freeTextKey))
	case m.question.GetFreeText() == "":
		return plannedStep(false, &bossanovav1.PaneInput{Input: &bossanovav1.PaneInput_Text{Text: text}})
	default:
		return plannedStep(true, paneKey("Enter"))
	}
}

func notPending(reason string) *bossanovav1.PlanQuestionAnswerResponse {
	return &bossanovav1.PlanQuestionAnswerResponse{Reason: reason}
}

// stepRefused keeps the question pending and types nothing, saying why.
func stepRefused(reason string) *bossanovav1.PlanQuestionAnswerResponse {
	return &bossanovav1.PlanQuestionAnswerResponse{IsQuestionPending: true, Reason: reason}
}

func plannedStep(isFinal bool, input *bossanovav1.PaneInput) *bossanovav1.PlanQuestionAnswerResponse {
	return &bossanovav1.PlanQuestionAnswerResponse{IsQuestionPending: true, Inputs: []*bossanovav1.PaneInput{input}, IsFinalStep: proto.Bool(isFinal)}
}

func paneKey(key string) *bossanovav1.PaneInput {
	return &bossanovav1.PaneInput{Input: &bossanovav1.PaneInput_Key{Key: key}}
}
