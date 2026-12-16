// Package preflight runs startup checks for required external software so
// the boss TUI can fail with a friendly blocking message instead of a stack
// trace once a feature that needs the missing tool is exercised.
package preflight

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/daemon/termnorm"
	"github.com/recurser/bossalib/contract/plugin/loginshell"
	"github.com/recurser/bossalib/kit/safego"
	zlog "github.com/rs/zerolog/log"
)

// AgentResolveTimeout bounds ONE `command -v <agent>` probe below. It is a
// bound, not a fix: the probe runs the user's INTERACTIVE login shell by
// deliberate design (loginshell.Flags), so it is always exposed to whatever the
// user's rc costs. 5s was tighter than a healthy rc that initialises two version
// managers, which made a slow-but-working shell indistinguishable from a missing
// agent; 20s clears a cold-cache first run on a loaded machine while staying
// well under the point where a user reads the TUI as hung.
//
// That last clause is about the WHOLE startup, which is what the user actually
// waits through — and a startup can have more than one agent enabled. It holds
// only because CheckAgentsResolvable probes them concurrently: claude and codex
// together still cost about one budget of blank screen, not two. Serialising
// them again would silently double the worst case.
//
// What makes an exceeded bound survivable at all is agentProbeTimedOutIssue,
// which says the probe ran out of time instead of blaming a missing agent.
//
// Exported so a cross-package guard can derive from it instead of duplicating
// the literal — see services/boss/internal/fixtures/presets_test.go, where a
// stale copy would let the proof scenario capture the wrong screen and still
// look green.
const AgentResolveTimeout = 20 * time.Second

var safeAgentCommandPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Issue describes a failed preflight check. Title is a short headline shown
// in bold; Detail is the multi-line explanation including install hints.
type Issue struct {
	Title   string
	Detail  string
	Warning bool
}

type LoggedOutAgent struct {
	Agent  string
	Remedy string
}

func AgentLoginWarning(agents []LoggedOutAgent) *Issue {
	if len(agents) == 0 {
		return nil
	}
	names := make([]string, len(agents))
	remedies := make([]string, len(agents))
	for i, a := range agents {
		names[i] = a.Agent
		remedies[i] = fmt.Sprintf("  %s: %s", a.Agent, a.Remedy)
	}
	verb := "is"
	lead := "Sessions using this agent fail until the CLI is logged in. Boss starts anyway."
	if len(agents) > 1 {
		verb = "are"
		lead = "Sessions using these agents fail until the CLI is logged in. Boss starts anyway."
	}
	return &Issue{
		Title:   fmt.Sprintf("%s %s not logged in", joinAgentNames(names), verb),
		Detail:  lead + "\n\n" + strings.Join(remedies, "\n"),
		Warning: true,
	}
}

func joinAgentNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	default:
		return strings.Join(names[:len(names)-1], ", ") + ", and " + names[len(names)-1]
	}
}

// CheckTmux verifies that the tmux binary is on PATH. Boss uses tmux to
// host agent sessions, so without it neither the daemon nor the attach
// flow can function.
func CheckTmux() *Issue {
	if _, err := exec.LookPath("tmux"); err == nil {
		return nil
	}
	return &Issue{
		Title:  "tmux is not installed",
		Detail: "Boss uses tmux to host agent sessions. Install it and restart boss:\n\n" + tmuxInstallHint(),
	}
}

