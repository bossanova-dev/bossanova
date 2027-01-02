package userturn

import "testing"

func TestWhatBossanovaTypesIsNotThePersons_Chat_AC573101(t *testing.T) {
	for raw, want := range map[string]string{
		LimitEnded: "Went on after the usage limit",
		ResumeLost: "Went on after a lost connection",
		"<pasted_content id=\"a1\">\n" + ResumeLost + "\n</pasted_content id=\"a1\">":                                "Went on after a lost connection",
		"Bossanova: the session “Search” (#4) also changes `find` in a.go, and it started before this one. Stack":    "Told about another session that changes the same code",
		"Bossanova: this session and “Search” (#4) both change `find` in a.go, so this one goes on top of that one.": "Told about another session that changes the same code",
		"Bossanova: don't stack this session on “Search” (#4) after all.":                                            "Told about another session that changes the same code",
	} {
		if got := Classify(raw); got.Kind != Event || got.Event.Text != want || got.Event.Source != SourceBossanova {
			t.Errorf("Classify(%q) = %+v, want the event %q", raw, got, want)
		}
	}
	for _, raw := range []string{"Bossanova: the sidebar is broken", "Your usage limit has ended. Go on from where you stopped. And tell me why"} {
		if got := Classify(raw); got.Kind != Message || got.Sender != nil || got.Text != raw {
			t.Errorf("Classify(%q) = %+v, want the person's own", raw, got)
		}
	}
}

func TestAScheduleSendsItsRuns_Chat_AC573101(t *testing.T) {
	const head = "Scheduled run · Sat 2 Jan 2027, 09:00 JST · Nightly check"
	for _, tt := range []struct {
		name, raw, text string
		kind            Kind
	}{
		{"a prompt", head + "\n\nLook at the queue.", head + "\n\nLook at the queue.", Message},
		{"a long one", "<pasted_content id=\"a1\">\n" + head + "\n\nLook.\n</pasted_content id=\"a1\">", head + "\n\nLook.", Message},
		{"a skill", "$boss-verify 12\n\n(" + head + ")", "$boss-verify 12\n\n(" + head + ")", Command},
		{"a command", "<command-name>/boss-verify</command-name>\n<command-args>12\n\n(" + head + ")</command-args>", "/boss-verify 12\n\n(" + head + ")", Command},
		{"a prompt that starts with a path", "'/srv/queue.md' Look.\n\n(" + head + ")", "'/srv/queue.md' Look.\n\n(" + head + ")", Message},
		{"a command without arguments", "<command-name>/boss-verify</command-name>\n<command-args>(" + head + ")</command-args>", "/boss-verify\n\n(" + head + ")", Command},
	} {
		got := Classify(tt.raw)
		if got.Kind != tt.kind || got.Text != tt.text || got.Sender == nil || *got.Sender != (Sender{IsScript: true, Name: "Nightly check"}) {
			t.Errorf("%s: Classify = %+v, sender %+v", tt.name, got, got.Sender)
		}
	}
	for _, raw := range []string{"Scheduled run · is this what it says?", "why did this run?\n\n/boss-verify 12\n\n(" + head + ")", "<pasted_content id=\"a1\">\n" + head + "\n\nLook.\n</pasted_content id=\"a1\">\nwhy did this run?"} {
		if got := Classify(raw); got.Sender != nil {
			t.Errorf("Classify(%q) has the sender %+v", raw, got.Sender)
		}
	}
}
