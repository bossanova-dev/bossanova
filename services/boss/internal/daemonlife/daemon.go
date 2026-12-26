// Package daemon manages the bossd daemon lifecycle across platforms.
// This file contains platform-independent types and functions.
package daemonlife

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/daemon/daemonbin"
	"github.com/recurser/bossalib/contract/daemon/socketauth"
)

const (
	// LifecycleStartupTimeout bounds waits for bossd to finish startup work and
	// begin accepting socket connections. It tracks LifecycleShutdownTimeout
	// because startup launches the same plugin set shutdown has to stop; the
	// coupling is asserted in daemon_test.go.
	LifecycleStartupTimeout = 60 * time.Second
	// LifecycleShutdownTimeout covers bossd's graceful shutdown path up to the
	// point the gRPC listener closes — cron drain, the failover proxy drain
	// (BOS-888), the plugin host stop and the server shutdown. It is a CEILING,
	// not a sleep: every wait built on it polls and returns the moment the
	// socket goes, so the only cost of headroom is a slower error in a genuinely
	// wedged shutdown. Undershooting is the expensive direction: the installed
	// `boss daemon restart` path returns an error here WITHOUT starting the
	// replacement daemon, so a shutdown that legitimately outruns this leaves
	// the machine with no daemon at all. The legs are enumerated and summed in
	// daemon_test.go, which is what trips when one of them grows.
	LifecycleShutdownTimeout = 60 * time.Second
	// LifecyclePollInterval is the shared cadence for daemon socket lifecycle
	// probes.
	LifecyclePollInterval = 100 * time.Millisecond
)

// RestartRecoveryHint is the wording a restart failure path uses once it has
// established that nothing is left serving, so those paths speak with one
// voice. It leads with a claim about the host ("the daemon is now stopped"),
// so it is only correct behind a probe: verifiedRestartOutcome gates it on
// bossdStillRunningProbe, and `boss daemon restart`'s readiness-timeout path
// gates it on the serving-mode probe (restartRecoveryHint in api/cli/daemon/handlers.go),
// which picks different wording when a daemon is still running. What IS
// universal across restart failure paths is naming `boss daemon start` —
// pointing at `boss daemon status` instead left recovery undiscoverable to the
// operator it stranded (BOS-1181).
const RestartRecoveryHint = "the daemon is now stopped — run 'boss daemon start'"

// Status represents the daemon's current state.
type Status struct {
	// Installed reports that the service manager is configured for the daemon:
	// a plist on macOS, a unit file on Linux. It says nothing about processes.
	Installed bool
	// Running reports that the service manager owns a live process for the
	// job. BOS-1218: on macOS this requires a PID in the `launchctl list`
	// answer, because that command exits 0 for a job launchd has merely
	// REGISTERED — so the exit code alone could not tell a registration from a
	// running process, and Running was true for a daemon that owned nothing.
	//
	// "Running implies a non-zero PID" is a LAUNCHD invariant, not a universal
	// one, and reading it as universal is how a caller writes a guard that is
	// vacuous on the other substrate. On systemd Running is
	// `systemctl --user is-active` compared against "active", and the MainPID
	// read that follows it is a SEPARATE systemctl call that can fail or
	// return an unparseable value — so Running = true with PID = 0 and
	// PIDKnown = false is a shape only Linux can produce, and it is exactly
	// the shape api/cli/daemon/daemon_supervision.go keys its no-service-PID rung on.
	Running bool
	// PID is the process ID the service manager reports for the job, or 0.
	PID int
	// PIDKnown reports whether the service manager's answer SETTLED the PID,
	// as distinct from PID simply being 0.
	//
	// BOS-1218 R2a: without it a zero PID stood for two opposite observations
	// — "the service manager answered, and the job owns no process" and "the
	// service manager could not be asked, or its answer could not be read".
	// A sentinel rendered for two opposite causes is not a diagnostic
	// (docs/solutions/design-patterns/a-sentinel-rendered-for-two-opposite-causes-is-not-a-diagnostic.md),
	// and keying the new Running verdict on PID > 0 alone would have rebuilt
	// the original bug one notch over. False therefore always means "could not
	// tell"; what a settled answer looks like is substrate-specific and is
	// documented at each assignment site (launchd.go, systemd.go).
	PIDKnown bool
	// ServicePath is the plist path on macOS, the unit path on Linux.
	ServicePath string
}

