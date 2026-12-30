package agentruntime

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFirstMentionFindsWhenAChatFirstNamedAPullRequest(t *testing.T) {
	start := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	const address = "https://github.com/acme/app/pull/12"
	var lines strings.Builder
	for minute := range 600 {
		text := strings.Repeat("work ", 200)
		switch minute {
		case 100, 401, 402:
			text = "Opened " + address + "\\n"
		case 400:
			text = "See " + address + "3"
		}
		fmt.Fprintf(&lines, "{\"type\":\"assistant\",\"timestamp\":%q,\"text\":\"%s\"}\n{\"type\":\"summary\"}\n", start.Add(time.Duration(minute)*time.Minute).Format(time.RFC3339Nano), text)
	}
	path := filepath.Join(t.TempDir(), "chat.jsonl")
	if err := os.WriteFile(path, []byte(lines.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name              string
		from, until, want int
	}{
		{"the first one in the time asked for", 390, 410, 401},
		{"an earlier one", 0, 599, 100},
		{"none in that time", 403, 500, -1},
		{"a longer number is another one", 399, 400, -1},
	} {
		at := func(minute int) time.Time { return start.Add(time.Duration(minute) * time.Minute) }
		got, err := FirstMention(path, address, at(tc.from), at(tc.until), TimestampField)
		if err != nil {
			t.Fatal(err)
		}
		if want := at(tc.want); tc.want < 0 && !got.IsZero() || tc.want >= 0 && !got.Equal(want) {
			t.Errorf("%s: %v, want minute %d", tc.name, got, tc.want)
		}
	}
}
