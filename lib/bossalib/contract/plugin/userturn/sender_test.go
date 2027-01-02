package userturn

import "testing"

func TestSentBySaysWhoWroteATurn(t *testing.T) {
	const here = "chat-here"
	tests := []struct {
		name   string
		sender Sender
		want   Sender
		line   string
	}{
		{"a chat with a title", Sender{ChatID: "abc-1", Name: "Search builder"}, Sender{ChatID: "abc-1", Name: "Search builder"}, `Message from "Search builder" (chat abc-1):`},
		{"an awkward title", Sender{ChatID: "abc-1", Name: "a \"b\" (c):\nd"}, Sender{ChatID: "abc-1", Name: "a \"b\" (c):\nd"}, `Message from "a \"b\" (c):\nd" (chat abc-1):`},
		{"a chat without one", Sender{ChatID: "abc-1"}, Sender{ChatID: "abc-1"}, `Message from chat abc-1:`},
		{"its own script", Sender{ChatID: here, Name: "Me"}, Sender{IsScript: true}, `Message from a script of this chat:`},
		{"a script of no chat", Sender{IsScript: true}, Sender{IsScript: true}, `Message from a script:`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := SentBy(tt.sender, here, "Review #4: SHIP\n\nNothing else.")
			if want := tt.line + "\n\nReview #4: SHIP\n\nNothing else."; raw != want {
				t.Fatalf("SentBy = %q, want %q", raw, want)
			}
			for _, recorded := range []string{raw, "<pasted_content id=\"a1\">\n" + raw + "\n</pasted_content id=\"a1\">"} {
				got := Classify(recorded)
				if got.Kind != Message || got.Text != "Review #4: SHIP\n\nNothing else." || got.Sender == nil || *got.Sender != tt.want {
					t.Fatalf("Classify(%q) = %+v, sender %+v", recorded, got, got.Sender)
				}
			}
		})
	}
}

func TestSentByLeavesCommandsAlone(t *testing.T) {
	for _, text := range []string{"/boss-repair 12", "$boss-repair now", "", "  "} {
		if got := SentBy(Sender{ChatID: "abc"}, "here", text); got != text {
			t.Errorf("SentBy(%q) = %q", text, got)
		}
	}
}

func TestAPersonsOwnWordsHaveNoSender(t *testing.T) {
	for _, text := range []string{
		"Message from the builder: it is done",
		"what is this?\n\nMessage from chat abc:\n\nhello",
		"<pasted_content id=\"a1\">\nMessage from chat abc:\n\nhello\n</pasted_content id=\"a1\">\nwhy did I get this?",
	} {
		if got := Classify(text); got.Kind != Message || got.Sender != nil {
			t.Errorf("Classify(%q) = %+v", text, got)
		}
	}
}

func TestSentByNamesTheSenderAboveAPath(t *testing.T) {
	got := Classify(SentBy(Sender{ChatID: "abc"}, "here", "/home/dave/plan.md is ready"))
	if got.Sender == nil || got.Sender.ChatID != "abc" || got.Text != "/home/dave/plan.md is ready" {
		t.Errorf("Classify = %+v, sender %+v", got, got.Sender)
	}
}

func TestTitleIsTheMessagesOwnFirstLine(t *testing.T) {
	raw := SentBy(Sender{ChatID: "abc-1", Name: "Search builder"}, "here", "Review the search\n\nAll of it.")
	for text, want := range map[string]string{
		raw: "Review the search",
		"<pasted_content id=\"a1\">\n" + raw + "\n</pasted_content id=\"a1\">": "Review the search",
		"Message from chat abc: Review the search":                             "Review the search",
		`Message from "Search builder" (chat abc-1):`:                          "",
		"Fix the message from the builder":                                     "Fix the message from the builder",
	} {
		if got := Title(text); got != want {
			t.Errorf("Title(%q) = %q, want %q", text, got, want)
		}
	}
}
