package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"
)

// The quoted_* panes are Claude Code 2.1.337's AskUserQuestion menu with a
// long question drawn in a "│" quote block: quoted_operator as the operator's
// terminal showed it, quoted_untouched and quoted_narrow as `tmux
// capture-pane -p` returned them in a 120- and a 44-column pane. The ask_*
// panes are Claude Code 2.1.341's "Ask" layout, captured in a 120x50 pane
// (ask_single_narrow at 40 columns). Only the scratch project path is
// redacted.

var parkOptions = []string{"I will review on GitHub (Recommended)", "Approve #13189 now", "Approve all three"}

// parkQuestion is the quoted panes' question as the transcript records it.
const parkQuestion = "Three more PRs passed verify and are parked only for human review: bossanova #5009 BOS-2884 seal " +
	"organization notes on every client, freshclaim #13189 fix concession checks, and bossanova #5011 tidy docs. " +
	"How do you want to handle the new three?"

func TestReadQuestionMenu_ReadsTheQuotedQuestion(t *testing.T) {
	operatorText := "Three more PRs passed verify and are parked only for human review: bossanova #5009 BOS-2884 seal " +
		"organization notes on every client ... How do you want to handle the new three?"
	operatorOptions := []string{"I'll review on GitHub (Recommended)", "Approve #13189 now", "Approve all three"}
	cases := []struct {
		fixture string
		text    string
		options []string
	}{
		{"quoted_operator", operatorText, operatorOptions},
		{"quoted_untouched", parkQuestion, parkOptions},
		// The footer wraps over two lines in a narrow pane.
		{"quoted_narrow", parkQuestion, parkOptions},
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			got := readMenu(t, capturedMenu(t, tc.fixture))
			want := &bossanovav1.ChatQuestion{
				Kind: questionKindQuestion, Text: tc.text, Options: tc.options,
				Id:           questionID("New parks", tc.text, tc.options),
				IsAnswerable: true, HasFreeText: true,
			}
			if !proto.Equal(got, want) {
				t.Fatalf("question =\n%v\nwant\n%v", got, want)
			}
		})
	}
}

func TestPlanQuestionAnswer_AnswersTheQuotedQuestion(t *testing.T) {
	// The id the transcript gives the question: the menu on screen agrees
	// with it, so no transcript is needed to accept the answer.
	parkID := questionID("New parks", parkQuestion, parkOptions)
	cases := []struct {
		name    string
		fixture string
		answer  func(*bossanovav1.PlanQuestionAnswerRequest)
		want    *bossanovav1.PlanQuestionAnswerResponse
	}{
		{"an option by its digit", "quoted_untouched", option(1), wantStep(true, key("2"))},
		{"typed words in the free-text row", "quoted_untouched", words("Approve #5009 too"),
			wantStep(true, key("4"), typed("Approve #5009 too"), key("Enter"))},
		{"an option in a narrow pane", "quoted_narrow", option(2), wantStep(true, key("3"))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			if got := plan(t, planRequest(parkID, capturedMenu(t, tc.fixture), tc.answer)); !proto.Equal(got, tc.want) {
				t.Fatalf("plan = %v, want %v", got, tc.want)
			}
		})
	}
	t.Run("the operator's pane by the id its menu goes by", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		pane := capturedMenu(t, "quoted_operator")
		got := plan(t, planRequest(readMenu(t, pane).GetId(), pane, option(1)))
		if want := wantStep(true, key("2")); !proto.Equal(got, want) {
			t.Fatalf("plan = %v, want %v", got, want)
		}
	})
}

