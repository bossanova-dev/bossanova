package tmux

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
)

func TestCheckFreeComposer_Chat_AC534611(t *testing.T) {
	openCode := readPaneFixture(t, "opencode_empty_composer_styled_real.txt")
	placeholder := regexp.MustCompile(`Ask anything.*"`).FindString(plainText(openCode))
	if placeholder == "" {
		t.Fatal("the OpenCode fixture no longer shows its placeholder")
	}
	openCodeWith := func(text string) string {
		return strings.Replace(plainText(openCode), placeholder, text, 1)
	}
	rule := strings.Repeat("─", 40)
	antigravity := func(rows ...string) string {
		return rule + "\n\x1b[34m>\x1b[0m " + strings.Join(rows, "\n") + "\n" + rule + "\n  ? for shortcuts\n"
	}
	codex := readPaneFixture(t, "codex_placeholder_styled_real.txt")
	tests := []struct {
		name, marker, pane string
		want               error
	}{
		{name: "Claude, empty", marker: "❯", pane: readPaneFixture(t, "claude_working_empty_composer_real.txt")},
		{name: "Claude, placeholder", marker: "❯", pane: readPaneFixture(t, "claude_composer_placeholder_styled_rendered.txt")},
		{name: "Claude, draft", marker: "❯", pane: readPaneFixture(t, "claude_composer_draft_styled_rendered.txt"), want: ErrComposerOccupied},
		{name: "Claude, draft below an empty row", marker: "❯", pane: rule + "\n❯ \n\n  and then this\n" + rule + "\n", want: ErrComposerOccupied},
		{name: "Claude, cursor on a one-letter draft", marker: "❯", pane: rule + "\n\x1b[31m❯\x1b[0m \x1b[7mx\x1b[27m\n" + rule + "\n", want: ErrComposerOccupied},
		{name: "Claude, text of unknown style", marker: "❯", pane: readPaneFixture(t, "claude_composer_no_color_placeholder_styled_rendered.txt"), want: errComposerNotClear},
		{name: "Claude, nothing drawn", marker: "❯", pane: "starting\n", want: errComposerNotClear},
		{name: "Codex, placeholder", marker: "›", pane: codex},
		{name: "Codex, draft", marker: "›", pane: readPaneFixture(t, "codex_stuck_composer_stale_styled_real.txt"), want: ErrComposerOccupied},
		{name: "Codex, no placeholder", marker: "›", pane: strings.Replace(codex, "Ask Codex to do anything", "", 1), want: errComposerNotClear},
		{name: "Antigravity, empty", marker: ">", pane: readPaneFixture(t, "antigravity_idle_after_turn_real.txt")},
		{name: "Antigravity, draft", marker: ">", pane: antigravity("half a thought"), want: ErrComposerOccupied},
		{name: "Antigravity, draft below an empty row", marker: ">", pane: antigravity("", "", "  half a thought"), want: ErrComposerOccupied},
		{name: "Antigravity, no composer", marker: ">", pane: readPaneFixture(t, "antigravity_approval_modal_real.txt"), want: errComposerNotClear},
		{name: "Grok, empty", marker: "❯", pane: readPaneFixture(t, "grok_composer_idle_styled_real.txt")},
		{name: "Grok, empty behind a running turn", marker: "❯", pane: readPaneFixture(t, "grok_queued_midturn_real.txt")},
		{name: "Grok, draft", marker: "❯", pane: readPaneFixture(t, "grok_composer_draft_styled_real.txt"), want: ErrComposerOccupied},
		{name: "Grok, folded paste", marker: "❯", pane: readPaneFixture(t, "grok_composer_paste_styled_real.txt"), want: ErrComposerOccupied},
		{name: "Grok, draft under the skill menu", marker: "❯", pane: readPaneFixture(t, "grok_composer_menu_styled_real.txt"), want: ErrComposerOccupied},
		{name: "Grok, shell command", marker: "❯", pane: readPaneFixture(t, "grok_composer_shell_styled_real.txt"), want: ErrComposerOccupied},
		{name: "Grok, draft scrolled past its first row", marker: "❯", pane: readPaneFixture(t, "grok_composer_scroll_styled_real.txt"), want: ErrComposerOccupied},
		{name: "OpenCode, placeholder", marker: "┃", pane: openCode},
		{name: "OpenCode, empty", marker: "┃", pane: openCodeWith("")},
		{name: "OpenCode, draft", marker: "┃", pane: openCodeWith("half a draft"), want: ErrComposerOccupied},
		{name: "OpenCode, nothing drawn", marker: "┃", pane: "┃  an earlier message\n", want: errComposerNotClear},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &sendPlanRecordingFactory{capturePaneOutputs: []string{tc.pane}, styledCapture: tc.pane}
			c := NewClient(WithCommandFactory(fake.factory))
			noMenu := func(context.Context, []byte) (bool, error) { return false, nil }
			if err := c.CheckFreeComposer(t.Context(), "boss-test", tc.marker, noMenu); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// A send nobody is watching is refused where a direct one goes ahead.
func TestSendMessageWithHooks_RequiresFreeComposer_Chat_AC534611(t *testing.T) {
	empty := settleFrame("", "")
	draft := strings.Repeat("─", 40) + "\n\x1b[34m>\x1b[0m half a thought\n" + strings.Repeat("─", 40) + "\n"
	errPlugin := errors.New("plugin restarting")
	answers := func(isMenu bool, err error) ModalDetector {
		return func(context.Context, []byte) (bool, error) { return isMenu, err }
	}
	tests := []struct {
		name, marker, pane string
		detector           ModalDetector
		want               error
	}{
		{name: "free", marker: sendPlanReadyMarker, pane: empty, detector: answers(false, nil)},
		{name: "a draft in Antigravity", marker: antigravityReadyMarker, pane: draft, detector: answers(false, nil), want: ErrComposerOccupied},
		{name: "menu check failed", marker: sendPlanReadyMarker, pane: empty, detector: answers(false, errPlugin), want: errPlugin},
		{name: "no menu check", marker: sendPlanReadyMarker, pane: empty, want: errMenuUnchecked},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, isRequired := range []bool{true, false} {
				fake := &sendPlanRecordingFactory{capturePaneOutputs: []string{plainText(tc.pane)}, styledCapture: tc.pane}
				c := NewClient(WithCommandFactory(fake.factory))
				isClaimed := false
				err := c.SendMessageWithHooks(t.Context(), "boss-test", "hello there", false, tc.marker, tc.detector, SendHooks{
					RequiresFreeComposer: isRequired,
					BeforeTyping:         func() error { isClaimed = true; return nil },
				})
				want := tc.want
				if !isRequired {
					want = nil
				}
				if !errors.Is(err, want) || isClaimed != (want == nil) {
					t.Fatalf("RequiresFreeComposer %v: err = %v, claimed %v; want %v", isRequired, err, isClaimed, want)
				}
			}
		})
	}
}

func TestCheckFreeComposer_RefusesAPaneItCannotCapture_Chat_AC534611(t *testing.T) {
	fake := &sendPlanRecordingFactory{failWithStderr: map[string]string{"capture-pane": "server exited"}, styledCapture: settleFrame("", "")}
	c := NewClient(WithCommandFactory(fake.factory))
	if err := c.CheckFreeComposer(t.Context(), "boss-test", sendPlanReadyMarker, func(context.Context, []byte) (bool, error) { return false, nil }); err == nil {
		t.Fatal("a pane that could not be captured was taken as free")
	}
}
