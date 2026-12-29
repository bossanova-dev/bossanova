package git

import (
	"slices"
	"testing"
)

func TestChangedFiles_Chat_AC560404(t *testing.T) {
	f := newStackFixture(t)
	writeFile(t, f.lower, "left over.txt", "unfinished\n")
	changed, uncommitted, err := f.m.ChangedFiles(t.Context(), f.lower, "lower", "main")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(uncommitted, []string{"left over.txt"}) {
		t.Errorf("uncommitted = %q", uncommitted)
	}
	// main.txt came onto main afterwards and is not this branch's.
	if !slices.Equal(changed, []string{"a.txt", "b.txt", "left over.txt"}) {
		t.Errorf("changed = %q", changed)
	}
}
