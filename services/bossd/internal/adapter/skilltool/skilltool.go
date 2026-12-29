// Package skilltool runs the scripts that the installed skills bring along, so
// that the daemon sees what an agent that runs them would.
package skilltool

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/recurser/bossalib/kit/gatecmd"
	"github.com/recurser/bossalib/models"
)

// ErrNotInstalled means that no installed skill has the script.
var ErrNotInstalled = errors.New("the skill that reads this is not installed")

// Runner runs one script in a repository's checkout.
type Runner struct {
	// Options adds a repository's keys to a command.
	Options func(repo *models.Repo, command string) gatecmd.Options
	// Name is the script's path in the skills folder.
	Name string
	// Script is found by Name when empty.
	Script  string
	Timeout time.Duration
}

// Run returns what the script printed.
func (r *Runner) Run(ctx context.Context, repo *models.Repo, args ...string) ([]byte, error) {
	script, err := r.Path()
	if err != nil {
		return nil, err
	}
	options := r.Options(repo, Command(script, args...)+" 2>/dev/null")
	var out bytes.Buffer
	options.Output, options.Timeout = &out, r.Timeout
	if result := gatecmd.Run(ctx, options); !result.Passed {
		return nil, fmt.Errorf("%s: %w", args[0], result.Err)
	}
	return out.Bytes(), nil
}

// Path returns where the script is installed.
func (r *Runner) Path() (string, error) {
	if r.Script != "" {
		return r.Script, nil
	}
	var roots []string
	if dir := os.Getenv("BOSS_SKILLS_HOME"); dir != "" {
		roots = append(roots, dir)
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, ".claude", "skills"), filepath.Join(home, ".codex", "skills"), filepath.Join(home, ".gemini", "config", "skills"))
	}
	for _, root := range roots {
		script, err := filepath.Abs(filepath.Join(root, r.Name))
		if err != nil {
			continue
		}
		if info, err := os.Stat(script); err == nil && info.Mode().IsRegular() {
			return script, nil
		}
	}
	return "", ErrNotInstalled
}

// Command is the shell command that runs script.
func Command(script string, args ...string) string {
	words := append(make([]string, 0, len(args)+2), "node", quoted(script))
	for _, arg := range args {
		words = append(words, quoted(arg))
	}
	return strings.Join(words, " ")
}

func quoted(word string) string { return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'" }
