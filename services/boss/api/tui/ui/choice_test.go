package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestChoicePrompt_SelectsMatchingOption(t *testing.T) {
	type pickedMsg string

	newPrompt := func() ChoicePrompt {
		return NewChoicePrompt(
			"Remove synced account?",
			ChoiceOption{
				Key:    "t",
				Label:  "this machine",
				Action: func() tea.Msg { return pickedMsg("this_machine") },
			},
			ChoiceOption{
				Key:    "e",
				Label:  "everywhere",
				Action: func() tea.Msg { return pickedMsg("everywhere") },
			},
		)
	}

	cases := []struct {
		name string
		key  tea.KeyPressMsg
		want pickedMsg
	}{
		{name: "lowercase t", key: tea.KeyPressMsg{Code: 't', Text: "t"}, want: "this_machine"},
		{name: "uppercase T", key: tea.KeyPressMsg{Code: 'T', Text: "T"}, want: "this_machine"},
		{name: "lowercase e", key: tea.KeyPressMsg{Code: 'e', Text: "e"}, want: "everywhere"},
		{name: "uppercase E", key: tea.KeyPressMsg{Code: 'E', Text: "E"}, want: "everywhere"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPrompt()
			if !p.Active {
				t.Fatal("NewChoicePrompt must return an active prompt")
			}
			got, cmd := p.Update(tc.key)
			if got.Active {
				t.Fatalf("prompt remained active after %s", tc.name)
			}
			if cmd == nil {
				t.Fatalf("expected non-nil cmd for %s", tc.name)
			}
			if msg := cmd(); msg != tc.want {
				t.Fatalf("cmd() = %#v, want %#v", msg, tc.want)
			}
		})
	}
}

func TestChoicePrompt_CancelAndUnmatchedKeys(t *testing.T) {
	fired := false
	newPrompt := func() ChoicePrompt {
		return NewChoicePrompt(
			"Remove synced account?",
			ChoiceOption{
				Key:    "t",
				Label:  "this machine",
				Action: func() tea.Msg { fired = true; return "ran" },
			},
		)
	}

	for _, cancelKey := range []tea.KeyPressMsg{
		{Code: 'n', Text: "n"},
		{Code: 'N', Text: "N"},
		{Code: tea.KeyEsc},
	} {
		p := newPrompt()
		got, cmd := p.Update(cancelKey)
		if got.Active {
			t.Fatalf("cancel key %q left prompt active", cancelKey.String())
		}
		if cmd != nil {
			t.Fatalf("cancel key %q returned a command", cancelKey.String())
		}
	}

	for _, ignored := range []tea.KeyPressMsg{
		{Code: 'x', Text: "x"},
		{Code: 'y', Text: "y"},
		{Code: tea.KeyEnter},
	} {
		p := newPrompt()
		got, cmd := p.Update(ignored)
		if !got.Active {
			t.Fatalf("unmatched key %q unexpectedly closed prompt", ignored.String())
		}
		if cmd != nil {
			t.Fatalf("unmatched key %q returned a command", ignored.String())
		}
	}

	if fired {
		t.Fatal("action must not run on cancel or unmatched keys")
	}
}

func TestChoicePrompt_NilActionAndInactiveSafety(t *testing.T) {
	p := NewChoicePrompt(
		"Remove synced account?",
		ChoiceOption{Key: "t", Label: "this machine", Action: nil},
	)
	got, cmd := p.Update(tea.KeyPressMsg{Code: 't', Text: "t"})
	if got.Active {
		t.Fatal("matching option with nil action must still clear prompt")
	}
	if cmd != nil {
		t.Fatal("matching option with nil action must return nil cmd")
	}

	var inactive ChoicePrompt
	got, cmd = inactive.Update(tea.KeyPressMsg{Code: 't', Text: "t"})
	if got.Active || cmd != nil {
		t.Fatalf("inactive prompt update = (%+v, %v), want inactive and nil cmd", got, cmd)
	}
}

func TestChoicePrompt_FooterWidthAndContent(t *testing.T) {
	prompt := NewChoicePrompt(
		"Remove account \"Claude Prod\"? This purges its stored credential and cannot be undone.\nThis machine only: the account stops syncing here. Everywhere: deletes it from Bossanova Cloud and every daemon.",
		ChoiceOption{Key: "t", Label: "this machine"},
		ChoiceOption{Key: "e", Label: "everywhere"},
	)

	unconstrained := ansi.Strip(prompt.Footer(0))
	if lipgloss.Width(prompt.Footer(0)) == 0 {
		t.Fatal("Footer(0) rendered no content")
	}
	for _, want := range []string{
		"Remove account",
		"This machine only: the account stops syncing here.",
		"[t] this machine  [e] everywhere  [n/esc] cancel",
	} {
		if !strings.Contains(unconstrained, want) {
			t.Fatalf("Footer(0) missing %q:\n%s", want, unconstrained)
		}
	}
	if strings.Contains(unconstrained, "\n\n\n") {
		t.Fatalf("Footer(0) has double blank line before action bar:\n%s", unconstrained)
	}

	for _, width := range []int{40, 60, 72, 80, 100, 140} {
		footer := prompt.Footer(width)
		if got := lipgloss.Width(footer); got != width {
			t.Errorf("Footer(%d) width = %d, want %d", width, got, width)
		}
		for _, line := range strings.Split(footer, "\n") {
			if got := ansi.StringWidth(line); got > width {
				t.Errorf("Footer(%d) line width = %d > %d: %q", width, got, width, line)
			}
		}
	}
}
