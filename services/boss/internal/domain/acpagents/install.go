package acpagents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/recurser/bossalib/contract/plugin/acpagent"
)

// ErrNotInstallable means the registry has no version of the agent that can be
// checked and run here. The person can still add its command themselves.
var ErrNotInstallable = errors.New("cannot be installed from the registry")

// Installer turns a registry entry into a command on this machine.
type Installer struct {
	Client   *http.Client
	LookPath func(string) (string, error)
}

// Install prepares e under dir. A packaged agent is fetched by npx or uvx when
// it first starts, at the registry's pinned version. A downloaded one is taken
// only with a checksum, because it runs with the person's own access.
func (in Installer) Install(ctx context.Context, e Entry, dir string) (acpagent.Agent, error) {
	a := acpagent.Agent{Name: e.ID, DisplayName: e.Name, RegistryID: e.ID, Version: e.Version}
	b, hasBinary := e.Distribution.Binary[platform()]
	switch {
	case hasBinary && b.SHA256 != "":
		command, err := in.download(ctx, b, filepath.Join(dir, "versions", fileName(e.Version)))
		if err != nil {
			return a, fmt.Errorf("install %s: %w", e.Name, err)
		}
		a.Command, a.Args, a.Env = command, b.Args, b.Env
		return a, nil
	case e.Distribution.NPX != nil:
		return in.packaged(a, "npx", []string{"-y"}, *e.Distribution.NPX)
	case e.Distribution.UVX != nil:
		return in.packaged(a, "uvx", nil, *e.Distribution.UVX)
	case hasBinary:
		return a, fmt.Errorf("%s %w: its download has no checksum", e.Name, ErrNotInstallable)
	}
	return a, fmt.Errorf("%s %w: it has no version for %s", e.Name, ErrNotInstallable, platform())
}

func (in Installer) packaged(a acpagent.Agent, runner string, flags []string, p pkg) (acpagent.Agent, error) {
	if _, err := in.LookPath(runner); err != nil {
		return a, fmt.Errorf("%s needs %s, which is not installed", a.Title(), runner)
	}
	a.Command, a.Env = runner, p.Env
	a.Args = append(append(append(a.Args, flags...), p.Package), p.Args...)
	return a, nil
}

func (in Installer) download(ctx context.Context, b binary, dir string) (string, error) {
	command := filepath.Clean(filepath.FromSlash(b.Cmd))
	if !filepath.IsLocal(command) {
		return "", fmt.Errorf("the registry gives an unsafe command path %q", b.Cmd)
	}
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	archive, err := in.fetch(ctx, b, parent)
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(archive) }()
	// Unpacked aside and moved into place, so a failed install leaves nothing.
	staging, err := os.MkdirTemp(parent, ".installing-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	if err := unpack(archive, b.Archive, staging, command); err != nil {
		return "", fmt.Errorf("unpack: %w", err)
	}
	// #nosec G302 -- the agent's own program, which must be executable
	if err := os.Chmod(filepath.Join(staging, command), 0o700); err != nil {
		return "", fmt.Errorf("the download has no %s: %w", command, err)
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.Rename(staging, dir); err != nil {
		return "", err
	}
	return filepath.Join(dir, command), nil
}

// fetch downloads the archive and refuses it unless its checksum matches.
func (in Installer) fetch(ctx context.Context, b binary, dir string) (path string, err error) {
	if !strings.HasPrefix(b.Archive, "https://") {
		return "", fmt.Errorf("refusing to download over an insecure address: %s", b.Archive)
	}
	body, err := get(ctx, in.Client, b.Archive)
	if err != nil {
		return "", err
	}
	defer func() { _ = body.Close() }()
	f, err := os.CreateTemp(dir, ".download-")
	if err != nil {
		return "", err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(f.Name())
		}
	}()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(body, maxUnpackedBytes+1))
	if err != nil {
		return "", err
	}
	if n > maxUnpackedBytes {
		return "", errTooLarge
	}
	if got := hex.EncodeToString(sum.Sum(nil)); !strings.EqualFold(got, b.SHA256) {
		return "", fmt.Errorf("the download does not match the registry's checksum (got %s)", got)
	}
	return f.Name(), nil
}

// fileName makes a registry version safe to name a folder.
func fileName(version string) string {
	return strings.Map(func(r rune) rune {
		if r == '.' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return '_'
	}, "v"+version)
}
