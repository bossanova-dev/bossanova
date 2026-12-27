package main

import (
	"context"
	"slices"

	"github.com/recurser/bossalib/contract/plugin/answertext"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// The keys are the ones testdata/panes/askquestion.provenance.txt records
// moving between captures:
//
//   - Down and Up move the cursor;
//   - Space ticks or clears the box under the cursor;
//   - Enter on an option takes it (single choice) or sends the ticked boxes
//     (several choices): the next question of a call with several, or the
//     whole call on its last question;
//   - Enter on "Write-in..." opens the "Your answer:" field, where Enter sends
//     the words typed and Escape goes back to the rows.
//
// Every step is planned from the pane as the last one left it, so a key agy
// missed is planned again rather than assumed.

const typedInTerminalReason = "answer this question in the terminal: someone is typing an answer there"

type askAnswer struct {
	options []uint32
	words   string
}

// PlanQuestionAnswer plans the next keys of the answer to the menu agy waits
// on, after checking the menu on screen is the question named. See the RPC in
// plugin.proto.
func (s *Server) PlanQuestionAnswer(_ context.Context, req *bossanovav1.PlanQuestionAnswerRequest) (*bossanovav1.PlanQuestionAnswerResponse, error) {
	st := parsePane(req.GetPaneContent())
	if menu, ok := parseAskMenu(st.status); ok {
		if menu.question.GetId() != req.GetQuestionId() {
			return notPending("the agent is no longer waiting on this question"), nil
		}
		want, reason := menu.readAnswer(req)
		if reason != "" {
			return stepRefused(reason), nil
		}
		return menu.planStep(want), nil
	}
	if menu, ok := parseApprovalMenu(st); ok {
		if menu.question.GetId() != req.GetQuestionId() {
			return notPending("the agent is no longer waiting on this permission prompt"), nil
		}
		return menu.planStep(req), nil
	}
	return notPending("the terminal does not show a question"), nil
}

func (m askMenu) readAnswer(req *bossanovav1.PlanQuestionAnswerRequest) (askAnswer, string) {
	var want askAnswer
	switch answer := req.GetAnswer().(type) {
	case *bossanovav1.PlanQuestionAnswerRequest_OptionIndex:
		want.options = []uint32{answer.OptionIndex}
	case *bossanovav1.PlanQuestionAnswerRequest_Text:
		want.words = answertext.OneLine(answer.Text)
	case *bossanovav1.PlanQuestionAnswerRequest_Choices:
		want.options, want.words = slices.Clone(answer.Choices.GetOptionIndexes()), answertext.OneLine(answer.Choices.GetText())
	}
	slices.Sort(want.options)
	want.options = slices.Compact(want.options)
	q := m.question
	switch {
	case len(want.options) == 0 && want.words == "":
		return askAnswer{}, "choose an option or type words"
	case len(want.options) > 0 && int(want.options[len(want.options)-1]) >= len(q.GetOptions()):
		return askAnswer{}, "the question has no such option"
	case !q.GetIsMultiSelect() && (len(want.options) > 1 || (len(want.options) == 1 && want.words != "")):
		return askAnswer{}, "the question takes one choice"
	case want.words != "" && !q.GetHasFreeText():
		return askAnswer{}, "the question offers no row for typed words"
	}
	return want, ""
}

func (m askMenu) planStep(want askAnswer) *bossanovav1.PlanQuestionAnswerResponse {
	if m.cursor == noCursor {
		return stepRefused("answer this question in the terminal: the menu shows no cursor")
	}
	q := m.question
	hasTicks := !q.GetIsMultiSelect() || slices.Equal(q.GetSelectedOptionIndexes(), want.options)
	if m.isWriteInOpen {
		switch {
		case q.GetFreeText() == "" && (want.words == "" || !hasTicks):
			return plannedStep(false, paneKey("Escape"))
		case q.GetFreeText() == "":
			return plannedStep(false, paneText(want.words))
		case hasTicks && squash(q.GetFreeText()) == squash(want.words):
			return plannedStep(true, paneKey("Enter"))
		}
		return stepRefused(typedInTerminalReason)
	}
	if !hasTicks {
		return plannedStep(false, m.tickMoves(want.options)...)
	}
	writeInRow := len(q.GetOptions())
	if want.words != "" && squash(q.GetFreeText()) != squash(want.words) {
		if q.GetIsMultiSelect() && q.GetFreeText() != "" {
			return stepRefused(typedInTerminalReason)
		}
		if m.cursor != writeInRow {
			return plannedStep(false, cursorMoves(m.cursor, writeInRow)...)
		}
		// The words go with the Enter that opens the field, which is never
		// captured empty: what it draws then has not been recorded.
		return plannedStep(false, paneKey("Enter"), paneText(want.words))
	}
	row := m.cursor
	if !q.GetIsMultiSelect() && want.words == "" {
		row = int(want.options[0])
	} else if q.GetIsMultiSelect() {
		// Enter on the write-in row opens it instead of sending the boxes.
		row = min(row, writeInRow-1)
	}
	if m.cursor != row {
		return plannedStep(false, cursorMoves(m.cursor, row)...)
	}
	return plannedStep(true, paneKey("Enter"))
}

// tickMoves visits every box whose tick is not as wanted, top to bottom from
// the cursor's end, and presses Space on it.
func (m askMenu) tickMoves(want []uint32) []*bossanovav1.PaneInput {
	var moves []*bossanovav1.PaneInput
	at := m.cursor
	for i := range m.question.GetOptions() {
		index := uint32(i)
		if slices.Contains(want, index) == slices.Contains(m.question.GetSelectedOptionIndexes(), index) {
			continue
		}
		moves = append(moves, cursorMoves(at, i)...)
		moves = append(moves, paneKey("Space"))
		at = i
	}
	return moves
}

func (m approvalMenu) planStep(req *bossanovav1.PlanQuestionAnswerRequest) *bossanovav1.PlanQuestionAnswerResponse {
	answer, isOption := req.GetAnswer().(*bossanovav1.PlanQuestionAnswerRequest_OptionIndex)
	switch {
	case !m.question.GetIsAnswerable():
		return stepRefused("answer this permission prompt in the terminal")
	case !isOption:
		return stepRefused("choose one of the permission options; this prompt does not take typed text")
	case int(answer.OptionIndex) >= len(m.question.GetOptions()):
		return stepRefused("the permission prompt has no such option")
	case m.cursor != int(answer.OptionIndex):
		return plannedStep(false, cursorMoves(m.cursor, int(answer.OptionIndex))...)
	}
	return plannedStep(true, paneKey("Enter"))
}

func cursorMoves(at, row int) []*bossanovav1.PaneInput {
	key, count := "Down", row-at
	if count < 0 {
		key, count = "Up", -count
	}
	moves := make([]*bossanovav1.PaneInput, 0, count)
	for range count {
		moves = append(moves, paneKey(key))
	}
	return moves
}

func plannedStep(isFinal bool, inputs ...*bossanovav1.PaneInput) *bossanovav1.PlanQuestionAnswerResponse {
	return &bossanovav1.PlanQuestionAnswerResponse{IsQuestionPending: true, Inputs: inputs, IsFinalStep: &isFinal}
}

func stepRefused(reason string) *bossanovav1.PlanQuestionAnswerResponse {
	return &bossanovav1.PlanQuestionAnswerResponse{IsQuestionPending: true, Reason: reason}
}

func notPending(reason string) *bossanovav1.PlanQuestionAnswerResponse {
	return &bossanovav1.PlanQuestionAnswerResponse{Reason: reason}
}

func paneKey(key string) *bossanovav1.PaneInput {
	return &bossanovav1.PaneInput{Input: &bossanovav1.PaneInput_Key{Key: key}}
}

func paneText(text string) *bossanovav1.PaneInput {
	return &bossanovav1.PaneInput{Input: &bossanovav1.PaneInput_Text{Text: text}}
}
