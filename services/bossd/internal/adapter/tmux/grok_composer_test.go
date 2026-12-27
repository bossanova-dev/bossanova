package tmux

import (
	"strings"
	"testing"
)

// The panes are real Grok 1.0.116 screens (testdata/panes/grok_panes_provenance.txt).
func TestSubmissionReadsGrokComposer(t *testing.T) {
	longPlan := strings.Repeat("a line of the plan\n", 14)
	tests := []struct {
		name, fixture, payload string
		wantSubmitted          bool
		wantQueued             bool
	}{
		{name: "sent to an idle chat", fixture: "grok_composer_idle_styled_real.txt", payload: "please say hello", wantSubmitted: true},
		{name: "still typed", fixture: "grok_composer_draft_styled_real.txt", payload: "please finish this later"},
		{name: "still a folded paste", fixture: "grok_composer_paste_styled_real.txt", payload: longPlan},
		{name: "still typed under the skill menu", fixture: "grok_composer_menu_styled_real.txt", payload: "/boss-plan"},
		{name: "queued behind a running turn", fixture: "grok_queued_midturn_real.txt", payload: "please say hello", wantSubmitted: true, wantQueued: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pane := boxGrokComposer(plainText(readPaneFixture(t, tc.fixture)), sendPlanReadyMarker)
			if got := multiLineSubmitted(pane, tc.payload); got != tc.wantSubmitted {
				t.Errorf("submitted = %v, want %v", got, tc.wantSubmitted)
			}
			if got := paneShowsPayloadQueued(pane, tc.payload); got != tc.wantQueued {
				t.Errorf("queued = %v, want %v", got, tc.wantQueued)
			}
		})
	}
	rows := composerRows(boxGrokComposer(plainText(readPaneFixture(t, "grok_composer_paste_styled_real.txt")), sendPlanReadyMarker))
	if got := placeholderIn(rows, longPlan); got != "[Pasted: 14 lines]" {
		t.Errorf("placeholder = %q", got)
	}
	plan := boxGrokComposer(plainText(readPaneFixture(t, "grok_plan_approval_styled_real.txt")), sendPlanReadyMarker)
	if lineStillAtPrompt(plan, "PLANFULL now") {
		t.Error("the sent message above a plan prompt reads as still typed")
	}
}
