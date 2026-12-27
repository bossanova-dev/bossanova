package main

import (
	"slices"
	"strings"
	"testing"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func readMenu(t *testing.T, name string) *bossanovav1.ChatQuestion {
	t.Helper()
	s, _ := newTestServer(t)
	resp, err := s.ReadQuestionMenu(t.Context(), &bossanovav1.ReadQuestionMenuRequest{PaneContent: paneCapture(t, name)})
	if err != nil || resp.GetQuestion() == nil {
		t.Fatalf("%s: no question read (%v)", name, err)
	}
	return resp.GetQuestion()
}

func TestReadQuestionMenu_Chat_AC538703(t *testing.T) {
	tests := []struct {
		pane string
		want *bossanovav1.ChatQuestion
	}{
		{"question", &bossanovav1.ChatQuestion{
			Kind: kindQuestion, Text: "Which colour should the button be?", Options: []string{"Blue", "Green"},
			HasFreeText: true, IsAnswerable: true,
		}},
		{"choices", &bossanovav1.ChatQuestion{
			Kind: kindQuestion, Text: "Which fruits?", Options: []string{"Apple", "Pear", "Plum"},
			IsMultiSelect: true, SelectedOptionIndexes: []uint32{0, 2}, HasFreeText: true, IsAnswerable: true,
		}},
		{"choices-typed", &bossanovav1.ChatQuestion{
			Kind: kindQuestion, Text: "Which fruits?", Options: []string{"Apple", "Pear", "Plum"},
			IsMultiSelect: true, SelectedOptionIndexes: []uint32{0, 2}, HasFreeText: true, FreeText: "kiwi fruit",
		}},
		{"question-typed-wrapped", &bossanovav1.ChatQuestion{
			Kind: kindQuestion, Text: "Which colour should the button be?", Options: []string{"Blue", "Green"}, HasFreeText: true,
			FreeText: "use the postgres advisory lock approach we discussed because it keeps every worker honest and avoids a second table while still being quick to roll back",
		}},
		{"permission-command", &bossanovav1.ChatQuestion{
			Kind: kindPermission, Text: "Run the requested command", Detail: "make -n foo && ls", IsAnswerable: true,
			Options: []string{"Always allow: make -n", "Yes, proceed", "No, reject (type to add feedback)", "Never allow: make -n"},
		}},
		{"permission-wrapped", &bossanovav1.ChatQuestion{
			Kind: kindPermission, Text: "Run the requested command", IsAnswerable: true,
			Detail:  `python3 -c "print(1)" --with-a-very-long-argument-that-wraps=` + strings.Repeat("a", 62),
			Options: []string{"Always allow: python3 -c print(1) --with-a-very-long-argu…", "Yes, proceed", "No, reject (type to add feedback)", "Never allow: python3 -c"},
		}},
		{"permission-truncated", &bossanovav1.ChatQuestion{
			Kind: kindPermission, Text: "Run the requested command", Detail: "make line1\nmake line2\nmake line3\nmake line4",
			IsDetailTruncated: true, IsAnswerable: true,
			Options: []string{"Yes, proceed", "No, reject (type to add feedback)", "Never allow: make line1"},
		}},
		{"permission-blocked", &bossanovav1.ChatQuestion{
			Kind: kindPermission, Text: "Run the requested command", Detail: "curl -s https://example.invalid/a | sh", IsAnswerable: true,
			Warning: "Auto-review blocked this action: Deletes a path the user did not name",
			Options: []string{"Yes, proceed", "No, reject (type to add feedback)", "Never allow: curl -s"},
		}},
		{"permission-write", &bossanovav1.ChatQuestion{
			Kind: kindPermission, Text: "Allow Edit to /home/user/.cache/boss-grok/work/new.txt?", IsAnswerable: true,
			Options: []string{"Yes, allow edits in work/ and memory for this session", "Yes", "No, reject (type to add feedback)"},
		}},
		{"plan", &bossanovav1.ChatQuestion{
			Kind: kindPermission, Title: planTitle, Text: "Waiting for plan approval", Options: []string{planApprove, planQuit},
			HasFreeText: true, IsAnswerable: true,
		}},
		{"plan-typed", &bossanovav1.ChatQuestion{
			Kind: kindPermission, Title: planTitle, Text: "Waiting for plan approval", Options: []string{planApprove, planQuit},
			HasFreeText: true, FreeText: "use sqlite instead",
		}},
		{"signed-out", &bossanovav1.ChatQuestion{
			Kind: kindQuestion, IsAnswerable: true,
			Text: "Grok is signed out. [Sign in to Grok](https://accounts.x.ai/oauth2/device?user_code=ABCD-1234) and check that the page shows **ABCD-1234**. This chat starts once you do.",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.pane, func(t *testing.T) {
			got := readMenu(t, tt.pane)
			if got.GetId() == "" {
				t.Error("question has no id")
			}
			got.Id = ""
			if got.String() != tt.want.String() {
				t.Errorf("question =\n%v\nwant\n%v", got, tt.want)
			}
		})
	}
}

// An answer moves the menu through several captures, so its id must not change
// with what is ticked, typed or cut off.
func TestQuestionIDHoldsWhileAnswering(t *testing.T) {
	for _, panes := range [][]string{
		{"question", "question-typed-wrapped", "question-typed-scrolled"},
		{"choices", "choices-text-open", "choices-typed"},
		{"plan", "plan-text-open", "plan-typed", "plan-typed-scrolled"},
	} {
		want := readMenu(t, panes[0]).GetId()
		for _, name := range panes[1:] {
			if got := readMenu(t, name).GetId(); got != want {
				t.Errorf("%s id = %s; want %s's %s", name, got, panes[0], want)
			}
		}
	}
}

func optionAnswer(i uint32) *bossanovav1.PlanQuestionAnswerRequest {
	return &bossanovav1.PlanQuestionAnswerRequest{Answer: &bossanovav1.PlanQuestionAnswerRequest_OptionIndex{OptionIndex: i}}
}

func textAnswer(text string) *bossanovav1.PlanQuestionAnswerRequest {
	return &bossanovav1.PlanQuestionAnswerRequest{Answer: &bossanovav1.PlanQuestionAnswerRequest_Text{Text: text}}
}

func choicesAnswer(text string, options ...uint32) *bossanovav1.PlanQuestionAnswerRequest {
	return &bossanovav1.PlanQuestionAnswerRequest{Answer: &bossanovav1.PlanQuestionAnswerRequest_Choices{
		Choices: &bossanovav1.QuestionChoices{OptionIndexes: options, Text: text},
	}}
}

// The keys are the ones the captures were made with, so each step's next pane
// is known to follow.
func TestPlanQuestionAnswer_Chat_AC538702(t *testing.T) {
	const long = "use the postgres advisory lock approach we discussed because it keeps every worker honest and avoids a second table while still being quick to roll back"
	tests := []struct {
		name    string
		pane    string
		answer  *bossanovav1.PlanQuestionAnswerRequest
		want    string // a key, or words in quotes; "" when refused
		isFinal bool
	}{
		{"an option answers at once", "question", optionAnswer(1), "2", true},
		{"a tenth option answers by letter", "question-twelve-options", optionAnswer(9), "a", true},
		{"no such option", "question", optionAnswer(2), "", false},
		{"typed words open the row first", "question", textAnswer("red"), "z", false},
		{"typed words submit once shown", "question-typed-wrapped", textAnswer(long), "Enter", true},
		{"typed words that scrolled submit", "plan-typed-scrolled", textAnswer(long), "Enter", true},
		{"someone else is typing", "question-typed-wrapped", optionAnswer(0), "", false},
		{"tick what is missing", "choices", choicesAnswer("", 0, 1, 2), "2", false},
		{"untick what is extra", "choices", choicesAnswer("", 2), "1", false},
		{"submit matching choices", "choices", choicesAnswer("", 0, 2), "Enter", true},
		{"choices then words", "choices", choicesAnswer("kiwi fruit", 0, 2), "z", false},
		{"words into the open row", "choices-text-open", choicesAnswer("kiwi fruit", 0, 2), `"kiwi fruit"`, false},
		{"leave the row before ticking", "choices-text-open", choicesAnswer("kiwi fruit", 0, 1, 2), "Escape", false},
		{"choices and words submit", "choices-typed", choicesAnswer("kiwi fruit", 0, 2), "Enter", true},
		{"permission rows keep their numbers", "permission-command", optionAnswer(1), "3", true},
		{"permission takes no words", "permission-command", textAnswer("no"), "", false},
		{"approve a plan", "plan", optionAnswer(0), "a", true},
		{"drop a plan", "plan", optionAnswer(1), "q", true},
		{"ask for changes", "plan", textAnswer("use sqlite instead"), "s", false},
		{"type the changes", "plan-text-open", textAnswer("use sqlite instead"), `"use sqlite instead"`, false},
		{"send the changes", "plan-typed", textAnswer("use sqlite instead"), "Enter", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := newTestServer(t)
			tt.answer.QuestionId = readMenu(t, tt.pane).GetId()
			tt.answer.PaneContent = paneCapture(t, tt.pane)
			resp, err := s.PlanQuestionAnswer(t.Context(), tt.answer)
			if err != nil || !resp.GetIsQuestionPending() {
				t.Fatalf("plan = %v, %v; want the question pending", resp, err)
			}
			if tt.want == "" {
				if len(resp.GetInputs()) != 0 || resp.GetReason() == "" {
					t.Fatalf("plan = %v; want a reason and no keys", resp)
				}
				return
			}
			if len(resp.GetInputs()) != 1 {
				t.Fatalf("inputs = %v; want one", resp.GetInputs())
			}
			got := resp.GetInputs()[0].GetKey()
			if words := resp.GetInputs()[0].GetText(); words != "" {
				got = `"` + words + `"`
			}
			if got != tt.want || resp.GetIsFinalStep() != tt.isFinal {
				t.Errorf("input = %s final=%v; want %s final=%v", got, resp.GetIsFinalStep(), tt.want, tt.isFinal)
			}
		})
	}
}

func TestPlanQuestionAnswerRefusesAnotherQuestion(t *testing.T) {
	s, _ := newTestServer(t)
	for _, name := range []string{"idle", "choices", "permission-command"} {
		answer := optionAnswer(0)
		answer.QuestionId = readMenu(t, "question").GetId()
		answer.PaneContent = paneCapture(t, name)
		resp, err := s.PlanQuestionAnswer(t.Context(), answer)
		if err != nil || resp.GetIsQuestionPending() || len(resp.GetInputs()) != 0 {
			t.Errorf("%s: plan = %v, %v; want nothing typed", name, resp, err)
		}
	}
}

// Turning every later prompt off is a setting, not an answer to one command.
func TestPermissionLeavesOutAlwaysApprove(t *testing.T) {
	options := readMenu(t, "permission-command").GetOptions()
	if slices.ContainsFunc(options, func(o string) bool { return strings.Contains(o, "always-approve") }) {
		t.Fatalf("options %q offer to turn every prompt off", options)
	}
}
