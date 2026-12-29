package session

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// Inside a session the command needs no id, and says who asks: an agent may
// split its own work while it is at it.
func TestSplitAsksForTheSessionItRunsIn_Sessions_AC559803(t *testing.T) {
	own := strings.Repeat("a", 32)
	c := &setParentClient{}
	g := New(func(*cobra.Command) (Client, error) { return c, nil }, Options{Getenv: func(string) string { return own }})
	run := func(cmd *cobra.Command, args ...string) error {
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs(args)
		return cmd.Execute()
	}
	if err := run(g.sessionSplitCmd()); err == nil || c.request != nil {
		t.Fatalf("err = %v, request = %v; want --finished required", err, c.request)
	}
	if err := run(g.sessionSplitCmd(), "--finished", "Add a helper"); err != nil {
		t.Fatal(err)
	}
	if got := c.request.GetSplit(); c.request.GetId() != own || got.GetFinishedTitle() != "Add a helper" || got.GetCallerSessionId() != own || got.GetIsAskedFor() {
		t.Errorf("split request = %v", c.request)
	}
	if err := run(g.sessionFoldCmd()); err != nil || c.request.GetFold().GetCallerSessionId() != own {
		t.Errorf("err = %v, fold request = %v", err, c.request)
	}
}
