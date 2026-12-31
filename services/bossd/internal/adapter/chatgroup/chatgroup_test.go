package chatgroup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

const (
	daemon     = 100
	managerPID = 50
	gib        = 1 << 30
)

// host is a pretend Linux computer: a /proc and a cgroup tree in a directory.
type host struct {
	t         *testing.T
	separator *Separator
	group     string
	created   []uint64
}

func newHost(t *testing.T) *host {
	t.Helper()
	dir := t.TempDir()
	h := &host{t: t, group: filepath.Join(dir, "cgroup/user.slice/app.slice/bossd.service")}
	h.separator = &Separator{
		procDir:     filepath.Join(dir, "proc"),
		cgroupDir:   filepath.Join(dir, "cgroup"),
		daemonPID:   daemon,
		totalMemory: func() (uint64, error) { return 100 * gib, nil },
		logger:      zerolog.Nop(),
	}
	h.separator.createScope = func(_ context.Context, seedPID int, slice string, memoryMax uint64) error {
		if slice != "app.slice" {
			t.Errorf("slice = %q, want the daemon's own", slice)
		}
		h.created = append(h.created, memoryMax)
		h.write(filepath.Join(chatsGroup(h.group), "cgroup.procs"), strconv.Itoa(seedPID)+"\n")
		return nil
	}
	h.process(managerPID, "systemd", 1)
	h.process(daemon, "bossd", managerPID)
	h.write(filepath.Join(h.separator.procDir, "100/cgroup"), "0::/user.slice/app.slice/bossd.service\n")
	return h
}

func (h *host) write(path, content string) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *host) process(pid int, name string, parent int) {
	h.write(filepath.Join(h.separator.procDir, strconv.Itoa(pid), "stat"), fmt.Sprintf("%d (%s) S %d 1 1", pid, name, parent))
}

func (h *host) daemonGroupHolds(pids ...int) {
	h.write(filepath.Join(h.group, "cgroup.procs"), lines(pids))
}

func (h *host) chats() []string {
	data, err := os.ReadFile(filepath.Join(chatsGroup(h.group), "cgroup.procs"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		h.t.Fatal(err)
	}
	pids := strings.Fields(string(data))
	slices.Sort(pids)
	return slices.Compact(pids)
}

func lines(pids []int) string {
	var b strings.Builder
	for _, pid := range pids {
		fmt.Fprintln(&b, pid)
	}
	return b.String()
}

func TestChatsLeaveTheDaemonsGroupAndItsOwnWorkStays(t *testing.T) {
	h := newHost(t)
	h.process(110, "bossd-plugin (x) 1 1", daemon)
	h.process(111, "git", 110)
	h.process(200, "tmux: server", managerPID)
	h.process(201, "claude", 200)
	h.process(202, "compile", 201)
	h.process(300, "postgres", managerPID)
	h.daemonGroupHolds(daemon, 110, 111, 200, 201, 202, 300)

	if err := h.separator.separate(t.Context(), h.group); err != nil {
		t.Fatal(err)
	}
	if got, want := h.chats(), []string{"200", "201", "202", "300"}; !slices.Equal(got, want) {
		t.Errorf("chats' group holds %v, want %v", got, want)
	}
	if want := []uint64{85 * gib}; !slices.Equal(h.created, want) {
		t.Errorf("created with memory limits %v, want %v", h.created, want)
	}

	h.process(203, "tmux: server", managerPID)
	h.daemonGroupHolds(daemon, 110, 203)
	if err := h.separator.separate(t.Context(), h.group); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(h.chats(), "203") || len(h.created) != 1 {
		t.Errorf("chats = %v after %d creations, want a later chat to join the same group", h.chats(), len(h.created))
	}
}

func TestAProcessThatExitsMeanwhileIsPassedOver(t *testing.T) {
	h := newHost(t)
	h.process(200, "sh", managerPID)
	h.process(201, "tmux: server", managerPID)
	h.daemonGroupHolds(daemon, 199, 200, 201)
	create := h.separator.createScope
	h.separator.createScope = func(ctx context.Context, pid int, slice string, memoryMax uint64) error {
		if pid == 200 {
			_ = os.RemoveAll(filepath.Join(h.separator.procDir, "200"))
			return errors.New("no such process")
		}
		return create(ctx, pid, slice, memoryMax)
	}
	if err := h.separator.separate(t.Context(), h.group); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(h.chats(), "201") {
		t.Errorf("chats = %v, want the tmux server moved", h.chats())
	}
}

func TestARefusalFromSystemdIsReportedOnceUntilItChanges(t *testing.T) {
	h := newHost(t)
	var log bytes.Buffer
	h.separator.logger = zerolog.New(&log)
	h.process(200, "tmux: server", managerPID)
	h.daemonGroupHolds(daemon, 200)
	works := h.separator.createScope
	refuse := func(reason string) {
		h.separator.createScope = func(context.Context, int, string, uint64) error { return errors.New(reason) }
	}
	expect := func(when string, want int) {
		t.Helper()
		h.separator.pass(t.Context(), h.group)
		if got := strings.Count(log.String(), "\n"); got != want {
			t.Errorf("%s: %d warnings so far, want %d:\n%s", when, got, want, log.String())
		}
	}
	refuse("unknown property")
	expect("first refusal", 1)
	expect("same refusal", 1)
	refuse("access denied")
	expect("another refusal", 2)

	h.separator.createScope = works
	h.separator.logger = zerolog.Nop()
	h.separator.pass(t.Context(), h.group)
	if !slices.Contains(h.chats(), "200") {
		t.Errorf("chats = %v, want the tmux server moved once systemd agrees", h.chats())
	}
}

func TestOnlyNewKillsAreReported(t *testing.T) {
	h := newHost(t)
	var log bytes.Buffer
	h.separator.logger = zerolog.New(&log)
	kills := func(n int) {
		h.write(filepath.Join(chatsGroup(h.group), "memory.events"), fmt.Sprintf("max 9\noom 4\noom_kill %d\noom_group_kill 0\n", n))
	}
	h.daemonGroupHolds(daemon)
	kills(3)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	<-h.separator.Run(ctx)
	h.separator.pass(t.Context(), h.group)
	if log.Len() != 0 {
		t.Errorf("reported kills from before this daemon: %s", log.String())
	}
	kills(5)
	h.separator.pass(t.Context(), h.group)
	h.separator.pass(t.Context(), h.group)
	if strings.Count(log.String(), "\n") != 1 || !strings.Contains(log.String(), `"stopped":2`) {
		t.Errorf("log = %s, want one report of the 2 new kills", log.String())
	}
}

func TestADaemonOutsideItsServiceIsLeftAlone(t *testing.T) {
	for name, group := range map[string]string{
		"terminal":     "0::/user.slice/session-4.scope\n",
		"old cgroups":  "4:memory:/bossd.service\n",
		"no cgroups":   "",
		"other daemon": "0::/user.slice/app.slice/bossd-dev.service\n",
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.write(filepath.Join(h.separator.procDir, "100/cgroup"), group)
			h.process(200, "tmux: server", managerPID)
			h.daemonGroupHolds(daemon, 200)
			<-h.separator.Run(t.Context())
			if len(h.created) != 0 {
				t.Error("made a group for chats of a daemon that systemd does not run")
			}
		})
	}
}
