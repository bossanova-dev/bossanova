package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/recurser/bossd/internal/session"
)

// readyClaude marks Claude Code's own first run as done before a launch that is
// already signed in: with an account Bossanova holds, or with Claude's own login.
func readyClaude(ctx context.Context, managed bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return session.SkipClaudeFirstRun(filepath.Join(home, ".claude.json"), func() bool {
		return managed || isClaudeSignedIn(ctx)
	})
}

// isClaudeSignedIn asks Claude Code itself, as its login may be in the keychain, a
// file or the environment.
func isClaudeSignedIn(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "claude", "auth", "status", "--json").Output()
	if err != nil {
		return false
	}
	var status struct {
		LoggedIn bool `json:"loggedIn"`
	}
	return json.Unmarshal(out, &status) == nil && status.LoggedIn
}
