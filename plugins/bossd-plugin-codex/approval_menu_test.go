package main

import (
	"os"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestReadQuestionMenu_ReadsAndAnswersTheApprovalMenu_Chat_AC538503(t *testing.T) {
	raw, err := os.ReadFile("testdata/panes/question.txt")
	if err != nil {
		t.Fatal(err)
	}
	pane := string(raw)
	got := readCard(t, pane)
	want := &bossanovav1.ChatQuestion{
		Id: got.GetId(), Kind: "permission", IsAnswerable: true,
		Text:    "Would you like to run the following command?",
		Detail:  "  $ printf 'hello\n  ' > /tmp/codex-approval-test.txt && ls -l /tmp/codex-approval-test.txt && cat /tmp/codex-approval-test.txt",
		Options: []string{"Yes, proceed", "No, and tell Codex what to do differently"},
	}
	if !proto.Equal(got, want) {
		t.Fatalf("question = %v, want %v", got, want)
	}
	moved := strings.NewReplacer("› 1.", "  1.", "  2. No", "› 2. No").Replace(pane)
	for i, step := range []struct {
		pane string
		want *bossanovav1.PlanQuestionAnswerResponse
	}{
		{pane, cardStep(false, codexPaneKey("Down"))},
		{moved, cardStep(true, codexPaneKey("Enter"))},
	} {
		if plan := planCard(t, got.GetId(), step.pane, optionAnswer(1)); !proto.Equal(plan, step.want) {
			t.Fatalf("step %d: plan = %v, want %v", i+1, plan, step.want)
		}
	}
	other := strings.Replace(pane, "  $ printf 'hello", "  $ printf 'goodbye", 1)
	if plan := planCard(t, got.GetId(), other, optionAnswer(0)); plan.GetIsQuestionPending() {
		t.Fatalf("over another command's approval: plan = %v, want nothing typed", plan)
	}
}
