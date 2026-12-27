package client

import (
	"context"
	"strings"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

func TestAFailedStartSaysWhy(t *testing.T) {
	const log = "\nnpm error A complete log of this run can be found in: /home/x/.npm/_logs/1-debug-0.log\n"
	for said, want := range map[string]string{
		"npm error code ETARGET\nnpm error notarget No matching version found for a@2.\nnpm error notarget In most cases you" + log: "No matching version found for a@2.",
		"npm error code E404\nnpm error 404 Not Found - GET https://r.test/a - Not found\nnpm error 404" + log:                      "Not Found - GET https://r.test/a - Not found",
		"npm error code ENOTFOUND\nnpm error syscall getaddrinfo\nnpm error network request to http://r.test/a failed" + log:        "request to http://r.test/a failed",
		"starting\npanic: no config\n": "panic: no config",
	} {
		s := &tail{}
		_, _ = s.Write([]byte(said))
		if got := s.reason(); got != want {
			t.Errorf("reason = %q; want %q", got, want)
		}
	}
}

func TestAnAgentThatNeverAnswersIsNamed(t *testing.T) {
	s := newSession(Options{Agent: state.Agent{Name: "slow", Command: "sleep", Args: []string{"60"}}, WorkDir: t.TempDir(), Host: silent{}}, nil)
	if err := s.launch(); err != nil {
		t.Fatal(err)
	}
	defer s.stop()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if got := s.explain(s.initialize(ctx)).Error(); !strings.HasPrefix(got, "slow did not answer in time.") {
		t.Errorf("error = %q", got)
	}
}

// Goose names its options with codes, and has no kind for its shell.
func TestAPermissionReadsAsWords(t *testing.T) {
	call := &toolCall{kind: acp.ToolKindOther, title: "shell", input: []byte(`{"command":"echo a > b"}`)}
	q := call.permissionQuestion("Goose", "/w", []acp.PermissionOption{
		{Name: "allow_always", Kind: acp.PermissionOptionKindAllowAlways},
		{Name: "Yes, and don't ask again", Kind: acp.PermissionOptionKindAllowAlways},
	})
	if q.Detail != "echo a > b" || q.Options[0] != "Always allow" || q.Options[1] != "Yes, and don't ask again" {
		t.Errorf("question = %+v", q)
	}
}
