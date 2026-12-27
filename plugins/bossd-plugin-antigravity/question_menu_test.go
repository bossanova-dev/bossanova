package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"
)

func readAskMenu(t *testing.T, pane []byte) *bossanovav1.ChatQuestion {
	t.Helper()
	resp, err := newServer(nil, zerolog.Nop()).ReadQuestionMenu(context.Background(), &bossanovav1.ReadQuestionMenuRequest{PaneContent: pane})
	if err != nil {
		t.Fatal(err)
	}
	return resp.GetQuestion()
}

func askTabs(active, count int) []*bossanovav1.ChatQuestionTab {
	var tabs []*bossanovav1.ChatQuestionTab
	for i := 1; i <= count; i++ {
		tabs = append(tabs, &bossanovav1.ChatQuestionTab{Title: fmt.Sprintf("Question %d", i), IsActive: i == active})
	}
	return tabs
}

func TestReadQuestionMenu_ReadsEveryCapturedAskQuestionMenu(t *testing.T) {
	ask := func(words string, edit func(*bossanovav1.ChatQuestion), options ...string) *bossanovav1.ChatQuestion {
		q := &bossanovav1.ChatQuestion{Kind: "question", Text: words, Options: options, Id: askQuestionID(words, options), HasFreeText: true, IsAnswerable: true}
		edit(q)
		return q
	}
	colours := []string{"Red (warm)", "Green (calm)", "Blue (cool)"}
	effects := []string{"Shadow (depth)", "Glow (light)", "Border (outline)"}
	cases := []struct {
		fixture string
		want    *bossanovav1.ChatQuestion
	}{
		{"single", ask("Which colour should the button be?", func(*bossanovav1.ChatQuestion) {}, colours...)},
		{"single_on_writein", ask("Which colour should the button be?", func(*bossanovav1.ChatQuestion) {}, colours...)},
		{"single_writein_typed", ask("Which colour should the button be?", func(q *bossanovav1.ChatQuestion) { q.FreeText, q.IsAnswerable = "Purple", false }, colours...)},
		{"two_q1", ask("Which size should the button be?", func(q *bossanovav1.ChatQuestion) { q.Tabs = askTabs(1, 2) }, "Small (compact)", "Large (prominent)")},
		{"two_q2", ask("Which effects should the button have?", func(q *bossanovav1.ChatQuestion) {
			q.Tabs, q.IsMultiSelect = askTabs(2, 2), true
		}, effects...)},
		{"two_q2_space", ask("Which effects should the button have?", func(q *bossanovav1.ChatQuestion) {
			q.Tabs, q.IsMultiSelect, q.SelectedOptionIndexes = askTabs(2, 2), true, []uint32{0}
		}, effects...)},
		{"two_q1_back", ask("Which size should the button be?", func(q *bossanovav1.ChatQuestion) {
			q.Tabs, q.SelectedOptionIndexes = askTabs(1, 2), []uint32{0}
		}, "Small (compact)", "Large (prominent)")},
		{"three_q1_wrapped", ask("Which effects should the button have? (Already chosen: size, colour, label. Assumed kept: padding, focus ring, keyboard shortcut, tooltip and the pressed state.)", func(q *bossanovav1.ChatQuestion) {
			q.Tabs, q.IsMultiSelect = askTabs(1, 3), true
		}, "(Recommended) All of the depth effects together (outer shadow, inner shadow, raised edge, highlight on hover, darker when pressed)",
			"(Recommended) Glow (a soft light around the edge)", "Border (outline)", "Gradient (two colours)")},
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			if got := readAskMenu(t, readTestdata(t, "panes/askquestion/"+tc.fixture+".txt")); !proto.Equal(got, tc.want) {
				t.Fatalf("question = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReadQuestionMenu_KeepsTheAskQuestionIdWhileSomeoneAnswers(t *testing.T) {
	q2 := readAskMenu(t, readTestdata(t, "panes/askquestion/two_q2.txt")).GetId()
	if got := readAskMenu(t, readTestdata(t, "panes/askquestion/two_q2_space.txt")).GetId(); got != q2 {
		t.Fatalf("id after Space = %q, want %q", got, q2)
	}
	if readAskMenu(t, readTestdata(t, "panes/askquestion/two_q1.txt")).GetId() == q2 {
		t.Fatal("two questions of one call read with the same id")
	}
}

func TestReadQuestionMenu_ReadsNoAskQuestionMenuThatIsNotShown(t *testing.T) {
	staleMenu := string(readTestdata(t, "panes/askquestion/single.txt"))
	cut := strings.LastIndex(staleMenu, "esc to cancel")
	cases := map[string][]byte{
		"answered":                  readTestdata(t, "panes/askquestion/two_answered.txt"),
		"the trust modal":           readTestdata(t, "panes/trust-dialog.txt"),
		"idle after a turn":         readTestdata(t, "panes/idle-after-turn.txt"),
		"a menu cut off its footer": []byte(staleMenu[:cut]),
		"an empty pane":             nil,
	}
	for name, pane := range cases {
		t.Run(name, func(t *testing.T) {
			if got := readAskMenu(t, pane); got != nil {
				t.Fatalf("question = %v, want none", got)
			}
		})
	}
}

func TestReadQuestionMenu_ApprovalFixtures(t *testing.T) {
	staleMenuInScrollback := strings.Replace(string(readTestdata(t, "panes/idle-after-turn.txt")), "  done\n",
		"  1. Yes, allow creation\n  2. No, deny creation\n  ↑/↓ Navigate · f full diff\n> 1. yes please\n  done\n", 1)
	task := string(readTestdata(t, "panes/working-background-task.txt"))
	countWithoutTray := withoutTray(t, task)
	trayWithoutCount := strings.Replace(task, " · 1 task(s) · /tasks", "", 1)

	wantApprovalOptions := []string{
		"Yes, allow creation",
		"Yes, and always allow non-workspace access",
		"No, deny creation",
	}

	wantApprovalDetail := "/private/tmp/project/hello.txt  +1\n  1  +  hi\nReason: outside workspace"

	tests := []struct {
		name         string
		pane         string
		wantApproval bool
	}{
		{name: "approval menu", pane: "panes/question-create-file.txt", wantApproval: true},
		{name: "trust modal", pane: "panes/trust-dialog.txt"},
		{name: "generating", pane: "panes/working-frame-01.txt"},
		{name: "thinking summary", pane: "panes/working-frame-12.txt"},
		{name: "editing files", pane: "panes/working-frame-14.txt"},
		{name: "idle after a turn", pane: "panes/idle-after-turn.txt"},
		{name: "slash command menu", pane: "panes/slash-menu.txt"},
		{name: "idle auto-mode placeholder", pane: "panes/idle-auto-mode.txt"},
		{name: "idle default mode", pane: "panes/idle-default-mode.txt"},
		{name: "resumed conversation", pane: "panes/resume-interactive.txt"},
		{name: "pasted multi-line input", pane: "panes/pasted-multiline-before-enter.txt"},
		{name: "first ctrl+c", pane: "panes/exit-after-one-ctrl-c.txt"},
		{name: "exited", pane: "panes/after-exit.txt"},
		{name: "stale menu and numbered user turn in scrollback", pane: "inline:" + staleMenuInScrollback},
		{name: "background command in the job tray", pane: "panes/working-background-task.txt"},
		{name: "timer in the job tray", pane: "panes/working-background-timer.txt"},
		{name: "subagent in the job tray", pane: "panes/working-subagent.txt"},
		{name: "job count without its tray", pane: "inline:" + countWithoutTray},
		{name: "job tray without the count", pane: "inline:" + trayWithoutCount},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var content []byte
			if inline, ok := strings.CutPrefix(tt.pane, "inline:"); ok {
				content = []byte(inline)
			} else {
				content = readTestdata(t, tt.pane)
			}
			var plainID string
			for _, variant := range []struct {
				name    string
				content []byte
			}{{"plain", content}, {"ansi", colorize(content)}} {
				got := readAskMenu(t, variant.content)
				if !tt.wantApproval {
					if got != nil {
						t.Errorf("%s: question = %v, want nil", variant.name, got)
					}
					continue
				}
				if got == nil {
					t.Fatalf("%s: question = nil, want approval question", variant.name)
				}
				if got.GetText() != "Allow creation of this file?" {
					t.Errorf("%s: text = %q, want %q", variant.name, got.GetText(), "Allow creation of this file?")
				}
				if !slices.Equal(got.GetOptions(), wantApprovalOptions) {
					t.Errorf("%s: options = %q, want %q", variant.name, got.GetOptions(), wantApprovalOptions)
				}
				if !got.GetIsAnswerable() {
					t.Errorf("%s: is_answerable = false, want true", variant.name)
				}
				if got.GetTitle() != "Create file" || got.GetDetail() != wantApprovalDetail {
					t.Errorf("%s: title %q, detail %q, want what agy asks to do", variant.name, got.GetTitle(), got.GetDetail())
				}
				if got.GetKind() != "permission" {
					t.Errorf("%s: kind = %q, want %q", variant.name, got.GetKind(), "permission")
				}
				if !strings.HasPrefix(got.GetId(), "agy-approval-") || len(got.GetId()) <= len("agy-approval-") {
					t.Errorf("%s: id = %q, want prefix %q with digest", variant.name, got.GetId(), "agy-approval-")
				}
				if variant.name == "plain" {
					plainID = got.GetId()
				} else if got.GetId() != plainID {
					t.Errorf("ansi id = %q, want same as plain id %q", got.GetId(), plainID)
				}
			}
		})
	}
}

func TestReadQuestionMenu_ApprovalIDStability(t *testing.T) {
	raw := string(readTestdata(t, "panes/question-create-file.txt"))
	base := readAskMenu(t, []byte(raw))
	if base == nil {
		t.Fatal("base approval question = nil, want question")
	}
	if !strings.HasPrefix(base.GetId(), "agy-approval-") {
		t.Fatalf("base id = %q, want prefix %q", base.GetId(), "agy-approval-")
	}

	movedRaw := strings.Replace(raw, "> 1. Yes, allow creation", "  1. Yes, allow creation", 1)
	movedRaw = strings.Replace(movedRaw, "  2. Yes, and always allow non-workspace access", "> 2. Yes, and always allow non-workspace access", 1)
	if movedRaw == raw {
		t.Fatal("cursor move fixture mutation did not change pane")
	}
	moved := readAskMenu(t, []byte(movedRaw))
	if moved == nil {
		t.Fatal("moved cursor question = nil, want question")
	}
	if moved.GetId() != base.GetId() {
		t.Errorf("id after cursor move = %q, want %q", moved.GetId(), base.GetId())
	}

	otherPathRaw := strings.Replace(raw, "/private/tmp/project/hello.txt", "/private/tmp/project/other.txt", 1)
	if otherPathRaw == raw {
		t.Fatal("path fixture mutation did not change pane")
	}
	otherPath := readAskMenu(t, []byte(otherPathRaw))
	if otherPath == nil {
		t.Fatal("other path question = nil, want question")
	}
	if otherPath.GetId() == base.GetId() {
		t.Errorf("id with different path = %q, want different from %q", otherPath.GetId(), base.GetId())
	}
}
