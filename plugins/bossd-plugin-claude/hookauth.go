package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	hookAuthKindStopFinalize    = "stop-finalize"
	hookAuthKindStopRun         = "stop-run"
	hookAuthKindNotification    = "notification"
	hookAuthKindPromptSubmitted = "prompt-submitted"
	hookAuthKindTurnEnded       = "turn-ended"

	hookAuthHeaderPrefix = "Authorization: Bearer "

	hookAuthParentDirName = "bossd-plugin-claude"
	hookAuthLeafDirName   = "hook-auth"
)

// hookAuthDefaultDir holds the live bearer tokens Claude's hook commands read.
// It sits in the per-user config area (~/Library/Application Support on
// macOS), never the cache area: macOS and cleaner apps purge caches at will,
// which silently broke every installed hook.
var hookAuthDefaultDir = func() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, hookAuthParentDirName, hookAuthLeafDirName), nil
}

// hookAuthLegacyDir is where older plugins wrote the files. It is only read,
// to carry a surviving token over when its hook is healed.
var hookAuthLegacyDir = func() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, hookAuthParentDirName, hookAuthLeafDirName), nil
}

func hookAuthFileName(worktreePath, hookKind, identity string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(worktreePath) + "\x00" + hookKind + "\x00" + identity))
	return hex.EncodeToString(sum[:])
}

func curlAuthHeaderArg(headerPath string) (string, error) {
	if err := validateHookAuthPath(headerPath); err != nil {
		return "", err
	}
	return fmt.Sprintf("-H @'%s'", headerPath), nil
}

func writeHookAuthFile(worktreePath, hookKind, identity, token string) (string, error) {
	if err := validateHookAuthKey(worktreePath, hookKind, identity); err != nil {
		return "", err
	}
	if err := validateHookAuthToken(token); err != nil {
		return "", err
	}
	dir, root, err := openHookAuthDir(true)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()

	name := hookAuthFileName(worktreePath, hookKind, identity)
	fullPath, err := writeHookAuthFileIn(dir, root, name, token)
	if err != nil {
		return "", err
	}
	rememberHookAuth(name, worktreePath, token)
	return fullPath, nil
}

func validateHookAuthToken(token string) error {
	if token == "" {
		return errors.New("hook auth: token is required")
	}
	if strings.ContainsAny(token, "\r\n\x00") {
		return errors.New("hook auth: token contains forbidden control character")
	}
	return nil
}

// writeHookAuthFileIn atomically writes the header file name inside the
// opened auth directory and returns its absolute path.
func writeHookAuthFileIn(dir string, root *os.Root, name, token string) (string, error) {
	fullPath := filepath.Join(dir, name)
	if err := validateHookAuthPath(fullPath); err != nil {
		return "", err
	}
	if err := checkHookAuthTarget(root, name); err != nil {
		return "", err
	}

	tmpName := ".hook-auth-" + rand.Text() + ".tmp"
	tmp, err := root.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("create hook auth temp file: %w", err)
	}
	defer func() { _ = root.Remove(tmpName) }()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("chmod hook auth temp file: %w", err)
	}
	if _, err := tmp.Write([]byte(hookAuthHeaderPrefix + token + "\n")); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("write hook auth temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close hook auth temp file: %w", err)
	}
	if err := checkHookAuthTarget(root, name); err != nil {
		return "", err
	}
	if err := root.Rename(tmpName, name); err != nil {
		return "", fmt.Errorf("rename hook auth file: %w", err)
	}
	return fullPath, nil
}

func removeHookAuthFile(worktreePath, hookKind, identity string) error {
	if err := validateHookAuthKey(worktreePath, hookKind, identity); err != nil {
		return err
	}
	_, root, err := openHookAuthDir(false)
	if err != nil || root == nil {
		return err
	}
	defer func() { _ = root.Close() }()

	name := hookAuthFileName(worktreePath, hookKind, identity)
	if err := checkHookAuthTarget(root, name); err != nil {
		return err
	}
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove hook auth file: %w", err)
	}
	forgetHookAuth(name)
	return nil
}

