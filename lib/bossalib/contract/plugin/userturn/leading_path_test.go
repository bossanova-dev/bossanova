package userturn

import "testing"

func TestQuoteLeadingPath_Chat_AC544403(t *testing.T) {
	tests := []struct{ name, message, want string }{
		{"a file and words", "/tmp/up/upload-1.png what is this?", "'/tmp/up/upload-1.png' what is this?"},
		{"two files and words", "/tmp/up/a.png /tmp/up/b.pdf look", "'/tmp/up/a.png' /tmp/up/b.pdf look"},
		{"a file with spaces", `/Users/me/My\ Notes.pdf read it`, "'/Users/me/My Notes.pdf' read it"},
		{"a document alone", "/tmp/up/a.pdf", "'/tmp/up/a.pdf'"},
		{"pictures alone", "/tmp/up/a.png /tmp/up/b.JPG", "/tmp/up/a.png /tmp/up/b.JPG"},
		{"a slash command", "/boss-repair watch /tmp/a", "/boss-repair watch /tmp/a"},
		{"plain words", "look at /tmp/up/a.png", "look at /tmp/up/a.png"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := QuoteLeadingPath(tt.message)
			if got != tt.want {
				t.Fatalf("QuoteLeadingPath() = %q, want %q", got, tt.want)
			}
			if back := UnquoteLeadingPath(got); back != tt.message {
				t.Fatalf("UnquoteLeadingPath() = %q, want %q", back, tt.message)
			}
		})
	}
}
