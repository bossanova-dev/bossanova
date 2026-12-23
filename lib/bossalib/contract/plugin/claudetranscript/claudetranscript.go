// Package claudetranscript locates the transcripts Claude Code writes under
// ~/.claude/projects.
package claudetranscript

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// nonAlnum matches every character Claude Code folds to "-" in a project key.
var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// ProjectKey folds a directory into the name of its Claude Code project folder.
// It does not resolve symlinks; ProjectKeys does.
// e.g. "/Users/dave/Code/.worktrees/rlimit_nofile" → "-Users-dave-Code--worktrees-rlimit-nofile"
func ProjectKey(dir string) string {
	return nonAlnum.ReplaceAllString(filepath.Clean(dir), "-")
}

// ProjectKeys returns the project folder names a session in dir may be filed
// under, likeliest first. Claude Code keys by its physical working directory,
// so a dir reached through a symlink is filed under the symlink's target. The
// dir as given stays a candidate for transcripts written before it became a
// symlink.
func ProjectKeys(dir string) []string {
	given, physical := ProjectKey(dir), ProjectKey(physicalDir(dir))
	if given == physical {
		return []string{given}
	}
	return []string{physical, given}
}

// Path returns the transcript file for a session that ran in dir: the first
// candidate not known to be absent, or the likeliest when every one is.
func Path(dir, sessionID string) (string, error) {
	if strings.ContainsAny(sessionID, `/\`) || strings.Contains(sessionID, "..") {
		return "", fmt.Errorf("invalid claude session id %q", sessionID)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	var paths []string
	for _, key := range ProjectKeys(dir) {
		path := filepath.Join(home, ".claude", "projects", key, sessionID+".jsonl")
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			return path, nil
		}
		paths = append(paths, path)
	}
	return paths[0], nil
}

// physicalDir resolves the symlinks in dir. An archived session's worktree is
// gone while its transcript remains, so missing trailing elements are kept on
// top of the deepest ancestor that still resolves.
func physicalDir(dir string) string {
	dir = filepath.Clean(dir)
	for ancestor, missing := dir, ""; ; {
		resolved, err := filepath.EvalSymlinks(ancestor)
		if err == nil {
			return filepath.Join(resolved, missing)
		}
		parent := filepath.Dir(ancestor)
		if !errors.Is(err, fs.ErrNotExist) || parent == ancestor {
			return dir
		}
		missing = filepath.Join(filepath.Base(ancestor), missing)
		ancestor = parent
	}
}
