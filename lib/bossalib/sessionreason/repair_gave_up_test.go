package sessionreason

import (
	"testing"
	"time"
)

func TestParseRepairGaveUp(t *testing.T) {
	reason := RepairGaveUp(5, "0123456789ab", "boom\nmore")
	if want := "automatic repair failed 5 times in a row on 0123456789ab; last error: boom; fix the PR by hand or send it back to repair"; reason != want {
		t.Fatalf("reason = %q, want %q", reason, want)
	}
	if attempts, ok := ParseRepairGaveUp(&reason); !ok || attempts != 5 {
		t.Fatalf("ParseRepairGaveUp = %d, %v; want 5, true", attempts, ok)
	}
	refused := RepairCouldNotStart(5, time.Hour, "0123456789ab", "", "busy")
	for _, other := range []*string{nil, &refused} {
		if _, ok := ParseRepairGaveUp(other); ok {
			t.Fatalf("ParseRepairGaveUp accepted %v", other)
		}
	}
}