// Install registers the daemon with the system service manager.
// bossdPath is the absolute path to the bossd binary. If force is false and
// the service file already exists, Install returns an error to avoid
// overwriting an existing installation.
//
// A BOSS_SETTINGS_PATH that cannot be baked into the service is refused here,
// before any platform path stages a binary or writes a file (BOS-1368).
func Install(bossdPath string, force bool) error {
	if err := validatePath(bossdPath); err != nil {
		return err
	}
	if _, err := serviceSettingsPath(); err != nil {
		return err
	}
	return platformInstall(bossdPath, force)
}

// skipLaunchctl reports whether service-manager invocations (launchctl on
// macOS, systemctl on Linux) should be skipped. Set via the
// BOSS_DAEMON_SKIP_LAUNCHCTL env var so tests can exercise file-writing
// behaviour without touching the host's service manager.
func skipLaunchctl() bool {
	return os.Getenv("BOSS_DAEMON_SKIP_LAUNCHCTL") != ""
}

var executablePath = os.Executable

// parseLeadingInt reads an integer off the front of s, reporting whether one
// was there at all.
//
// It exists so a failed parse cannot be mistaken for a parse of zero: the
// service-manager probes derive Status.PIDKnown from the second return, and
// fmt.Sscanf's own convention — leave the destination untouched and return an
// error — is easy to write past when the destination is a struct field
// (BOS-1218).
func parseLeadingInt(s string) (int, bool) {
	var v int
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &v); err != nil {
		return 0, false
	}
	return v, true
}

// validatePath checks that a path is safe to use in service templates.
// Prevents template injection via newlines or other control characters.
func validatePath(p string) error {
	if strings.ContainsAny(p, "\n\r\x00") {
		return fmt.Errorf("path contains invalid characters: %q", p)
	}
	return nil
}

// Uninstall removes the daemon from the system service manager.
func Uninstall() error {
	return platformUninstall()
}

// Restart restarts the installed daemon through the platform service manager.
func Restart() error {
	return platformRestart()
}

// Stop asks the platform service manager to terminate the running daemon.
// It is safe to call when the daemon is already stopped — the platform
// implementation swallows "not loaded" errors.
func Stop() error {
	return platformStop()
}

// GetStatus returns the current daemon status.
func GetStatus() (*Status, error) {
	return platformGetStatus()
}

// ServiceRegistered reports whether this profile already has a service-manager
// registration: the bossd LaunchAgent plist or systemd unit, or, on macOS, the
// root watchdog's plist.
func ServiceRegistered() (bool, error) {
	st, err := GetStatus()
	if err != nil {
		return false, err
	}
	return st.Installed || platformWatchdogPlistPresent(), nil
}

// McpInstall registers the local MCP server with the system service manager so
// it auto-starts and serves Streamable HTTP on 127.0.0.1:port. mcpBinPath is
// the absolute path to the mcp binary.
func McpInstall(mcpBinPath string, port int, force bool) error {
	if err := validatePath(mcpBinPath); err != nil {
		return err
	}
	if _, err := serviceSettingsPath(); err != nil {
		return err
	}
	return platformMcpInstall(mcpBinPath, port, force)
}

// McpUninstall removes the MCP server from the system service manager.
func McpUninstall() error {
	return platformMcpUninstall()
}

// McpStart starts (or restarts) the installed MCP LaunchAgent/service.
func McpStart() error {
	return platformMcpStart()
}

// McpStop stops the running MCP server, leaving its service file in place.
func McpStop() error {
	return platformMcpStop()
}

// McpGetStatus returns the current MCP server status.
func McpGetStatus() (*Status, error) {
	return platformMcpGetStatus()
}

// StartMode reports HOW the daemon came to be running, which is not something
// a bare error can express: the service-manager path and the direct-spawn
// fallback both succeed and both leave a serving socket behind, but only one
// of them leaves the daemon supervised.
//
// BOS-1183: the fallback spawn has no KeepAlive restart and does not survive a
// reboot, and `boss daemon start` reported it identically to a supervised
// start. Losing supervision is a legitimate recovery, but never a silent one,
// so the start path has to hand its caller the fact.
type StartMode int

