package session

import "testing"

func TestParseBossControlCommand_Sessions_AC289901(t *testing.T) {
	got, ok := ParseBossControlCommand("/boss switch work --force")
	if !ok || got == nil || got.Account != "work" || !got.Force {
		t.Fatalf("ParseBossControlCommand = %+v, %v; want work, force", got, ok)
	}
}
