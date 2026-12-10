package answertext

import "testing"

func TestOneLine(t *testing.T) {
	cases := []struct {
		name, text, want string
	}{
		{"one line stays as typed", "Approve #13189 now", "Approve #13189 now"},
		{"a trailing newline goes", "Approve it\n", "Approve it"},
		{"line breaks fold to spaces", "Approve it\r\nand watch\nverify", "Approve it and watch verify"},
		{"paragraphs fold to one space", "First.\n\n\nSecond.", "First. Second."},
		{"tabs and soft breaks fold", "a\tb c\u0085d", "a b c d"},
		{"other control characters drop", "app\x1b[2Jrove\x00 it\x7f", "app[2Jrove it"},
		{"ends are trimmed", "  \n hello \t", "hello"},
		{"no words is empty", " \n\t\x01", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := OneLine(tc.text); got != tc.want {
				t.Fatalf("OneLine(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
}