const (
	// StartModeUnknown is the zero value, carried by every error return: when
	// the start failed there is no mode to report, and a caller must not read
	// the absence of a mode as a supervised start.
	StartModeUnknown StartMode = iota

	// StartModeAlreadyRunning means nothing was started because the socket was
	// already being served. Supervision is whatever the running daemon already
	// had; this call did not change it.
	StartModeAlreadyRunning

	// StartModeServiceManager means the platform service manager (launchd on
	// macOS, systemd --user on Linux) started the daemon, so it is supervised:
	// it restarts on failure and comes back after a reboot.
	StartModeServiceManager

	// StartModeDetached means the daemon was spawned directly as a detached
	// background process because the service manager did not serve the socket.
	// It runs, but nothing supervises it.
	StartModeDetached
)

func (m StartMode) String() string {
	switch m {
	case StartModeAlreadyRunning:
		return "already-running"
	case StartModeServiceManager:
		return "service-manager"
	case StartModeDetached:
		return "detached"
	default:
		return "unknown"
	}
}

// EnsureRunning checks if the daemon socket is reachable. If not, it attempts
// to start bossd and waits for the socket to become available.
//
// It is consumed as a bare func(string) error in several places; callers that
// need to know whether the daemon ended up supervised use
// EnsureRunningWithMode instead.
func EnsureRunning(socketPath string) error {
	_, err := EnsureRunningWithMode(socketPath)
	return err
}

// EnsureRunningWithMode is EnsureRunning plus the StartMode describing which
// path satisfied the request. The mode is StartModeUnknown on error.
//
// It always allows the detached fallback: it backs newClient's auto-start on
// every boss command, and BOS-1203 deliberately keeps the unsupervised spawn
// reachable there so a broken service never leaves the host with no daemon.
func EnsureRunningWithMode(socketPath string) (StartMode, error) {
	return EnsureRunningWithPolicy(socketPath, AllowDetachedFallback)
}

// DetachedFallbackPolicy decides what the start path does when the platform
// service manager did not serve the socket.
//
// BOS-1519: an explicit `boss daemon start` used to fall through to an
// unsupervised direct spawn even with a LaunchAgent, watchdog or systemd unit
// installed. That daemon then held the singleton lock, and the installed
// service could only fail against it — launchd logged 9,761 spawn attempts in
// a day while a detached bossd served. The command the operator ran by hand
// now refuses that shape instead of creating it.
type DetachedFallbackPolicy int

const (
	// AllowDetachedFallback is the zero value and the historic behaviour:
	// spawn bossd directly whenever the service manager did not serve.
	AllowDetachedFallback DetachedFallbackPolicy = iota

	// RefuseDetachedFallbackWhenServiceInstalled returns
	// ErrServiceInstalledNotServing instead of spawning when a service is
	// installed for this profile. With no service installed it still spawns:
	// there is no service manager to prefer, and refusing would leave the host
	// with no way to start a daemon.
	RefuseDetachedFallbackWhenServiceInstalled
)

func (p DetachedFallbackPolicy) String() string {
	switch p {
	case AllowDetachedFallback:
		return "allow-detached"
	case RefuseDetachedFallbackWhenServiceInstalled:
		return "refuse-detached-when-service-installed"
	default:
		return "unknown"
	}
}

// ErrServiceInstalledNotServing is returned under
// RefuseDetachedFallbackWhenServiceInstalled when a service is installed for
// this profile but the service manager did not bring the socket up. No
// detached daemon was started. The wrapping error names the service path.
var ErrServiceInstalledNotServing = errors.New("a service is installed for this profile but the service manager did not serve the daemon socket")

// serviceManagerStartWait bounds the wait for the service manager (launchctl
// load, systemctl start) to serve the socket on the start path.
//
// It is a package var and NOT LifecycleStartupTimeout used directly because
// that is a const daemon_test.go asserts against, so a test whose service
// manager never serves would sleep a real minute — the same reason
// watchdogRespawnWait is a var. Production keeps the full budget.
var serviceManagerStartWait = LifecycleStartupTimeout

// EnsureRunningWithPolicy is EnsureRunningWithMode with the caller choosing
// what happens when an installed service manager does not serve the socket.
// The mode is StartModeUnknown on error.
func EnsureRunningWithPolicy(socketPath string, policy DetachedFallbackPolicy) (StartMode, error) {
	// Try to connect to the existing socket.
	if isSocketReachable(socketPath) {
		return StartModeAlreadyRunning, nil
	}

	return platformEnsureRunningWithPolicy(socketPath, policy)
}

