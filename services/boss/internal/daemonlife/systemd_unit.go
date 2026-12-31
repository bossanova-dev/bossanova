//go:build linux

package daemonlife

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/recurser/bossalib/contract/daemon/daemonbin"
)

// warnUnitRefreshFailed reports a unit that could not be brought up to date.
// The command it precedes still runs: a unit file this user cannot write (a
// NixOS store link, say) must not make the daemon impossible to stop.
var warnUnitRefreshFailed = func(service string, err error) {
	_, _ = fmt.Fprintf(os.Stderr, "boss: could not update %s before using it: %v\n", service, err)
}

// processExecutable returns the binary a running process was started from.
var processExecutable = func(pid int) (string, error) {
	return os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
}

// refreshBossdUnit repairs an installed bossd unit. It has to run before every
// stop as well as every start: systemd applies the KillMode it has loaded when
// the unit stops, so repairing the unit between the two halves of a restart
// would be too late for the running chats.
func refreshBossdUnit() {
	path, err := platformServicePath()
	if err == nil {
		err = refreshUnit(path, func(unit string) string { return addMissingDirectives(stableExecStart(unit)) })
	}
	if err != nil {
		warnUnitRefreshFailed(ServiceName, err)
	}
}

func refreshMcpUnit() {
	path, err := mcpServicePath()
	if err == nil {
		err = refreshUnit(path, stableExecStart)
	}
	if err != nil {
		warnUnitRefreshFailed(McpServiceName, err)
	}
}

// refreshUnit edits an installed unit in place and has systemd load it. It does
// not render the unit afresh, because the PATH in it came from the shell that
// installed it and this one may be narrower.
func refreshUnit(path string, update func(string) string) error {
	// #nosec G304 -- both callers pass a fixed per-user systemd unit path; non-secret local service state.
	// owner=@recurser review-by=2027-01-18 issue=BOS-28
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read unit file: %w", err)
	}
	if updated := update(string(data)); updated != string(data) {
		// #nosec G306 -- non-secret systemd user unit file; 0o644 is the conventional unit-file mode.
		// owner=@recurser review-by=2027-01-18 issue=BOS-28
		if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
			return fmt.Errorf("write unit file: %w", err)
		}
	}
	if skipLaunchctl() {
		return nil
	}
	// Even when the file was already current, so an earlier failed reload heals.
	if out, err := runSystemctl("--user", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// stableExecStart points a unit installed from a Homebrew keg, which the next
// `brew upgrade` deletes, at the path that follows upgrades.
func stableExecStart(unit string) string {
	binary := execStartBinary(unit)
	return strings.Replace(unit, "ExecStart="+binary, "ExecStart="+daemonbin.StableHomebrewBinary(binary), 1)
}

func execStartBinary(unit string) string {
	for line := range strings.SplitSeq(unit, "\n") {
		if command, ok := strings.CutPrefix(line, "ExecStart="); ok {
			binary, _, _ := strings.Cut(command, " ")
			return binary
		}
	}
	return ""
}

// chatSafetyDirectives are the [Service] lines a unit installed by an older boss
// may lack; unitTemplate says what each is for.
var chatSafetyDirectives = []string{"KillMode=process", "OOMPolicy=continue", "CPUWeight=1000"}

// addMissingDirectives adds chatSafetyDirectives, leaving any the operator chose.
func addMissingDirectives(unit string) string {
	var missing strings.Builder
	for _, directive := range chatSafetyDirectives {
		name, _, _ := strings.Cut(directive, "=")
		if !strings.Contains(unit, "\n"+name+"=") {
			missing.WriteString(directive + "\n")
		}
	}
	return strings.Replace(unit, "[Service]\n", "[Service]\n"+missing.String(), 1)
}

// restartOutdatedMcp moves a running MCP server onto the installed binary after
// an upgrade. A server that is stopped, already current or impossible to
// identify is left as it is.
func restartOutdatedMcp() {
	refreshMcpUnit()
	st, err := platformMcpGetStatus()
	if err != nil || !st.Running || !st.PIDKnown {
		return
	}
	running, err := processExecutable(st.PID)
	if err != nil {
		return
	}
	// #nosec G304 -- mcpServicePath's fixed per-user systemd unit path; non-secret local service state.
	// owner=@recurser review-by=2027-01-18 issue=BOS-28
	unit, err := os.ReadFile(st.ServicePath)
	if err != nil {
		return
	}
	installed, err := filepath.EvalSymlinks(execStartBinary(string(unit)))
	if err != nil || installed == running {
		return
	}
	if err := platformMcpStart(); err != nil {
		warnUnitRefreshFailed(McpServiceName, err)
	}
}
