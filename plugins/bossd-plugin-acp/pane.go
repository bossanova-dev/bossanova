package main

import (
	"regexp"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/plugin/answertext"
	"github.com/recurser/bossalib/contract/plugin/statusdetect"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"

	"github.com/recurser/bossd-plugin-acp/internal/state"
	"github.com/recurser/bossd-plugin-acp/internal/terminal"
)

// The client draws these below everything the agent says, so only the last rows
// are read.
const statusRows = 40

var questionRow = regexp.MustCompile(`^#([0-9a-z]{6}) · `)

func lastRows(pane []byte) []string {
	rows := strings.Split(strings.TrimRight(string(statusdetect.StripANSI(pane)), "\n "), "\n")
	rows = rows[max(0, len(rows)-statusRows):]
	for i := range rows {
		rows[i] = strings.TrimSpace(rows[i])
	}
	return rows
}

// questionCode is the code of the question on screen, which is on the last row.
func questionCode(pane []byte) (string, bool) {
	rows := lastRows(pane)
	m := questionRow.FindStringSubmatch(rows[len(rows)-1])
	if m == nil {
		return "", false
	}
	return m[1], true
}

// statusOf returns the rows between the agent's words and the composer's rule,
// nearest the composer first.
func statusOf(pane []byte) []string {
	rows := lastRows(pane)
	rules := 0
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i] != "" && strings.Trim(rows[i], "─") == "" {
			if rules++; rules == 2 {
				above := rows[max(0, i-2):i]
				if len(above) == 2 {
					return []string{above[1], above[0]}
				}
				return above
			}
		}
	}
	return nil
}

func isWorking(pane []byte) bool {
	status := statusOf(pane)
	return len(status) > 0 && strings.HasPrefix(status[0], "● ") && strings.HasSuffix(status[0], terminal.WorkingHint)
}

func usageLimit(pane []byte) (isLimited bool, resetsAt time.Time) {
	for _, row := range statusOf(pane) {
		rest, ok := strings.CutPrefix(row, terminal.LimitHint)
		if !ok {
			continue
		}
		at, _ := time.Parse(time.RFC3339, strings.TrimPrefix(rest, " · resets "))
		return true, at
	}
	return false, time.Time{}
}

const questionIDPrefix = "menu-"

func chatQuestion(code string, q state.Question) *bossanovav1.ChatQuestion {
	out := &bossanovav1.ChatQuestion{
		Id: questionIDPrefix + code, Kind: q.Kind, Title: q.Title, Text: q.Text, Detail: q.Detail,
		Options: q.Options, IsAnswerable: true, IsMultiSelect: q.IsMultiSelect, HasFreeText: q.HasFreeText,
	}
	for i, title := range q.Tabs {
		out.Tabs = append(out.Tabs, &bossanovav1.ChatQuestionTab{Title: title, IsActive: i == q.Active, IsAnswered: i < q.Active})
	}
	return out
}

// planAnswer types the answer as one line that carries the question's code. The
// client takes it for that question only, so an answer that arrives late does
// nothing.
func planAnswer(code string, q state.Question, req *bossanovav1.PlanQuestionAnswerRequest) *bossanovav1.PlanQuestionAnswerResponse {
	a := wantedAnswer(req)
	if err := q.Check(a); err != nil {
		return &bossanovav1.PlanQuestionAnswerResponse{IsQuestionPending: true, Reason: err.Error()}
	}
	return &bossanovav1.PlanQuestionAnswerResponse{
		IsQuestionPending: true,
		IsFinalStep:       proto.Bool(true),
		Inputs: []*bossanovav1.PaneInput{
			{Input: &bossanovav1.PaneInput_Text{Text: a.Line(code)}},
			{Input: &bossanovav1.PaneInput_Key{Key: "Enter"}},
		},
	}
}

func wantedAnswer(req *bossanovav1.PlanQuestionAnswerRequest) state.Answer {
	switch answer := req.GetAnswer().(type) {
	case *bossanovav1.PlanQuestionAnswerRequest_OptionIndex:
		return state.Answer{Options: []int{int(answer.OptionIndex)}}
	case *bossanovav1.PlanQuestionAnswerRequest_Text:
		return state.Answer{Text: answertext.OneLine(answer.Text)}
	case *bossanovav1.PlanQuestionAnswerRequest_Choices:
		a := state.Answer{Text: answertext.OneLine(answer.Choices.GetText())}
		for _, i := range answer.Choices.GetOptionIndexes() {
			a.Options = append(a.Options, int(i))
		}
		return a
	}
	return state.Answer{}
}
