package signin

import (
	"slices"
	"testing"
)

// The screens are those of the agents' own sign-in programs, in December 2026.
func TestAScreenIsReadAsWhatItAsks(t *testing.T) {
	kiro := read(" Select login method \n❯ Use with Builder ID\n  Use with Google\n  Use with GitHub\n")
	if !slices.Equal(kiro.Options, []string{"Use with Builder ID", "Use with Google", "Use with GitHub"}) || kiro.Heading() != "Select login method" {
		t.Errorf("Kiro = %+v", kiro)
	}
	kilo := read("┌  Add credential\n│\n◆  Select provider\n│  Search: _\n│  ● Kilo Gateway (recommended)\n│  ○ Anthropic\n│  ...\n│  ↑/↓ to select • Enter: confirm\n└")
	if !slices.Equal(kilo.Options, []string{"Kilo Gateway (recommended)", "Anthropic"}) || kilo.Heading() != "Select provider" {
		t.Errorf("Kilo = %+v", kilo)
	}
	qwen := read("┌──────┐\n│ Connect a Provider  │\n│                     │\n│ › Qwen Account      │\n│   Unlock with a plan │\n│                     │\n│   Custom Provider   │\n│   Connect manually  │\n└──────┘")
	if !slices.Equal(qwen.Options, []string{"Qwen Account", "Custom Provider"}) || qwen.Heading() != "Connect a Provider" {
		t.Errorf("Qwen = %+v", qwen)
	}
	field := read("  Custom Provider · Step 3/7 · Base URL\n\n  Enter the API endpoint for this protocol.\n\n  > https://api.test/v1\n\n  Enter to submit")
	if asks, holds := field.Field(); asks != "Custom Provider · Step 3/7 · Base URL\nEnter the API endpoint for this protocol." || holds != "https://api.test/v1" {
		t.Errorf("field = %q, %q", asks, holds)
	}
	copilot := read("If it doesn't open automatically, visit:\nhttps://github.test/authorize?redirect_uri=http%3A%2F%2F127.0.0.1%3A40589%2Fcallback&state=x\nWaiting for authorization...")
	if copilot.Link != "https://github.test/authorize?redirect_uri=http%3A%2F%2F127.0.0.1%3A40589%2Fcallback&state=x" || !copilot.ReturnsHere() {
		t.Errorf("Copilot = %+v", copilot)
	}
	device := read("Open https://kiro.test/device\nCode: RTRZ-JZGG\nExpires in 9:58")
	if device.Code != "RTRZ-JZGG" || device.ReturnsHere() || !device.Same(read("Open https://kiro.test/device\nCode: RTRZ-JZGG\nExpires in 9:57")) {
		t.Errorf("device code = %+v", device)
	}
}

// What a person pastes goes to the sign-in's own page and nowhere else.
func TestOnlyTheSignInsOwnAddressIsOpened(t *testing.T) {
	v := read("https://github.test/authorize?redirect_uri=http%3A%2F%2F127.0.0.1%3A40589%2Fcallback")
	for _, text := range []string{"http://127.0.0.1:22/callback?code=1", "http://127.0.0.1:40589/other?code=1", "http://10.0.0.1:40589/callback?code=1", "my-code"} {
		if isAddress, err := v.Return(text); isAddress || err != nil {
			t.Errorf("Return(%q) = %v, %v", text, isAddress, err)
		}
	}
}
