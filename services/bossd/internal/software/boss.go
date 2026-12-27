package software

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// Boss runs the boss installed on this machine.
type Boss struct {
	// Path finds it, or returns "".
	Path func() string
	// LogDir takes the output of a detached run.
	LogDir string
}

const logName = "software-update.log"

func (b Boss) Installed() bool { return b.Path() != "" }

func (b Boss) Output(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, b.Path(), args...).CombinedOutput() // #nosec G204 -- the trusted boss, with this package's own arguments
	return string(out), err
}

// Detached starts boss in a session of its own, because it stops this process
// and must carry on. Its output goes to a file for the same reason: a pipe would
// break when this process ends.
func (b Boss) Detached(args ...string) (string, error) {
	path := filepath.Join(b.LogDir, logName)
	log, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) // #nosec G304 -- a fixed name in the daemon's own folder
	if err != nil {
		return "", fmt.Errorf("open the update log: %w", err)
	}
	defer func() { _ = log.Close() }()
	cmd := exec.Command(b.Path(), args...) // #nosec G204 -- the trusted boss, with this package's own arguments
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	runErr := cmd.Run()
	out, err := os.ReadFile(path) // #nosec G304 -- the file opened above
	if err != nil {
		return "", runErr
	}
	return string(out), runErr
}
