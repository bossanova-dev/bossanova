package statusdetect

import "testing"

const askFooter = "\n  ↑/↓ to navigate · enter to select · esc to cancel\n"

func TestAskMenu(t *testing.T) {
	single := paneRule + "  Ask · Colour\n\n  Pick a colour\n  ❯ 1. Red\n       Choose Red\n    2. Green\n       Choose Green\n    3. Type something else\n"
	tests := []struct {
		name string
		pane string
		want bool
	}{
		{"one question", wrappedPrompt + single + askFooter, true},
		{"narrow pane", wrappedPrompt + single + "\n  enter to select · esc to cancel\n", true},
		{
			"free text typed",
			wrappedPrompt + paneRule + "  Ask · Colour\n\n  Pick a colour\n    1. Red\n  ❯ 2. Teal\n" +
				"\n  ↑/↓ to navigate · enter to submit · ctrl+g to edit in Sublime Text · esc to cancel\n",
			true,
		},
		{
			"cursor on the submit row",
			wrappedPrompt + paneRule + "  Ask · Fruit\n\n  Pick fruits\n    1. [✔] Apple\n    2. [ ] Banana\n  ❯    Submit\n" +
				"\n  ↑/↓ to navigate · enter to confirm · esc to cancel\n",
			true,
		},
		{
			"review tab",
			wrappedPrompt + paneRule + "  Ask  Size ✔   Toppings ✔   Submit\n\n  Size:      Small\n  Toppings:  Cheese\n\n" +
				"  ❯ 1. Submit answers\n    2. Cancel\n\n  ↑/↓ to navigate · ←/→ to switch · enter to select · esc to cancel\n",
			true,
		},
		{"header scrolled off", "    1. Red\n  ❯ 2. Green\n    3. Type something else\n" + askFooter, true},
		{"answered menu left above the input box", wrappedPrompt + single + askFooter + composer(""), false},
		{"Claude quotes a menu in a reply", "● The menu looks like this:\n\n" + single + askFooter + "\n" + composer(""), false},
		{"menu text the operator pastes into a draft", "● Done.\n\n" + composer("what is this\n  Ask · Colour\n    1. Type something else\n  ↑/↓ to navigate · enter to select · esc to cancel"), false},
		{"footer with no menu above it", "● The footer reads:\n\n  Ask · Colour\n" + askFooter, false},
		{"another picker's footer", "● Bash(ls)\n\n  Models\n  ❯ 1. Opus\n    2. Haiku\n\n  enter to select · esc to cancel\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := HasModalPrompt([]byte(tt.pane)); got != tt.want {
				t.Errorf("HasModalPrompt() = %v, want %v", got, tt.want)
			}
			if got := HasQuestionPrompt([]byte(tt.pane)); got != tt.want {
				t.Errorf("HasQuestionPrompt() = %v, want %v", got, tt.want)
			}
		})
	}
}
