package tmux

import (
	"context"
	"testing"
)

func TestListPaneStates_ActivePaneOfEachSession(t *testing.T) {
	fake := &scriptedTmux{
		stdout: "alive\t1\t1\t0\n" +
			"zombie\t1\t1\t1\n" +
			// Inactive window and inactive pane of a session: display-message
			// -t <session> would never have answered for these.
			"alive\t0\t1\t1\n" +
			"alive\t1\t0\t1\n" +
			"malformed\t1\t1\n" +
			"\t1\t1\t0\n",
	}
	c := NewClient(WithCommandFactory(fake.factory))

	got, err := c.ListPaneStates(context.Background())
	if err != nil {
		t.Fatalf("ListPaneStates() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d sessions, want 2: %+v", len(got), got)
	}
	if got["alive"].Dead {
		t.Error("alive session reported dead")
	}
	if !got["zombie"].Dead {
		t.Error("zombie session not reported dead")
	}
	if _, ok := got["missing"]; ok {
		t.Error("absent session present in map")
	}
	if call := fake.lastCall(); len(call) < 3 || call[1] != "list-panes" || call[2] != "-a" {
		t.Errorf("unexpected tmux invocation %v", call)
	}
}

func TestListPaneStates_NoServerIsEmptyNotError(t *testing.T) {
	fake := &scriptedTmux{stderr: "no server running on /tmp/tmux-501/default", exit: 1}
	c := NewClient(WithCommandFactory(fake.factory))

	got, err := c.ListPaneStates(context.Background())
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("got (%v, %v), want empty map and nil error", got, err)
	}
}

func TestListPaneStates_OtherFailureIsError(t *testing.T) {
	fake := &scriptedTmux{stderr: "protocol version mismatch", exit: 1}
	c := NewClient(WithCommandFactory(fake.factory))

	got, err := c.ListPaneStates(context.Background())
	if err == nil || got != nil {
		t.Fatalf("got (%v, %v), want nil map and an error", got, err)
	}
}
