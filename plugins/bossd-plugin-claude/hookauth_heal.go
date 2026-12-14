package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/safego"
)

// hookAuthHealInterval is how often the healer restores header files deleted
// under live chats. A purge costs at most this long of missed hook calls.
const hookAuthHealInterval = 30 * time.Second

// maxHookAuthFileSize bounds how much of a header file is read back.
const maxHookAuthFileSize = 4096

// hookConfigMu serialises read-modify-write of worktree settings files, which
// both RPC handlers and the healer rewrite.
var hookConfigMu sync.Mutex

type hookAuthRecord struct {
	worktree string
	token    string
}

// hookAuthTokens remembers the token behind every header file this process
// wrote or adopted, keyed by file name, so a deleted file can be written again.
// Tokens live only here and in the owner-only files themselves.
var hookAuthTokens = struct {
	sync.Mutex
	byName map[string]hookAuthRecord
}{byName: map[string]hookAuthRecord{}}

func rememberHookAuth(name, worktreePath, token string) {
	hookAuthTokens.Lock()
	defer hookAuthTokens.Unlock()
	hookAuthTokens.byName[name] = hookAuthRecord{worktree: filepath.Clean(worktreePath), token: token}
}

func forgetHookAuth(name string) {
	hookAuthTokens.Lock()
	defer hookAuthTokens.Unlock()
	delete(hookAuthTokens.byName, name)
}

func rememberedHookAuthToken(name string) (string, bool) {
	hookAuthTokens.Lock()
	defer hookAuthTokens.Unlock()
	rec, ok := hookAuthTokens.byName[name]
	return rec.token, ok
}

func rememberedHookAuthWorktrees() []string {
	hookAuthTokens.Lock()
	defer hookAuthTokens.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, rec := range hookAuthTokens.byName {
		if !seen[rec.worktree] {
			seen[rec.worktree] = true
			out = append(out, rec.worktree)
		}
	}
	return out
}

func forgetHookAuthWorktree(worktreePath string) {
	hookAuthTokens.Lock()
	defer hookAuthTokens.Unlock()
	clean := filepath.Clean(worktreePath)
	for name, rec := range hookAuthTokens.byName {
		if rec.worktree == clean {
			delete(hookAuthTokens.byName, name)
		}
	}
}

// bossdHookURLPrefixes identify the hook commands bossd owns.
var bossdHookURLPrefixes = []string{
	"/hooks/finalize/",
	"/hooks/agent-run-complete/",
	questionHookURLPrefix,
	promptSubmittedHookURLPrefix,
	turnEndedHookURLPrefix,
}

