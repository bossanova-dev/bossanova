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

var (
	errNoChecksum       = errors.New("the registry gives no checksum for its download")
	errNotForPlatform   = errors.New("the registry has no version for this machine")
	errNoRunner         = errors.New("the command that runs it is not installed")
	errChecksumMismatch = errors.New("the download does not match the registry's checksum")
	errDownload         = errors.New("download")
)

// versionsDir holds an agent's downloads, in its state directory.
const versionsDir = "versions"

const maxRedirects = 10

// Installer turns a registry entry into a command on this machine.
type Installer struct {
	Client   *http.Client
	LookPath func(string) (string, error)
	// Progress, when set, is told how much of a download has arrived, 0 to 100.
	Progress func(percent int)
}

// Install prepares e under dir. A packaged agent is fetched by npx or uvx when
// it first starts, at the registry's pinned version. A downloaded one is taken
// only with a checksum, because it runs with the person's own access.
func (in Installer) Install(ctx context.Context, e Entry, dir string) (acpagent.Agent, error) {
	a := acpagent.Agent{Name: e.ID, DisplayName: e.Name, RegistryID: e.ID, Version: e.Version}
	b, hasBinary := e.Distribution.Binary[platform()]
	switch {
	case hasBinary && b.SHA256 != "":
		command, err := in.download(ctx, b, filepath.Join(dir, versionsDir, fileName(e.Version)))
		if err != nil {
			return a, fmt.Errorf("install %s: %w", e.Name, err)
		}
		a.Command, a.Args, a.Env = command, b.Args, agentEnv(e.ID, b.Env)
		return a, nil
	case e.Distribution.NPX != nil:
		return in.packaged(a, "npx", []string{"-y"}, *e.Distribution.NPX)
	case e.Distribution.UVX != nil:
		return in.packaged(a, "uvx", nil, *e.Distribution.UVX)
	case hasBinary:
		return a, errNoChecksum
	}
	return a, errNotForPlatform
}

func (in Installer) packaged(a acpagent.Agent, runner string, flags []string, p pkg) (acpagent.Agent, error) {
	if _, err := in.LookPath(runner); err != nil {
		return a, fmt.Errorf("%w: %s", errNoRunner, runner)
	}
	a.Command, a.Env = runner, agentEnv(a.RegistryID, p.Env)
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
		return "", err
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.Rename(staging, dir); err != nil {
		return "", err
	}
	return filepath.Join(dir, command), nil
}

// onlySecure refuses to follow a download to an address that isn't encrypted.
func onlySecure(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return errors.New("the download moved to an insecure address")
	}
	if len(via) >= maxRedirects {
		return errors.New("the download moved too many times")
	}
	return nil
}

// fetch downloads the archive and refuses it unless its checksum matches.
func (in Installer) fetch(ctx context.Context, b binary, dir string) (path string, err error) {
	if !strings.HasPrefix(b.Archive, "https://") {
		return "", fmt.Errorf("refusing to download over an insecure address: %s", b.Archive)
	}
	body, size, err := get(ctx, in.Client, b.Archive)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errDownload, err)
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
	progress := &progressWriter{size: size, report: in.Progress}
	n, err := io.Copy(io.MultiWriter(f, sum, progress), io.LimitReader(body, maxUnpackedBytes+1))
	if err != nil {
		return "", fmt.Errorf("%w: %w", errDownload, err)
	}
	if n > maxUnpackedBytes {
		return "", errTooLarge
	}
	if got := hex.EncodeToString(sum.Sum(nil)); !strings.EqualFold(got, b.SHA256) {
		return "", fmt.Errorf("%w (got %s)", errChecksumMismatch, got)
	}
	return f.Name(), nil
}

// progressWriter reports each whole percent of size that is written to it.
type progressWriter struct {
	size, written int64
	percent       int
	report        func(int)
}

func (w *progressWriter) Write(p []byte) (int, error) {
	w.written += int64(len(p))
	if w.report == nil || w.size <= 0 {
		return len(p), nil
	}
	if percent := int(min(w.written*100/w.size, 100)); percent > w.percent {
		w.percent = percent
		w.report(percent)
	}
	return len(p), nil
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