// refuseDetachedFallback is the shared refusal both platforms return in place
// of the detached spawn. It re-probes first: a daemon that came up while the
// service manager was being waited on is a success, not a refusal.
func refuseDetachedFallback(socketPath, servicePath, reason string) (StartMode, error) {
	if isSocketReachable(socketPath) {
		return StartModeAlreadyRunning, nil
	}
	if reason != "" {
		reason = " (" + reason + ")"
	}
	return StartModeUnknown, fmt.Errorf("%w: %s is installed but %s is not being served%s; no detached, unsupervised bossd was started",
		ErrServiceInstalledNotServing, servicePath, socketPath, reason)
}

// ResolveBossdPath finds the bossd binary. It checks:
// 1. Next to the boss binary (same directory)
// 2. In $PATH
//
// Linux reports the running executable with Homebrew's symlinks resolved, so
// the result goes through StableHomebrewBinary: callers record it in service
// files that must outlive the installed version.
func ResolveBossdPath() (string, error) {
	// Check next to the current executable.
	exe, err := executablePath()
	if err == nil {
		exeDir := filepath.Dir(exe)
		candidate := filepath.Join(exeDir, "bossd")
		if _, err := os.Stat(candidate); err == nil {
			return daemonbin.StableHomebrewBinary(candidate), nil
		}
	}

	// Check $PATH.
	path, err := exec.LookPath("bossd")
	if err == nil {
		return filepath.Abs(path)
	}

	return "", fmt.Errorf("bossd not found (install it next to boss or add it to PATH)")
}

// ResolveMcpPath finds the MCP binary, preferring the distributed name
// "boss-mcp" over the local-dev name "mcp". It checks next to the current
// executable first, then $PATH, and returns a path that survives a Homebrew
// upgrade as ResolveBossdPath does.
func ResolveMcpPath() (string, error) {
	exe, err := executablePath()
	if err == nil {
		for _, name := range []string{"boss-mcp", "mcp"} {
			candidate := filepath.Join(filepath.Dir(exe), name)
			if _, err := os.Stat(candidate); err == nil {
				return daemonbin.StableHomebrewBinary(candidate), nil
			}
		}
	}

	for _, name := range []string{"boss-mcp", "mcp"} {
		if path, err := exec.LookPath(name); err == nil {
			return filepath.Abs(path)
		}
	}

	return "", fmt.Errorf("mcp not found (install boss-mcp or mcp next to boss or add it to PATH)")
}

// isSocketReachable checks if a Unix socket is connectable.
var dialUnixSocket = net.DialTimeout

func isSocketReachable(socketPath string) bool {
	conn, err := dialUnixSocket("unix", socketPath, 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// IsSocketReachable is the exported probe used by callers (e.g. the TUI's
// daemon-wait screen) that need to poll for the daemon coming back online
// without triggering platformEnsureRunning's launchctl/systemd dance.
func IsSocketReachable(socketPath string) bool {
	return isSocketReachable(socketPath)
}

// waitForSocket polls for the socket to become reachable.
func waitForSocket(socketPath string, timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	ticker := time.NewTicker(LifecyclePollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
			if isSocketReachable(socketPath) {
				return true
			}
		}
	}
}

// MCPTokenRotation describes the new credential and whether its managed server
// has loaded it. The token is transient; callers must not persist or log it.
type MCPTokenRotation struct {
	Token                 string
	Restarted             bool
	ManualRestartRequired bool
}

// RotateMCPHTTPToken is the shared CLI and TUI rotation path. A stopped managed
// service stays stopped; an unmanaged HTTP process must be restarted by its owner.
func RotateMCPHTTPToken(socketPath string, status func() (*Status, error), stop, start func() error) (MCPTokenRotation, error) {
	st, err := status()
	if err != nil {
		return MCPTokenRotation{}, fmt.Errorf("MCP status before token rotation: %w", err)
	}
	if st == nil {
		return MCPTokenRotation{}, fmt.Errorf("MCP status unavailable")
	}
	token, err := socketauth.RotateHTTPToken(socketPath)
	if err != nil {
		return MCPTokenRotation{}, err
	}
	result := MCPTokenRotation{Token: token, ManualRestartRequired: !st.Installed}
	if st.Installed && st.Running {
		if err := stop(); err != nil {
			return result, fmt.Errorf("MCP HTTP token rotated, but stopping the service failed; restart it manually: %w", err)
		}
		if err := start(); err != nil {
			return result, fmt.Errorf("MCP HTTP token rotated, but starting the service failed; restart it manually: %w", err)
		}
		result.Restarted = true
	}
	return result, nil
}
