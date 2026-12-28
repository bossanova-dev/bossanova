package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"time"
)

const (
	// envFilesTimeout bounds the whole copy, so a slow disk cannot stall a start.
	envFilesTimeout = 10 * time.Second
	maxEnvFiles     = 50
	maxEnvFileBytes = 1 << 20
)

// copyEnvFiles copies the .env and .env.* files that git ignores in the
// checkout into the worktree. Best-effort: a session without them still
// starts, and the log says which file was left out, never what it holds.
func (m *Manager) copyEnvFiles(ctx context.Context, repoPath, worktreePath string) {
	ctx, cancel := context.WithTimeout(ctx, envFilesTimeout)
	defer cancel()
	copied, err := copyIgnoredEnvFiles(ctx, repoPath, worktreePath)
	if err != nil {
		m.logger.Warn().Err(err).Str("worktree", worktreePath).Msg("copy .env files: some were left out")
	}
	if len(copied) > 0 {
		m.logger.Info().Str("worktree", worktreePath).Strs("paths", copied).Msg("copied .env files")
	}
}

func copyIgnoredEnvFiles(ctx context.Context, repoPath, worktreePath string) ([]string, error) {
	if filepath.Clean(repoPath) == filepath.Clean(worktreePath) {
		return nil, nil
	}
	// --directory names a wholly ignored directory instead of entering it, which
	// skips node_modules and the like.
	out, err := preparedGitOutput(ctx, repoPath, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return nil, fmt.Errorf("list ignored files: %w", err)
	}
	// A Root keeps a directory link that the branch supplies from leading outside.
	from, err := os.OpenRoot(repoPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = from.Close() }()
	to, err := os.OpenRoot(worktreePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = to.Close() }()

	var copied []string
	var failed error
	for name := range bytes.SplitSeq(out, []byte{0}) {
		file := string(name)
		if !isDotenv(path.Base(file)) || file[len(file)-1] == '/' {
			continue
		}
		if len(copied) == maxEnvFiles {
			return copied, errors.Join(failed, fmt.Errorf("more than %d .env files", maxEnvFiles))
		}
		// A branch that does not ignore the file would let it be committed.
		if _, err := preparedGitOutput(ctx, worktreePath, "check-ignore", "--quiet", "--", file); err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s is not ignored on this branch", file))
			continue
		}
		isCopied, err := copyEnvFile(from, to, file)
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("copy %s: %w", file, err))
		}
		if isCopied {
			copied = append(copied, file)
		}
	}
	return copied, failed
}

// copyEnvFile copies one file, and leaves one the worktree already has, a link,
// and a directory the branch lacks alone.
func copyEnvFile(from, to *os.Root, file string) (bool, error) {
	info, err := from.Lstat(file)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxEnvFileBytes {
		return false, errors.New("not a plain file of at most 1 MB")
	}
	src, err := from.Open(file)
	if err != nil {
		return false, err
	}
	defer func() { _ = src.Close() }()
	dst, err := to.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) || errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = io.Copy(dst, io.LimitReader(src, maxEnvFileBytes))
	if err = errors.Join(err, dst.Close()); err != nil {
		return false, errors.Join(err, to.Remove(file))
	}
	return true, nil
}
