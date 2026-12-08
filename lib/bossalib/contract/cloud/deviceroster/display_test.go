package deviceroster

import (
	"strings"
	"testing"
	"unicode"
)

func TestDisplayTextRemovesTerminalControlAndFormatCharacters(t *testing.T) {
	hostile := "\x1b[31mSafari\x1b[0m on\r\nmacOS\u2028\u202eevil\x00 \u200b!"
	got := DisplayText(hostile)
	for _, r := range got {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			t.Fatalf("DisplayText left %U in %q", r, got)
		}
	}
	if strings.ContainsAny(got, "\x1b\r\n\x00") || !strings.Contains(got, "Safari") || !strings.Contains(got, "macOS") {
		t.Fatalf("DisplayText(%q) = %q", hostile, got)
	}
	if DisplayText("Chrome on Linux") != "Chrome on Linux" {
		t.Fatal("a plain label changed")
	}
	if DisplayText("\xff\xfe") != "" {
		t.Fatalf("invalid UTF-8 survived: %q", DisplayText("\xff\xfe"))
	}
}

func TestDisplayTextCapsTheLength(t *testing.T) {
	long := strings.Repeat("é", DisplayTextMaxRunes+20)
	if got := DisplayText(long); len([]rune(got)) != DisplayTextMaxRunes {
		t.Fatalf("DisplayText kept %d runes, want %d", len([]rune(got)), DisplayTextMaxRunes)
	}
}