func TestReadQuestionMenu_ReadsTheAskLayout(t *testing.T) {
	colours := []string{"Red", "Green", "Blue"}
	colour := func(freeText string) *bossanovav1.ChatQuestion {
		return &bossanovav1.ChatQuestion{
			Kind: questionKindQuestion, Text: "Pick a colour", Options: colours, Id: colourID,
			IsAnswerable: freeText == "", HasFreeText: true, FreeText: freeText,
		}
	}
	fruits := []string{"Apple", "Banana", "Cherry"}
	fruit := func(selected []uint32, freeText string) *bossanovav1.ChatQuestion {
		return &bossanovav1.ChatQuestion{
			Kind: questionKindQuestion, Text: "Which fruits do you like?", Options: fruits,
			Id:            questionID("Fruit", "Which fruits do you like?", fruits),
			IsMultiSelect: true, SelectedOptionIndexes: selected, IsAnswerable: freeText == "",
			HasFreeText: true, FreeText: freeText,
		}
	}
	sizes := []string{"Small", "Large"}
	toppings := []string{"Cheese", "Olives"}
	cases := []struct {
		fixture string
		want    *bossanovav1.ChatQuestion
	}{
		{"ask_single_untouched", colour("")},
		// ask_single_untouched, then 4 and the words "Teal".
		{"ask_single_freetext_typed", colour("Teal")},
		// A narrow pane shortens the footer.
		{"ask_single_narrow", colour("")},
		{"ask_multi_untouched", fruit(nil, "")},
		// ask_multi_untouched, then Space.
		{"ask_multi_space1", fruit([]uint32{0}, "")},
		// ask_multi_space1, then Down, Down, Down and the words "Durian".
		{"ask_multi_freetext_typed", fruit([]uint32{0}, "Durian")},
		// Two questions in one call: the shown tab is marked only by colour.
		{"ask_two_tab1", &bossanovav1.ChatQuestion{
			Kind: questionKindQuestion, Text: "Which size?", Options: sizes,
			Id: questionID("", "Which size?", sizes), HasFreeText: true, IsAnswerable: true,
			Tabs: []*bossanovav1.ChatQuestionTab{tab("Size", false, false), tab("Toppings", false, false), submitTab(false)},
		}},
		// ask_two_tab1, then 1: Small chosen, the menu moves to tab 2.
		{"ask_two_tab2", &bossanovav1.ChatQuestion{
			Kind: questionKindQuestion, Text: "Which toppings?", Options: toppings,
			Id: questionID("", "Which toppings?", toppings), IsMultiSelect: true, HasFreeText: true, IsAnswerable: true,
			Tabs: []*bossanovav1.ChatQuestionTab{tab("Size", false, true), tab("Toppings", false, false), submitTab(false)},
		}},
		// ask_two_tab2, then Left: back on tab 1, which marks Small chosen.
		{"ask_two_tab1_back", &bossanovav1.ChatQuestion{
			Kind: questionKindQuestion, Text: "Which size?", Options: sizes, SelectedOptionIndexes: []uint32{0},
			Id: questionID("", "Which size?", sizes), HasFreeText: true, IsAnswerable: true,
			Tabs: []*bossanovav1.ChatQuestionTab{tab("Size", false, true), tab("Toppings", false, false), submitTab(false)},
		}},
		// ask_two_tab1_back, then Right, Space, Down, Down, Down: on the Next row, Toppings now answered.
		{"ask_two_next_row", &bossanovav1.ChatQuestion{
			Kind: questionKindQuestion, Text: "Which toppings?", Options: toppings, SelectedOptionIndexes: []uint32{0},
			Id: questionID("", "Which toppings?", toppings), IsMultiSelect: true, HasFreeText: true, IsAnswerable: true,
			Tabs: []*bossanovav1.ChatQuestionTab{tab("Size", false, true), tab("Toppings", false, true), submitTab(false)},
		}},
		// ask_two_next_row, then Enter: the review tab, which draws a footer.
		{"ask_two_review", &bossanovav1.ChatQuestion{
			Kind: questionKindQuestion, Text: "Size:      Small Toppings:  Cheese",
			Options: []string{"Submit answers", "Cancel"}, IsAnswerable: true,
			Id:   questionID("Submit", "Size:      Small Toppings:  Cheese", []string{"Submit answers", "Cancel"}),
			Tabs: []*bossanovav1.ChatQuestionTab{tab("Size", false, true), tab("Toppings", false, true), submitTab(true)},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			if got := readMenu(t, capturedMenu(t, tc.fixture)); !proto.Equal(got, tc.want) {
				t.Fatalf("question =\n%v\nwant\n%v", got, tc.want)
			}
		})
	}
}

