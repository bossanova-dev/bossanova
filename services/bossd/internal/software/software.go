// Package software updates and restarts this machine's own Bossanova, so a
// person can do both from any of their apps.
package software

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/mod/semver"

	"github.com/recurser/bossalib/kit/buildinfo"
	"github.com/recurser/bossalib/kit/safego"
)

// State is where the machine stands with its software.
type State int

const (
	// Unknown is a newest release that could not be read.
	Unknown State = iota
	Current
	UpdateAvailable
	Updating
	Restarting
	Failed
	// ManagedElsewhere is a machine the Mac app updates, or one built from source.
	ManagedElsewhere
)

// Status is what a person's apps show about the software.
type Status struct {
	Version string
	Latest  string
	State   State
	// InterruptedRuns have no terminal of their own, so a restart cuts them off.
	InterruptedRuns int
	Failure         string
}

// Refusal is an error in words for the person. It never holds a path or
// anything else about the machine, because the hosted service relays it.
type Refusal struct{ words string }

func (r *Refusal) Error() string { return r.words }

var (
	errManagedElsewhere = &Refusal{"Bossanova on this computer is updated by its Mac app, or was built from source. Update it there."}
	errCannotRestart    = &Refusal{"Bossanova can’t restart itself on this computer. Quit the app there and open it again."}
)

const (
	checkEvery   = 10 * time.Minute
	checkTimeout = 20 * time.Second
	// restartGrace lets the reply to the person leave before the connection drops.
	restartGrace = time.Second
	// takeoverWait is how long a finished restart may leave this process running.
	takeoverWait = time.Minute
)

// Commands runs boss.
type Commands interface {
	// Output runs boss and returns what it printed.
	Output(ctx context.Context, args ...string) (string, error)
	// Detached runs boss so that it outlives this process, which it replaces.
	Detached(args ...string) (string, error)
	// Installed is whether there is a boss to run.
	Installed() bool
}

// Manager follows one update or restart at a time.
type Manager struct {
	version string
	boss    Commands
	runs    func(context.Context) (int, error)
	logger  zerolog.Logger
	grace   time.Duration
	wait    time.Duration

	checking sync.Mutex // one check at a time

	mu        sync.Mutex
	state     State // Updating, Restarting, Failed, or Unknown for none of them
	failure   string
	latest    string
	checkedAt time.Time
}

// NewManager updates the running version through boss. runs counts the runs a
// restart would cut off.
func NewManager(boss Commands, runs func(context.Context) (int, error), logger zerolog.Logger) *Manager {
	return &Manager{version: buildinfo.Version, boss: boss, runs: runs, logger: logger, grace: restartGrace, wait: takeoverWait}
}

// Status looks for a newer release when the last look is old, unless an update
// is under way.
func (m *Manager) Status(ctx context.Context) Status {
	if m.isManagedHere() {
		m.check(ctx)
	}
	return m.snapshot(ctx)
}

// Update starts installing the newest release, which restarts the daemon.
func (m *Manager) Update(ctx context.Context) (Status, error) {
	if !m.isManagedHere() {
		return Status{}, errManagedElsewhere
	}
	m.start(Updating, m.update)
	return m.snapshot(ctx), nil
}

// Restart starts the daemon again on the version it has.
func (m *Manager) Restart(ctx context.Context) (Status, error) {
	if !m.boss.Installed() {
		return Status{}, errCannotRestart
	}
	m.start(Restarting, m.restart)
	return m.snapshot(ctx), nil
}

func (m *Manager) isManagedHere() bool {
	return m.boss.Installed() && buildinfo.IsReleaseVersion(m.version)
}

func (m *Manager) snapshot(ctx context.Context) Status {
	runs, err := m.runs(ctx)
	if err != nil {
		m.logger.Warn().Err(err).Msg("could not count the runs a restart would cut off")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Status{Version: m.version, Latest: m.latest, State: m.state, InterruptedRuns: runs, Failure: m.failure}
	switch {
	case s.State != Unknown:
	case !m.isManagedHere():
		s.State = ManagedElsewhere
	case s.Latest == "":
	case semver.Compare(s.Version, s.Latest) < 0:
		s.State = UpdateAvailable
	default:
		s.State = Current
	}
	return s
}

// start runs work unless something is under way already.
func (m *Manager) start(state State, work func() error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == Updating || m.state == Restarting {
		return
	}
	m.state, m.failure = state, ""
	safego.Go(m.logger, func() {
		err := work()
		if err == nil {
			// A restart that worked has replaced this process by now.
			time.Sleep(m.wait)
			err = errStillRunning
		}
		m.logger.Error().Err(err).Msg("the software update or restart did not finish")
		m.mu.Lock()
		defer m.mu.Unlock()
		m.state, m.failure = Failed, failureWords(state, err)
	})
}

var errStillRunning = errors.New("the old daemon is still running")

// update installs the newest release. boss restarts the daemon when it
// installed something, which ends this process; when it is up to date and this
// process lives on, only the daemon was behind.
func (m *Manager) update() error {
	if out, err := m.boss.Detached("upgrade", "--yes"); err != nil {
		return &commandError{out: out, err: err}
	}
	return m.restart()
}

func (m *Manager) restart() error {
	time.Sleep(m.grace)
	if out, err := m.boss.Detached("daemon", "restart"); err != nil {
		return &commandError{out: out, err: err}
	}
	return nil
}

var (
	availableRE = regexp.MustCompile(`(?m)^upgrade available: \S+ -> (v\S+)$`)
	upToDateRE  = regexp.MustCompile(`(?m)^boss is up to date \((v\S+)\)$`)
)

// check asks boss what the newest release is.
func (m *Manager) check(ctx context.Context) {
	m.checking.Lock()
	defer m.checking.Unlock()
	m.mu.Lock()
	isFresh := time.Since(m.checkedAt) < checkEvery || m.state == Updating || m.state == Restarting
	m.mu.Unlock()
	if isFresh {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	out, err := m.boss.Output(ctx, "upgrade", "--check")
	latest := ""
	for _, re := range []*regexp.Regexp{availableRE, upToDateRE} {
		if found := re.FindStringSubmatch(out); found != nil && buildinfo.IsReleaseVersion(found[1]) {
			latest = found[1]
		}
	}
	if latest == "" {
		m.logger.Warn().Err(err).Msg("could not read the newest release")
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.latest, m.checkedAt = latest, time.Now()
}

// commandError keeps what boss printed for choosing the person's words. The
// output can hold paths, so it goes in no message.
type commandError struct {
	out string
	err error
}

func (e *commandError) Error() string { return "boss: " + e.err.Error() }
func (e *commandError) Unwrap() error { return e.err }

func failureWords(state State, err error) string {
	if state == Restarting {
		return "It couldn’t restart. Try again, or restart that computer."
	}
	var failed *commandError
	if errors.As(err, &failed) {
		out := strings.ToLower(failed.out)
		switch {
		case strings.Contains(out, "permission denied"), strings.Contains(out, "not writable"):
			return "Bossanova is installed where only an administrator can replace it. Update it on that computer."
		case strings.Contains(out, "rate limit"):
			return "GitHub is limiting downloads for now. Try again in an hour."
		case strings.Contains(out, "download"), strings.Contains(out, "dial tcp"), strings.Contains(out, "timeout"):
			return "The download stopped. Check that computer’s connection, then try again."
		}
	}
	return "The update didn’t finish. Try again, or update it on that computer."
}
