package prtitle

import (
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	tests := []struct{ name, out, want string }{
		{"first line only", "\nAdd a runner\nBecause it helps\n", "Add a runner"},
		{"quoted", "\"Add a runner\"", "Add a runner"},
		{"commentary instead of a title", "The current title accurately describes the change.", ""},
		{"too long", strings.Repeat("é", 100), strings.Repeat("é", maxLen)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Clean(tt.out); got != tt.want {
				t.Fatalf("Clean(%q) = %q; want %q", tt.out, got, tt.want)
			}
		})
	}
}
