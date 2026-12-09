package agentcred

import "testing"

func TestNormalizeLabel(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"empty", "", ""},
		{"whitespace only", "  \t\n  ", ""},
		{"already normalized", "work account", "work account"},
		{"mixed case and outer spaces", "  Work   Account \t\n", "work account"},
		{"unicode case folding", "  ÜBER\tTeam  ", "über team"},
		{"single token", "Personal", "personal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NormalizeLabel(tt.input); got != tt.want {
				t.Fatalf("NormalizeLabel(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}
