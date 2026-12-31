// Package chatgroup keeps busy chats from starving the daemon on Linux. systemd
// puts everything the daemon starts into the daemon's own resource group, so
// the builds of twenty chats compete with it as equals and no limit can tell
// them apart. This package moves the chats into a group of their own, which has
// a memory limit: past it, Linux stops the largest process among the chats.
package chatgroup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/recurser/bossalib/kit/safego"
	"github.com/rs/zerolog"
)

const (
	daemonUnit = "bossd.service"
	chatsUnit  = "bossd-chats.scope"

	// interval is how long a chat that starts a new tmux server can stay in the
	// daemon's group. Every later chat is born in the server's group.
	interval = 15 * time.Second

	// reservedPercent of the computer's memory is kept from the chats, for the
	// daemon and the rest of the system.
	reservedPercent = 15

	createTimeout = 10 * time.Second
	createWait    = time.Second
)

// Config is what a Separator needs from its host.
type Config struct {
	// TotalMemory returns the computer's memory in bytes.
	TotalMemory func() (uint64, error)
	Logger      zerolog.Logger
}

// Separator moves chats out of the daemon's resource group.
type Separator struct {
	procDir     string
	cgroupDir   string
	daemonPID   int
	totalMemory func() (uint64, error)
	createScope func(ctx context.Context, seedPID int, slice string, memoryMax uint64) error
	logger      zerolog.Logger
	oomKills    uint64
	lastFailure string
}

// New returns a Separator for this process.
func New(cfg Config) *Separator {
	return &Separator{
		procDir:     "/proc",
		cgroupDir:   "/sys/fs/cgroup",
		daemonPID:   os.Getpid(),
		totalMemory: cfg.TotalMemory,
		createScope: createScope,
		logger:      cfg.Logger.With().Str("component", "chat-group").Logger(),
	}
}