func TestPlanQuestionAnswer_StepsThroughTheAskLayout(t *testing.T) {
	t.Run("a single choice by digit, words by the free-text row", func(t *testing.T) {
		stepThrough(t, colourID, option(2), []string{capturedMenu(t, "ask_single_untouched")},
			[]*bossanovav1.PlanQuestionAnswerResponse{wantStep(true, key("3"))})
		stepThrough(t, colourID, words("Teal"), []string{capturedMenu(t, "ask_single_narrow")},
			[]*bossanovav1.PlanQuestionAnswerResponse{wantStep(true, key("4"), typed("Teal"), key("Enter"))})
	})
	t.Run("several choices tick, type, then Submit", func(t *testing.T) {
		fruitID := readMenu(t, capturedMenu(t, "ask_multi_untouched")).GetId()
		onFreeText := strings.NewReplacer(
			"  ❯ 1. [✔] Apple", "    1. [✔] Apple",
			"    4. [ ] Type something else", "  ❯ 4. [ ] Type something else",
		).Replace(capturedMenu(t, "ask_multi_space1"))
		// The recorded keys: Space; Down, Down, Down and the words; Down; Enter.
		stepThrough(t, fruitID, choices("Durian", 0),
			[]string{
				capturedMenu(t, "ask_multi_untouched"),
				capturedMenu(t, "ask_multi_space1"),
				onFreeText,
				capturedMenu(t, "ask_multi_freetext_typed"),
				capturedMenu(t, "ask_multi_submit_row"),
			},
			[]*bossanovav1.PlanQuestionAnswerResponse{
				wantStep(false, key("Space")),
				wantStep(false, keys("Down", "Down", "Down")...),
				wantStep(false, typed("Durian")),
				wantStep(false, key("Down")),
				wantStep(true, key("Enter")),
			})
	})
	t.Run("each tab, its Next row, then the review tab", func(t *testing.T) {
		sizeID := readMenu(t, capturedMenu(t, "ask_two_tab1")).GetId()
		toppingsID := readMenu(t, capturedMenu(t, "ask_two_tab2")).GetId()
		reviewID := readMenu(t, capturedMenu(t, "ask_two_review")).GetId()
		stepThrough(t, sizeID, option(0), []string{capturedMenu(t, "ask_two_tab1")},
			[]*bossanovav1.PlanQuestionAnswerResponse{wantStep(true, key("1"))})
		stepThrough(t, toppingsID, choices("", 0),
			[]string{capturedMenu(t, "ask_two_tab2"), capturedMenu(t, "ask_two_next_row")},
			[]*bossanovav1.PlanQuestionAnswerResponse{wantStep(false, key("Space")), wantStep(true, key("Enter"))})
		stepThrough(t, reviewID, option(0), []string{capturedMenu(t, "ask_two_review")},
			[]*bossanovav1.PlanQuestionAnswerResponse{wantStep(true, key("1"))})
	})
}

// A menu the daemon does not see is one it types a message into.
func TestEveryCapturedQuestionMenuBlocksInput(t *testing.T) {
	panes, err := filepath.Glob(filepath.Join("testdata", "panes", "askuserquestion", "*.txt"))
	if err != nil || len(panes) == 0 {
		t.Fatalf("no captured menus: %v", err)
	}
	for _, pane := range panes {
		name := strings.TrimSuffix(filepath.Base(pane), ".txt")
		t.Run(name, func(t *testing.T) {
			resp, err := newServer(nil, zerolog.Nop()).HasQuestionPrompt(context.Background(),
				&bossanovav1.HasQuestionPromptRequest{PaneContent: []byte(capturedMenu(t, name))})
			if err != nil {
				t.Fatal(err)
			}
			if !resp.GetHasPrompt() || !resp.GetBlocksInput() {
				t.Errorf("has_prompt = %v, blocks_input = %v, want both true", resp.GetHasPrompt(), resp.GetBlocksInput())
			}
		})
	}
}