// CheckShellTools verifies that bash and tee are on PATH. The daemon
// wraps log-tailed agent launches with `bash -c "set -o pipefail;
// <inner> 2>&1 | tee <log>"` so cron and repair runs persist their
// transcript to disk for the daemon to follow. A missing tee or bash
// kills the tmux pane the instant it starts and the boss attach UI
// just flashes back to the chat list — surface the dependency up
// front so the user sees a real error instead of an unexplained flash.
func CheckShellTools() *Issue {
	missing := make([]string, 0, 2)
	for _, bin := range []string{"bash", "tee"} {
		if _, err := exec.LookPath(bin); err != nil {
			missing = append(missing, bin)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	title := missing[0] + " is not installed"
	if len(missing) > 1 {
		title = "bash and tee are not installed"
	}
	return &Issue{
		Title: title,
		Detail: "Boss runs log-tailed agent launches through `bash | tee` so cron " +
			"and repair runs persist their tmux pane output to disk. Install " +
			"the missing tool(s) and restart boss:\n\n" + shellToolsInstallHint(missing),
	}
}

// probeRunner runs line through shell with cwd=worktree and reports whether it
// succeeded. It is the injected seam behind the agent probe; production passes
// runShell, which execs a shell-specific `command -v <agent>` under its own
// AgentResolveTimeout budget.
//
// CONTRACT: a runner that abandons the command on a deadline MUST return an
// error that WRAPS context.DeadlineExceeded (fmt.Errorf with %w, the way
// runShellWithTimeout does). checkAgentResolvable tells "the probe ran out of
// time" apart from "the agent is missing" with errors.Is against exactly that
// sentinel, and inspects nothing else about the error. A runner that returns a
// bare "timed out" error therefore regresses BOS-976 in silence: the user is
// sent hunting a PATH problem that does not exist, and every gate stays green.
//
// The contract lives here, on the seam, rather than in the branch that depends
// on it, and TestRunShellWithTimeoutWrapsDeadlineExceeded pins the production
// runner against it through a real exec rather than a hand-built error.
type probeRunner func(shell, worktree, line string) error

// CheckAgentsResolvable verifies that every enabled agent CLI resolves through
// the user's login shell in the worktree, mirroring how the daemon launches it.
//
// The probes run concurrently on purpose. Each one owns a full
// AgentResolveTimeout and this call blocks boss's first frame, so looping
// serially would make the worst-case blank screen N budgets long — 40s for a
// claude+codex setup. Started together they overlap, and a startup costs about
// one budget however many agents are enabled.
//
// The Issue returned is the first one in agents ORDER, not the first to finish,
// so which screen a user sees never depends on goroutine scheduling.
func CheckAgentsResolvable(shell string, agents []string, worktree string) *Issue {
	return checkAgentsResolvable(shell, agents, worktree, defaultProbeCache().wrap(runShell))
}

// checkAgentsResolvable is the testable body of CheckAgentsResolvable; run is
// the injected probeRunner seam (see its CONTRACT).
func checkAgentsResolvable(shell string, agents []string, worktree string, run probeRunner) *Issue {
	switch len(agents) {
	case 0:
		return nil
	case 1:
		// The overwhelmingly common shape. Left on the caller's goroutine so the
		// single-agent path stays exactly what it was before concurrency arrived.
		return checkAgentResolvable(shell, agents[0], worktree, run)
	}
	issues := make([]*Issue, len(agents))
	dones := make([]<-chan struct{}, len(agents))
	for i, agent := range agents {
		dones[i] = safego.Go(zlog.Logger, func() {
			issues[i] = checkAgentResolvable(shell, agent, worktree, run)
		})
	}
	for _, done := range dones {
		<-done
	}
	for _, issue := range issues {
		if issue != nil {
			return issue
		}
	}
	return nil
}

// CheckAgentResolvable verifies a single agent CLI resolves through the user's
// login shell in the worktree, mirroring how the daemon launches it. Callers
// probing a whole startup's worth of agents want CheckAgentsResolvable, which
// keeps the aggregate cost to one budget.
func CheckAgentResolvable(shell, agent, worktree string) *Issue {
	return checkAgentResolvable(shell, agent, worktree, defaultProbeCache().wrap(runShell))
}

// checkAgentResolvable verifies the agent CLI resolves through the user's login
// shell in the worktree, mirroring how the daemon launches it. run is the
// injected probeRunner seam — read its CONTRACT before passing anything other
// than runShell, because the timeout branch below depends on it.
func checkAgentResolvable(shell, agent, worktree string, run probeRunner) *Issue {
	if !safeAgentCommandPattern.MatchString(agent) {
		return &Issue{
			Title: agent + " is not a valid agent command",
			Detail: fmt.Sprintf(
				"Boss cannot check the enabled agent provider %q because its command name "+
					"is not safe to pass to shell preflight. Use only letters, numbers, dot, "+
					"underscore, and hyphen, starting with a letter or number.",
				agent),
		}
	}
	if shell == "" {
		return nil
	}
	if !loginshell.IsSupported(shell) {
		return nil
	}
	// `command -v` probes the same login shell + worktree the daemon launches
	// through, so it catches a missing PATH/shim binary up front. It assumes the
	// agent resolves as a PATH/shim entry (how every supported agent ships); an
	// agent provided purely as a shell function or alias could diverge from the
	// `exec`-based launch wrap, but none do today.
	if err := run(shell, worktree, "command -v "+agent); err != nil {
		// A deadline is NOT a missing agent. Every probeRunner wraps the sentinel
		// with %w for exactly this branch (see the CONTRACT on the type): without
		// it a shell that is merely slow to start reports the agent as
		// unresolvable and sends the user hunting a PATH problem that does not
		// exist (BOS-976).
		if errors.Is(err, context.DeadlineExceeded) {
			return agentProbeTimedOutIssue(shell, agent, worktree, AgentResolveTimeout)
		}
		return agentNotFoundIssue(shell, agent, worktree)
	}
	return nil
}

// agentProbeTimedOutIssue renders the probe-timed-out screen. timeout is passed
// in rather than read from AgentResolveTimeout here so the message cannot drift
// from the budget that actually elapsed.
func agentProbeTimedOutIssue(shell, agent, worktree string, timeout time.Duration) *Issue {
	flags := strings.Join(loginshell.Flags(shell), " ")
	line := loginshell.CommandLine(shell, "command -v "+agent)
	return &Issue{
		Title: "checking " + agent + " timed out after " + timeout.String(),
		Detail: fmt.Sprintf(
			"Boss checks %s by running it through your login shell (%s) in the worktree, "+
				"but the shell did not answer within %s. This is your interactive shell "+
				"startup being slow, not a missing %s — the check never got far enough to "+
				"say either way.\n\nVersion managers that scan every PATH entry on startup "+
				"(pyenv/nodenv/rbenv/asdf/mise) are the usual cause, and a single slow or "+
				"permission-gated PATH directory can add tens of seconds on its own. Time it "+
				"with:\n\n    time %s %s %q\n\nand trim whatever dominates, then restart "+
				"boss. (checked in: %s)",
			agent, shell, timeout, agent, shell, flags, line, worktree),
	}
}

func agentNotFoundIssue(shell, agent, worktree string) *Issue {
	flags := strings.Join(loginshell.Flags(shell), " ")
	line := loginshell.CommandLine(shell, "command -v "+agent)
	return &Issue{
		Title: agent + " was not found for this project",
		Detail: fmt.Sprintf(
			"Boss launches %s through your login shell (%s) in the worktree, but it "+
				"could not be resolved there. If you use a per-project version manager "+
				"(nodenv/asdf/mise) or a project-local install, make sure `%s` works when "+
				"you run it in:\n\n    %s\n\n(checked: %s %s %q)",
			agent, shell, agent, worktree, shell, flags, line),
	}
}

func runShell(shell, worktree, line string) error {
	return runShellWithTimeout(shell, worktree, line, AgentResolveTimeout)
}

func runShellWithTimeout(shell, worktree, line string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	return classifyProbeResult(runShellContext(ctx, shell, worktree, line), ctx.Err(), timeout)
}

// classifyProbeResult turns a probe's exit status plus its context state into
// the error checkAgentResolvable branches on. runErr is what the command
// reported; ctxErr is ctx.Err() read after it returned.
//
// The runErr != nil guard is load-bearing, not defensive. A shell that answers
// successfully in the last moments before the deadline leaves ctx.Err() ==
// DeadlineExceeded behind it while the probe itself SUCCEEDED, and reporting
// that as a timeout would put a blocking "checking claude timed out" screen in
// front of a user whose agent resolves fine — the same misdiagnosis BOS-976
// exists to remove, only pointed the other way.
//
// errors.Is rather than ==, because ctx.Err() is only documented to BE a
// DeadlineExceeded, not to be the sentinel value itself.
func classifyProbeResult(runErr, ctxErr error, timeout time.Duration) error {
	if runErr != nil && errors.Is(ctxErr, context.DeadlineExceeded) {
		// Wrapped with %w deliberately: that is what makes the timeout branch in
		// checkAgentResolvable fire instead of the not-found one.
		return fmt.Errorf("shell command timed out after %s: %w", timeout, ctxErr)
	}
	return runErr
}

func runShellContext(ctx context.Context, shell, worktree, line string) error {
	args := append(loginshell.Flags(shell), loginshell.CommandLine(shell, line))
	// #nosec G204 -- operator/env login shell running a configured command line; local-trust
	// owner=@recurser review-by=2027-01-18 issue=BOS-28
	cmd := exec.CommandContext(ctx, shell, args...)
	cmd.Dir = worktree
	return cmd.Run()
}

func tmuxInstallHint() string {
	switch runtime.GOOS {
	case "darwin":
		return "  brew install tmux"
	case "linux":
		return "  sudo apt install tmux        # Debian/Ubuntu\n" +
			"  sudo dnf install tmux        # Fedora\n" +
			"  sudo pacman -S tmux          # Arch"
	default:
		return fmt.Sprintf("  See https://github.com/tmux/tmux/wiki/Installing for %s", runtime.GOOS)
	}
}

func shellToolsInstallHint(missing []string) string {
	pkgs := map[string]struct {
		darwin string
		debian string
		fedora string
		arch   string
	}{
		"bash": {darwin: "bash", debian: "bash", fedora: "bash", arch: "bash"},
		"tee":  {darwin: "coreutils", debian: "coreutils", fedora: "coreutils", arch: "coreutils"},
	}
	seen := map[string]bool{}
	var darwinPkgs, debianPkgs, fedoraPkgs, archPkgs []string
	for _, m := range missing {
		p, ok := pkgs[m]
		if !ok {
			continue
		}
		if !seen["darwin:"+p.darwin] {
			darwinPkgs = append(darwinPkgs, p.darwin)
			seen["darwin:"+p.darwin] = true
		}
		if !seen["debian:"+p.debian] {
			debianPkgs = append(debianPkgs, p.debian)
			seen["debian:"+p.debian] = true
		}
		if !seen["fedora:"+p.fedora] {
			fedoraPkgs = append(fedoraPkgs, p.fedora)
			seen["fedora:"+p.fedora] = true
		}
		if !seen["arch:"+p.arch] {
			archPkgs = append(archPkgs, p.arch)
			seen["arch:"+p.arch] = true
		}
	}
	switch runtime.GOOS {
	case "darwin":
		return fmt.Sprintf("  brew install %s", strings.Join(darwinPkgs, " "))
	case "linux":
		return fmt.Sprintf("  sudo apt install %s        # Debian/Ubuntu\n", strings.Join(debianPkgs, " ")) +
			fmt.Sprintf("  sudo dnf install %s        # Fedora\n", strings.Join(fedoraPkgs, " ")) +
			fmt.Sprintf("  sudo pacman -S %s          # Arch", strings.Join(archPkgs, " "))
	default:
		return fmt.Sprintf("  Install the missing tools (%s) for %s.", strings.Join(missing, ", "), runtime.GOOS)
	}
}

// CheckTerminal verifies that a usable terminal type resolves for the attach
// PTY. Boss auto-falls-back to xterm-256color when $TERM has no terminfo entry,
// so this only blocks the rare box where neither $TERM nor xterm-256color
// resolves — otherwise tmux would exit with "missing or unsuitable terminal".
func CheckTerminal() *Issue {
	return checkTerminal(os.Getenv("TERM"), termnorm.Resolvable)
}

// checkTerminal is the testable body of CheckTerminal; resolvable is
// injected for testability, mirroring checkAgentResolvable's run seam.
// Production passes termnorm.Resolvable.
func checkTerminal(term string, resolvable func(string) bool) *Issue {
	if term != "" && resolvable(term) {
		return nil
	}
	if resolvable(termnorm.FallbackTERM) {
		return nil // auto-fallback will cover it; not a blocking failure.
	}
	shown := term
	if shown == "" {
		shown = "(unset)"
	}
	return &Issue{
		Title: "no usable terminal type is available",
		Detail: fmt.Sprintf(
			"tmux needs a terminfo entry to host agent sessions, but neither your "+
				"terminal (TERM=%s) nor the %s fallback resolves on this "+
				"host. Install a terminfo database (macOS ships one with ncurses; on "+
				"Linux install `ncurses-term`) or set a resolvable TERM:\n\n"+
				"  export TERM=%s",
			shown, termnorm.FallbackTERM, termnorm.FallbackTERM),
	}
}

// DaemonIssue wraps a daemon-connection error in an Issue suitable for
// display on the same blocking screen used for missing-software failures.
func DaemonIssue(err error) *Issue {
	return &Issue{
		Title: "Cannot connect to the bossd daemon",
		Detail: fmt.Sprintf("%v\n\n", err) +
			daemonRemediationDetail(),
	}
}

func daemonRemediationDetail() string {
	return "Try:\n\n" +
		"  boss daemon restart   # start or restart the daemon\n" +
		"  boss daemon status    # inspect daemon health\n" +
		"  boss daemon install   # set up automatic startup\n" +
		"  bossd                 # start the daemon manually"
}
