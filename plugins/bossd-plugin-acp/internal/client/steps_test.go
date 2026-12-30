package client

import (
	"encoding/json"
	"testing"

	acp "github.com/coder/acp-go-sdk"
)

func TestAStepNamesTheCommandWithoutItsShell(t *testing.T) {
	for in, want := range map[string]string{
		`/usr/bin/bash -lc 'echo $((6*7))'`:              `echo $((6*7))`,
		`/usr/bin/bash -lc "git commit -m 'Add a note'"`: `git commit -m 'Add a note'`,
		`git status`: `git status`,
	} {
		if got := withoutShell(in); got != want {
			t.Errorf("withoutShell(%q) = %q; want %q", in, got, want)
		}
	}
}

// The chat that opened a pull request is found by its address, which only the
// command's output says.
func TestAFinishedStepKeepsThePullRequestAddressesItPrinted(t *testing.T) {
	const address = "https://github.com/acme/app/pull/12"
	c := &toolCall{
		id: "1", title: "gh pr create", kind: acp.ToolKindExecute, status: acp.ToolCallStatusInProgress,
		content: []acp.ToolCallContent{acp.ToolContent(acp.TextBlock("Creating pull request\n" + address + "\n"))},
		output:  json.RawMessage(`{"stdout":"https://github.com/acme/app/pull/12\n"}`),
	}
	if got := c.step("/work").Links; got != "" {
		t.Errorf("a running call keeps %q", got)
	}
	c.status = acp.ToolCallStatusCompleted
	if got := c.step("/work").Links; got != address {
		t.Errorf("links = %q, want %q", got, address)
	}
}