// Run separates the chats now and then every interval, until ctx ends. The
// channel closes when it has stopped, which is at once unless the daemon runs as
// its systemd service.
func (s *Separator) Run(ctx context.Context) <-chan struct{} {
	group, ok := s.daemonGroup()
	if !ok {
		done := make(chan struct{})
		close(done)
		return done
	}
	return safego.Go(s.logger, func() {
		// The group outlives the daemon, so an earlier daemon has reported these.
		s.oomKills = oomKills(group)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			s.pass(ctx, group)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
}

func (s *Separator) pass(ctx context.Context, group string) {
	err := s.separate(ctx, group)
	if ctx.Err() != nil {
		return
	}
	failure := ""
	if err != nil {
		failure = err.Error()
	}
	// A computer that refuses once, such as one with an old systemd, refuses every time.
	if failure != "" && failure != s.lastFailure {
		s.logger.Warn().Err(err).Msg("could not move every chat out of the daemon's resource group")
	}
	s.lastFailure = failure
	s.reportKills(group)
}

// daemonGroup is the directory of the daemon's cgroup, when systemd runs the
// daemon as its own service. Without that there is no group to share.
func (s *Separator) daemonGroup() (string, bool) {
	data, err := os.ReadFile(filepath.Join(s.procDir, strconv.Itoa(s.daemonPID), "cgroup"))
	if err != nil {
		return "", false
	}
	path, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "0::")
	if !ok || filepath.Base(path) != daemonUnit {
		return "", false
	}
	return filepath.Join(s.cgroupDir, path), true
}

func chatsGroup(daemonGroup string) string {
	return filepath.Join(filepath.Dir(daemonGroup), chatsUnit)
}

func (s *Separator) separate(ctx context.Context, group string) error {
	strays, err := s.strays(group)
	if err != nil || len(strays) == 0 {
		return err
	}
	chats := chatsGroup(group)
	if _, err := os.Stat(chats); errors.Is(err, os.ErrNotExist) {
		if err := s.create(ctx, group, strays); err != nil {
			return err
		}
	}
	var failed error
	for _, pid := range strays {
		if err := attach(chats, pid); err != nil && !errors.Is(err, syscall.ESRCH) {
			failed = errors.Join(failed, fmt.Errorf("move process %d: %w", pid, err))
		}
	}
	return failed
}

// create makes the chats' group. systemd needs a process to put in it, and any
// one of them can exit first, so each is tried until one is still there.
func (s *Separator) create(ctx context.Context, group string, strays []int) error {
	total, err := s.totalMemory()
	if err != nil {
		return fmt.Errorf("read the computer's memory: %w", err)
	}
	limit := total - total/100*reservedPercent
	slice := filepath.Base(filepath.Dir(group))
	var failed error
	for _, pid := range strays {
		if !s.running(pid) {
			continue
		}
		if failed = s.createScope(ctx, pid, slice, limit); failed == nil {
			s.logger.Info().Uint64("memory_limit_bytes", limit).Msg("chats have their own resource group")
			return waitForDir(ctx, chatsGroup(group))
		}
		if s.running(pid) {
			return failed
		}
	}
	if failed == nil {
		failed = errors.New("every process to move has exited")
	}
	return failed
}

func (s *Separator) running(pid int) bool {
	_, err := s.parent(pid)
	return err == nil
}

// strays are the processes in the daemon's group that the daemon is not an
// ancestor of. A tmux server leaves the process that started it, so the server
// and every chat in it qualify, and the plugins and git commands the daemon is
// waiting for do not.
func (s *Separator) strays(group string) ([]int, error) {
	data, err := os.ReadFile(filepath.Join(group, "cgroup.procs"))
	if err != nil {
		return nil, fmt.Errorf("list the daemon's resource group: %w", err)
	}
	var strays []int
	for field := range strings.FieldsSeq(string(data)) {
		pid, err := strconv.Atoi(field)
		if err != nil {
			return nil, fmt.Errorf("list the daemon's resource group: %w", err)
		}
		if s.isStray(pid) {
			strays = append(strays, pid)
		}
	}
	return strays, nil
}

func (s *Separator) isStray(pid int) bool {
	for pid > 1 {
		if pid == s.daemonPID {
			return false
		}
		parent, err := s.parent(pid)
		if err != nil {
			// It, or an ancestor, exited meanwhile. The next pass sees who has it now.
			return false
		}
		pid = parent
	}
	return true
}

func (s *Separator) parent(pid int) (int, error) {
	data, err := os.ReadFile(filepath.Join(s.procDir, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, err
	}
	// The command name is in parentheses and may hold spaces and parentheses.
	stat := string(data)
	fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	if len(fields) < 2 {
		return 0, fmt.Errorf("read the parent of process %d: short stat", pid)
	}
	return strconv.Atoi(fields[1])
}

func (s *Separator) reportKills(group string) {
	kills := oomKills(group)
	if kills > s.oomKills {
		s.logger.Warn().Uint64("stopped", kills-s.oomKills).
			Msg("chats reached their memory limit; Linux stopped their largest processes")
	}
	s.oomKills = kills
}

// oomKills counts the processes Linux has stopped in the chats' group since the
// group was made, which is none when there is no group.
func oomKills(group string) uint64 {
	data, err := os.ReadFile(filepath.Join(chatsGroup(group), "memory.events"))
	if err != nil {
		return 0
	}
	for line := range strings.Lines(string(data)) {
		if count, ok := strings.CutPrefix(line, "oom_kill "); ok {
			kills, _ := strconv.ParseUint(strings.TrimSpace(count), 10, 64)
			return kills
		}
	}
	return 0
}

func attach(group string, pid int) error {
	file, err := os.OpenFile(filepath.Join(group, "cgroup.procs"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	_, err = file.WriteString(strconv.Itoa(pid) + "\n")
	return errors.Join(err, file.Close())
}

func waitForDir(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, createWait)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for %s: %w", chatsUnit, ctx.Err())
		case <-ticker.C:
		}
	}
}

// createScope asks systemd for the chats' group. OOMPolicy=continue matters
// most: by default systemd stops the whole group, every chat in it, as soon as
// Linux stops one process of it for memory. Delegate lets the daemon move
// further processes in without asking systemd again. CollectMode has systemd
// forget a group whose first process exited too early, which otherwise blocks
// the name. Scopes know OOMPolicy since systemd 253; an older one refuses the
// call, and must, because a limit without it would end every chat at once.
func createScope(ctx context.Context, seedPID int, slice string, memoryMax uint64) error {
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	// #nosec G204 -- fixed command; the arguments are a pid, a number and the name of the daemon's own slice; no shell
	// owner=@recurser review-by=2027-06-30 issue=BOS-28
	cmd := exec.CommandContext(ctx, "busctl", "--user", "call",
		"org.freedesktop.systemd1", "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager",
		"StartTransientUnit", "ssa(sv)a(sa(sv))", chatsUnit, "fail", "7",
		"PIDs", "au", "1", strconv.Itoa(seedPID),
		"Description", "s", "Bossanova chats",
		"Slice", "s", slice,
		"MemoryMax", "t", strconv.FormatUint(memoryMax, 10),
		"OOMPolicy", "s", "continue",
		"Delegate", "b", "true",
		"CollectMode", "s", "inactive-or-failed",
		"0")
	cmd.WaitDelay = time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("create %s: %w: %s", chatsUnit, err, strings.TrimSpace(string(out)))
	}
	return nil
}
