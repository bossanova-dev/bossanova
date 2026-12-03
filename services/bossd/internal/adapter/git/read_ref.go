package git

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"

	"github.com/rs/zerolog/log"
)

// ReadFileAtRef reads a checkout-relative file without fetching or updating refs.
func ReadFileAtRef(ctx context.Context, dir, ref, path string) ([]byte, bool, error) {
	if _, err := runGit(ctx, dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err != nil {
		return nil, false, fmt.Errorf("%s is not available locally (fetch it to compare): %w", ref, err)
	}
	entry, err := runGit(ctx, dir, "ls-tree", ref, "--", path)
	if err != nil {
		return nil, false, fmt.Errorf("look up file at %s: %w", ref, err)
	}
	if entry == "" {
		return nil, false, nil
	}
	bounded, cancel := context.WithTimeout(ctx, GitCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(bounded, "git", "show", ref+":./"+filepath.ToSlash(path))
	cmd.Dir = dir
	cmd.Env = gitCommandEnv(log.Logger)
	cmd.WaitDelay = gitWaitDelay
	data, err := cmd.Output()
	if err != nil {
		return nil, false, fmt.Errorf("read file at %s: %w", ref, err)
	}
	return data, true, nil
}