var (
	hookAuthHeaderRef   = regexp.MustCompile(`-H @'([^'\r\n\x00]*)'`)
	hookAuthNamePattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func isBossdHookCommand(cmd string) bool {
	for _, prefix := range bossdHookURLPrefixes {
		if strings.Contains(cmd, prefix) {
			return true
		}
	}
	return false
}

// healHookAuthRefs makes every bossd hook command in config read a header file
// that exists in the current auth directory. A missing file is written again
// from the remembered token, the current file, or a surviving legacy copy, and
// a command naming another directory is pointed at the current one. A command
// whose token is nowhere to be found is left as it is. It reports whether any
// command changed.
func healHookAuthRefs(worktreePath string, config map[string]any) (bool, error) {
	hooks, ok := config["hooks"].(map[string]any)
	if !ok {
		return false, nil
	}
	changed := false
	var errs []error
	for _, groups := range hooks {
		arr, _ := groups.([]any)
		for _, group := range arr {
			gm, _ := group.(map[string]any)
			inner, _ := gm["hooks"].([]any)
			for _, h := range inner {
				hm, _ := h.(map[string]any)
				cmd, _ := hm["command"].(string)
				healed, err := healHookCommand(worktreePath, cmd)
				if err != nil {
					errs = append(errs, err)
				}
				if healed != cmd {
					hm["command"] = healed
					changed = true
				}
			}
		}
	}
	return changed, errors.Join(errs...)
}

func healHookCommand(worktreePath, cmd string) (string, error) {
	if !isBossdHookCommand(cmd) {
		return cmd, nil
	}
	ref := hookAuthHeaderRef.FindStringSubmatch(cmd)
	if ref == nil {
		return cmd, nil
	}
	name := filepath.Base(ref[1])
	if !hookAuthNamePattern.MatchString(name) {
		return cmd, nil
	}
	path, err := restoreHookAuthFile(worktreePath, name)
	if err != nil || path == "" || path == ref[1] {
		return cmd, err
	}
	arg, err := curlAuthHeaderArg(path)
	if err != nil {
		return cmd, err
	}
	return strings.Replace(cmd, ref[0], arg, 1), nil
}

// restoreHookAuthFile ensures the header file name exists in the current auth
// directory and returns its path, or "" when no token for it is known.
func restoreHookAuthFile(worktreePath, name string) (string, error) {
	dir, root, err := openHookAuthDir(true)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()

	_, statErr := root.Lstat(name)
	switch {
	case statErr == nil:
		if _, known := rememberedHookAuthToken(name); !known {
			if token, ok, err := readHookAuthToken(root, name); err != nil {
				return "", err
			} else if ok {
				rememberHookAuth(name, worktreePath, token)
			}
		}
		return filepath.Join(dir, name), nil
	case !errors.Is(statErr, fs.ErrNotExist):
		return "", fmt.Errorf("check hook auth file %q: %w", name, statErr)
	}

	token, ok := rememberedHookAuthToken(name)
	if !ok {
		token, ok, err = readLegacyHookAuthToken(name)
		if err != nil || !ok {
			return "", err
		}
	}
	path, err := writeHookAuthFileIn(dir, root, name, token)
	if err != nil {
		return "", err
	}
	rememberHookAuth(name, worktreePath, token)
	return path, nil
}

func readLegacyHookAuthToken(name string) (string, bool, error) {
	_, root, err := openHookAuthDirAt(hookAuthLegacyDir, false)
	if err != nil || root == nil {
		return "", false, err
	}
	defer func() { _ = root.Close() }()
	return readHookAuthToken(root, name)
}

// readHookAuthToken reads the token back out of a header file. A missing or
// malformed file reports ok=false.
func readHookAuthToken(root *os.Root, name string) (string, bool, error) {
	if err := checkHookAuthTarget(root, name); err != nil {
		return "", false, err
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("open hook auth file %q: %w", name, err)
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxHookAuthFileSize))
	if err != nil {
		return "", false, fmt.Errorf("read hook auth file %q: %w", name, err)
	}
	token, ok := strings.CutPrefix(string(data), hookAuthHeaderPrefix)
	if !ok {
		return "", false, nil
	}
	token, ok = strings.CutSuffix(token, "\n")
	if !ok || validateHookAuthToken(token) != nil {
		return "", false, nil
	}
	return token, true, nil
}

// healWorktreeHookAuth heals the bossd hooks in one worktree's settings. A
// worktree (or .claude directory) that no longer exists is forgotten.
func healWorktreeHookAuth(worktreePath string) error {
	hookConfigMu.Lock()
	defer hookConfigMu.Unlock()
	worktree, err := openClaudeDir(worktreePath, false)
	if errors.Is(err, fs.ErrNotExist) {
		forgetHookAuthWorktree(worktreePath)
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = worktree.Close() }()
	config, err := loadHookConfig(worktree)
	if err != nil {
		return err
	}
	changed, healErr := healHookAuthRefs(worktreePath, config)
	if !changed {
		return healErr
	}
	return errors.Join(healErr, writeHookConfigJSON(worktree, config))
}

// sweepHookAuth heals every worktree this process has written hooks into.
func sweepHookAuth() error {
	var errs []error
	for _, wt := range rememberedHookAuthWorktrees() {
		if err := healWorktreeHookAuth(wt); err != nil {
			errs = append(errs, fmt.Errorf("heal hook auth in %s: %w", wt, err))
		}
	}
	return errors.Join(errs...)
}

// startHookAuthHealer sweeps every interval until the returned stop function
// is called; stop waits for the loop to exit.
func startHookAuthHealer(logger zerolog.Logger, interval time.Duration) func() {
	quit := make(chan struct{})
	done := safego.Go(logger, func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-quit:
				return
			case <-ticker.C:
				if err := sweepHookAuth(); err != nil {
					logger.Warn().Err(err).Msg("could not restore hook auth files")
				}
			}
		}
	})
	return func() {
		close(quit)
		<-done
	}
}
