package docsref

import (
	"testing"

	"github.com/spf13/cobra"
)

// The three lists come from the running code, so an empty one means the docs
// site would silently lose a whole reference.
func TestBuildCoversEverySurface(t *testing.T) {
	root := &cobra.Command{Use: "boss"}
	root.AddGroup(&cobra.Group{ID: "session"})
	list := &cobra.Command{Use: "ls", Short: "List sessions", GroupID: "session", Run: func(*cobra.Command, []string) {}}
	list.Flags().Int("limit", 5, "Show at most `n` sessions")
	root.AddCommand(list)

	ref, err := Build(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(ref.Tools) == 0 || len(ref.Procedures) == 0 {
		t.Fatalf("got %d tools and %d procedures, want some of each", len(ref.Tools), len(ref.Procedures))
	}
	got := ref.Groups[0].Commands[0].Flags
	want := Flag{Name: "limit", Type: "n", Usage: "Show at most n sessions", Default: "5"}
	if len(got) != 1 || got[0] != want {
		t.Errorf("flags = %+v, want %+v", got, want)
	}
}
