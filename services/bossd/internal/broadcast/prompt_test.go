package broadcast

import (
	"strings"
	"testing"

	"github.com/recurser/bossd/internal/domain"

	"github.com/recurser/bossalib/contract/plugin/userturn"
)

func testBroadcast(message string, origin *string) *domain.Broadcast {
	return &domain.Broadcast{
		ID:           "bcast-123",
		OriginChatID: origin,
		Selector:     "repo:repo-1",
		Message:      message,
		State:        domain.BroadcastStateResolved,
	}
}

// The header names the sender, falling back to its id when this daemon does not
// know its title, and always carries the broadcast id a repeat is spotted by.
func TestBuildBroadcastPrompt_NamesTheSender(t *testing.T) {
	origin, self, blank := "chat-a", "chat-b", " "
	for _, tc := range []struct {
		name, title, want string
		origin            *string
	}{
		{name: "titled chat", origin: &origin, title: "Orchestrator", want: "Broadcast from \"Orchestrator\" (chat chat-a) · id bcast-123"},
		{name: "untitled chat", origin: &origin, want: "Broadcast from chat chat-a · id bcast-123"},
		{name: "a title cannot add a line", origin: &origin, title: "a\nb \"c\"", want: `Broadcast from "a\nb \"c\"" (chat chat-a) · id bcast-123`},
		{name: "its own broadcast", origin: &self, title: "Receiver", want: "Broadcast from this chat · id bcast-123"},
		{name: "operator", want: "Broadcast from operator · id bcast-123"},
		{name: "blank origin", origin: &blank, want: "Broadcast from operator · id bcast-123"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildBroadcastPrompt(testBroadcast("rebase onto main", tc.origin), "chat-b", tc.title)
			if want := tc.want + "\n\nrebase onto main\n"; got != want {
				t.Fatalf("prompt = %q, want %q", got, want)
			}
		})
	}
}

// TestBuildBroadcastPrompt_VerbatimBody verifies the operator's message survives
// byte-for-byte, including its internal newlines.
func TestBuildBroadcastPrompt_VerbatimBody(t *testing.T) {
	body := "line one\n  line two indented\nline three"
	got := BuildBroadcastPrompt(testBroadcast(body, nil), "chat-b", "")
	if !strings.Contains(got, body) {
		t.Errorf("prompt does not carry the body verbatim:\n%s", got)
	}
}

// TestBuildBroadcastPrompt_BodyIsNeverABareControlCommand is the load-bearing
// framing guarantee: Server.SendChatMessage intercepts a SUBMITTED single-line
// "/boss switch" before delivery, so a broadcast whose body is exactly that
// string would be EXECUTED rather than delivered. The preamble must always
// precede the body, making the delivered text multi-line and non-bare.
func TestBuildBroadcastPrompt_BodyIsNeverABareControlCommand(t *testing.T) {
	const body = "/boss switch"
	got := BuildBroadcastPrompt(testBroadcast(body, nil), "chat-b", "")

	if strings.TrimSpace(got) == body {
		t.Fatalf("prompt is the bare control command %q", body)
	}
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) < 2 {
		t.Fatalf("prompt is single-line, so it can still be intercepted:\n%s", got)
	}
	if strings.HasPrefix(strings.TrimSpace(got), "/") {
		t.Errorf("prompt starts with a control command:\n%s", got)
	}
	// Belt and braces on top of the multi-line check above. ParseBossControlCommand
	// rejects any payload containing a newline outright, so a multi-line prompt
	// never reaches the parser at all; this pins the stronger property that the
	// body is not even positioned where a future single-line-tolerant parser
	// would look.
	if strings.TrimSpace(lines[0]) == body {
		t.Errorf("body is the first line of the prompt:\n%s", got)
	}
}

// The transcript readers recognise a broadcast only by the header this prompt
// writes, so a change to the header must keep them recognising it.
func TestBuildBroadcastPrompt_ReadsBackAsABroadcastEvent(t *testing.T) {
	origin := "chat-a"
	want := userturn.Turn{Kind: userturn.Event, Event: userturn.Notice{Source: userturn.SourceBossanova, Text: "Broadcast received"}}
	for name, prompt := range map[string]string{
		"operator":      BuildBroadcastPrompt(testBroadcast("rebase onto main", nil), "chat-b", ""),
		"untitled chat": BuildBroadcastPrompt(testBroadcast("rebase onto main", &origin), "chat-b", ""),
		"titled chat":   BuildBroadcastPrompt(testBroadcast("rebase onto main", &origin), "chat-b", "Say \"hi\" (now) · \\ 🚀\nplease"),
	} {
		if got := userturn.Classify(prompt); got != want {
			t.Errorf("%s: Classify(%q) = %+v, want %+v", name, prompt, got, want)
		}
	}
}