func validateHookAuthKey(worktreePath, hookKind, identity string) error {
	if worktreePath == "" {
		return errors.New("hook auth: worktreePath is required")
	}
	if hookKind == "" {
		return errors.New("hook auth: hookKind is required")
	}
	if identity == "" {
		return errors.New("hook auth: identity is required")
	}
	return nil
}

func validateHookAuthPath(path string) error {
	if path == "" {
		return errors.New("hook auth: header path is required")
	}
	if strings.ContainsAny(path, "'\r\n\x00") {
		return fmt.Errorf("hook auth: header path %q contains forbidden character", path)
	}
	return nil
}

func openHookAuthDir(create bool) (string, *os.Root, error) {
	return openHookAuthDirAt(hookAuthDefaultDir, create)
}

// openHookAuthDirAt opens the directory resolve names, creating it when asked.
// A missing directory with create=false returns a nil root and no error.
func openHookAuthDirAt(resolve func() (string, error), create bool) (string, *os.Root, error) {
	rawDir, err := resolve()
	if err != nil {
		return "", nil, fmt.Errorf("resolve hook auth directory: %w", err)
	}
	if rawDir == "" {
		return "", nil, errors.New("hook auth directory is empty")
	}
	dir, err := filepath.Abs(rawDir)
	if err != nil {
		return "", nil, fmt.Errorf("resolve absolute hook auth directory: %w", err)
	}
	if create {
		if err := validateHookAuthPath(dir); err != nil {
			return "", nil, err
		}
	}
	if parent := filepath.Dir(dir); filepath.Base(parent) == hookAuthParentDirName {
		_, exists, err := ensureHookAuthDir(parent, create)
		if err != nil || !exists {
			return "", nil, err
		}
	}
	info, exists, err := ensureHookAuthDir(dir, create)
	if err != nil || !exists {
		return "", nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", nil, fmt.Errorf("open hook auth directory %q: %w", dir, err)
	}
	rootInfo, err := root.Stat(".")
	if err != nil {
		_ = root.Close()
		return "", nil, fmt.Errorf("stat opened hook auth directory %q: %w", dir, err)
	}
	if !os.SameFile(info, rootInfo) {
		_ = root.Close()
		return "", nil, fmt.Errorf("unsafe hook auth directory %q: directory changed while opening", dir)
	}
	if err := validateHookAuthDirInfo(dir, rootInfo); err != nil {
		_ = root.Close()
		return "", nil, err
	}
	return dir, root, nil
}

func ensureHookAuthDir(path string, create bool) (fs.FileInfo, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if !create {
			return nil, false, nil
		}
		if mkErr := os.MkdirAll(filepath.Dir(path), 0o700); mkErr != nil {
			return nil, false, fmt.Errorf("create parent for hook auth directory %q: %w", path, mkErr)
		}
		if mkErr := os.Mkdir(path, 0o700); mkErr != nil && !errors.Is(mkErr, fs.ErrExist) {
			return nil, false, fmt.Errorf("create hook auth directory %q: %w", path, mkErr)
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return nil, false, fmt.Errorf("stat hook auth directory %q: %w", path, err)
	}
	if err := validateHookAuthDirInfo(path, info); err != nil {
		return nil, false, err
	}
	return info, true, nil
}

func validateHookAuthDirInfo(path string, info fs.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("unsafe hook auth directory %q: must be a real directory", path)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("unsafe hook auth directory %q: mode %04o is group or world accessible", path, perm)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("unsafe hook auth directory %q: cannot verify owner", path)
	}
	if st.Uid != uint32(os.Getuid()) {
		return fmt.Errorf("unsafe hook auth directory %q: owned by uid %d, want %d", path, st.Uid, os.Getuid())
	}
	return nil
}

func checkHookAuthTarget(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check hook auth file %q: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsafe hook auth file %q", name)
	}
	return nil
}
