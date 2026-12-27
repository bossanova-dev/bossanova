package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/plugin/childenv"
	"github.com/recurser/bossalib/contract/plugin/loginshell"
)

const oneShotWaitDelay = 5 * time.Second

// grokCommand prepares one short grok command with the headless run's
// environment: the filtered inherited baseline, the launch settings, then the
// daemon's overlay. Overlay values are secret and never logged.
func (r *Runner) grokCommand(ctx context.Context, workDir string, args []string, extraEnv map[string]string) *exec.Cmd {
	argv := loginshell.Wrap(r.loginShell, loginshell.Flags(r.loginShell), append([]string{"grok"}, args...))
	factory := r.cmdFactory
	if factory == nil {
		factory = exec.CommandContext
	}
	cmd := factory(ctx, argv[0], argv[1:]...)
	cmd.Dir = workDir
	overlay := maps.Clone(launchEnv)
	maps.Copy(overlay, headlessEnv)
	maps.Copy(overlay, extraEnv)
	cmd.Env = childenv.Build(os.Environ(), childenv.ForPlugin(pluginName, strings.Split(os.Getenv(childenv.PassthroughEnvVar), ",")))
	for _, key := range slices.Sorted(maps.Keys(overlay)) {
		cmd.Env = append(cmd.Env, key+"="+overlay[key])
	}
	return cmd
}

// runGrok runs one short grok command and returns its stdout.
func (r *Runner) runGrok(ctx context.Context, workDir string, args []string, stdin io.Reader, extraEnv map[string]string) (string, error) {
	cmd := r.grokCommand(ctx, workDir, args, extraEnv)
	cmd.WaitDelay = oneShotWaitDelay
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("grok %s: %w (stderr: %s)", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
