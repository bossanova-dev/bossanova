// Package agentsignin signs in to an agent's provider by running the provider's
// own program on this machine and passing its link and code on, so a person can
// sign in from any of the apps and never needs a terminal.
package agentsignin

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty/v2"
	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/safego"
)

// State is how far a sign-in has got.
type State int

// The states of a sign-in, in order. Done and Failed are final.
const (
	Starting State = iota
	Waiting
	Checking
	Done
	Failed
)

// Status is what an app shows of a sign-in.
type Status struct {
	ID       string
	Provider string
	State    State
	// Link is the page to open, and Code what it asks for or shows.
	Link, Code string
	// IsCodeWanted is set when the page ends by showing a code to pass back.
	IsCodeWanted bool
	Failure      string
	AccountID    string
}

// Refusal is an error whose words are meant for the person.
type Refusal struct{ words string }

func (r *Refusal) Error() string { return r.words }

// Refuse returns a Refusal that says words.
func Refuse(words string) error { return &Refusal{words: words} }

var errUnknownSignIn = Refuse("That sign-in has ended. Start it again.")

const (
	// timeout is how long a person has. Codex gives a code 15 minutes.
	timeout = 15 * time.Minute
	// keepFor is how long the outcome of a sign-in can be read.
	keepFor = time.Hour
	// maxOutput bounds what is kept of a program's output.
	maxOutput = 256 << 10
	// A pasted code and the Enter after it must not arrive together, or a
	// program that takes a paste as one piece reads the Enter as part of it.
	pasteDelay = 300 * time.Millisecond
	waitDelay  = 5 * time.Second
	// Storing an account also tries it, which can start the agent.
	storeTimeout = 5 * time.Minute
)

// Store keeps the credential a sign-in got, as accountID's when that is set,
// and returns the account's id.
type Store func(ctx context.Context, provider, accountID string, credential []byte) (string, error)

// Manager runs sign-ins, one at a time for each provider.
type Manager struct {
	lookPath func(string) (string, error)
	store    Store
	logger   zerolog.Logger

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu   sync.Mutex
	runs map[string]*run

	// changed, set by tests, hears that a sign-in entered another state.
	changed chan struct{}
}

type run struct {
	flow      flow
	accountID string // to sign in to again
	cancel    context.CancelFunc
	startedAt time.Time

	changed chan struct{}

	mu       sync.Mutex
	status   Status
	terminal io.Writer // set while the program can read a code
}

// NewManager returns a Manager that finds programs with lookPath and hands
// credentials to store.
func NewManager(lookPath func(string) (string, error), store Store, logger zerolog.Logger) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{lookPath: lookPath, store: store, logger: logger, ctx: ctx, cancel: cancel, runs: map[string]*run{}}
}

// Close ends every sign-in and waits for its program to go. A nil Manager has none.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.cancel()
	m.wg.Wait()
}

// Start begins a sign-in to provider. It ends one to the same provider that
// has not finished, whose link the person no longer has in front of them.
func (m *Manager) Start(provider, accountID string) (Status, error) {
	f, ok := flows[provider]
	if !ok {
		return Status{}, Refuse("Bossanova can’t sign in to that agent for you.")
	}
	bin, err := m.lookPath(f.bin)
	if err != nil {
		return Status{}, Refuse(f.name + " isn’t installed on this computer yet. Install it there, then sign in.")
	}

	ctx, cancel := context.WithTimeout(m.ctx, timeout)
	r := &run{flow: f, accountID: accountID, cancel: cancel, startedAt: time.Now(), changed: m.changed}
	r.status = Status{ID: rand.Text(), Provider: provider, IsCodeWanted: f.wantsCode}
	m.mu.Lock()
	for id, old := range m.runs {
		if old.status.Provider == provider {
			old.cancel()
		}
		if time.Since(old.startedAt) > keepFor {
			delete(m.runs, id)
		}
	}
	m.runs[r.status.ID] = r
	m.wg.Add(1)
	m.mu.Unlock()

	safego.Go(m.logger, func() {
		defer m.wg.Done()
		defer cancel()
		m.finish(ctx, r, m.signIn(ctx, r, bin))
	})
	return r.snapshot(), nil
}

// Get returns where a sign-in has got to.
func (m *Manager) Get(id string) (Status, error) {
	r, err := m.find(id)
	if err != nil {
		return Status{}, err
	}
	return r.snapshot(), nil
}

// Submit passes on the code the provider's page showed.
func (m *Manager) Submit(id, code string) (Status, error) {
	r, err := m.find(id)
	if err != nil {
		return Status{}, err
	}
	code = strings.TrimSpace(code)
	// The program reads a terminal, where a control character is a key press.
	if code == "" || strings.ContainsFunc(code, func(c rune) bool { return c < ' ' || c == 0x7f }) || r.flow.isCode != nil && !r.flow.isCode(code) {
		return Status{}, Refuse("That isn’t the code from the page. Copy it again and paste all of it.")
	}
	r.mu.Lock()
	terminal := r.terminal
	if r.status.State != Waiting || terminal == nil {
		defer r.mu.Unlock()
		return r.status, nil
	}
	r.terminal = nil
	r.enter(Checking)
	r.mu.Unlock()

	_, err = io.WriteString(terminal, code)
	if err == nil {
		time.Sleep(pasteDelay)
		_, err = io.WriteString(terminal, "\r")
	}
	if err != nil {
		m.logger.Warn().Err(err).Str("provider", r.status.Provider).Msg("a sign-in code could not be passed on")
	}
	return r.snapshot(), nil
}

// Cancel ends a sign-in. One that is not known has ended already.
func (m *Manager) Cancel(id string) {
	if r, err := m.find(id); err == nil {
		r.cancel()
	}
}

func (m *Manager) find(id string) (*run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.runs[id]; ok {
		return r, nil
	}
	return nil, errUnknownSignIn
}

func (r *run) snapshot() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

func (r *run) setState(s State) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.enter(s)
}

// enter moves to a state; r.mu is held.
func (r *run) enter(s State) {
	r.status.State = s
	select {
	case r.changed <- struct{}{}:
	default:
	}
}

// signIn runs the program to its end and stores what it got.
func (m *Manager) signIn(ctx context.Context, r *run, bin string) error {
	home, err := os.MkdirTemp("", "bossd-sign-in-*") // MkdirTemp makes it private
	if err != nil {
		return fmt.Errorf("make a private folder: %w", err)
	}
	defer func() {
		if err := os.RemoveAll(home); err != nil {
			m.logger.Warn().Err(err).Str("path", home).Msg("a sign-in's private folder, which can hold a credential, could not be removed")
		}
	}()

	credential, err := r.drive(ctx, bin, home)
	if err != nil {
		return err
	}
	r.setState(Checking)
	if r.flow.after != nil {
		if err := r.flow.after(ctx, bin); err != nil {
			m.logger.Warn().Err(err).Str("provider", r.status.Provider).Msg("the step after a sign-in failed")
		}
	}
	if r.flow.credential == nil {
		return nil
	}
	// The person has approved it, so stopping now would only lose the account.
	storeCtx, cancel := context.WithTimeout(m.ctx, storeTimeout)
	defer cancel()
	id, err := m.store(storeCtx, r.status.Provider, r.accountID, credential)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.status.AccountID = id
	r.mu.Unlock()
	return nil
}

func (m *Manager) finish(ctx context.Context, r *run, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.terminal = nil
	// Neither is of use now, and a link that still showed would invite a click.
	r.status.Link, r.status.Code = "", ""
	if err == nil {
		r.enter(Done)
		return
	}
	defer r.enter(Failed)
	var refusal *Refusal
	switch {
	case errors.As(err, &refusal):
		r.status.Failure = refusal.words
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		r.status.Failure = "The sign-in wasn’t finished in time. Start it again."
	case ctx.Err() != nil:
		r.status.Failure = "The sign-in was stopped."
	default:
		m.logger.Warn().Err(err).Str("provider", r.status.Provider).Msg("a sign-in failed")
		r.status.Failure = r.flow.name + " didn’t finish the sign-in. Start it again."
	}
}

// drive runs the program, shows the person its link, and returns what it got.
func (r *run) drive(ctx context.Context, bin, home string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, r.flow.args(ctx, bin)...) // #nosec G204 -- the provider's own program, with fixed arguments
	cmd.Env = append(append(os.Environ(), "TERM=xterm-256color"), r.flow.env(home)...)
	cmd.Dir = home
	// The whole group, because a program can leave its work to a child.
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	output, closeOutput, err := r.start(cmd)
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", r.flow.bin, err)
	}
	defer closeOutput()

	var text strings.Builder
	chunk := make([]byte, 32<<10)
	for {
		n, readErr := output.Read(chunk)
		if text.Len() < maxOutput {
			text.Write(chunk[:n])
		}
		if n > 0 {
			credential, words := r.follow(home, text.String())
			if credential != nil || words != "" {
				_ = cmd.Cancel()
				_ = cmd.Wait()
				if words != "" {
					return nil, Refuse(words)
				}
				return credential, nil
			}
		}
		if readErr != nil { // the program has closed its output
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		// What it printed can hold a credential, so it is not in the error.
		return nil, fmt.Errorf("%s: %w", r.flow.bin, err)
	}
	if r.flow.credential == nil {
		return nil, nil
	}
	credential, err := r.flow.credential(home, text.String(), true)
	if err == nil && credential == nil {
		err = errors.New("the program ended without a credential")
	}
	return credential, err
}

// follow reads the output so far. It returns a credential, or words for the
// person, once either is there.
func (r *run) follow(home, text string) (credential []byte, words string) {
	if r.flow.failure != nil {
		if words := r.flow.failure(text); words != "" {
			return nil, words
		}
	}
	if r.flow.credential != nil {
		if credential, err := r.flow.credential(home, text, false); err == nil && credential != nil {
			return credential, ""
		}
	}
	if p, ok := r.flow.prompt(text); ok {
		r.mu.Lock()
		if r.status.State == Starting {
			r.status.Link, r.status.Code = p.link, p.code
			r.enter(Waiting)
		}
		r.mu.Unlock()
	}
	return nil, ""
}

// start runs cmd with its output in one stream. A program that asks for a code
// gets a terminal, so wide that no link or token is broken over two lines.
func (r *run) start(cmd *exec.Cmd) (io.Reader, func(), error) {
	cmd.WaitDelay = waitDelay
	if r.flow.wantsCode {
		terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 50, Cols: 1000})
		if err != nil {
			return nil, nil, err
		}
		r.mu.Lock()
		r.terminal = terminal
		r.mu.Unlock()
		return terminal, func() { _ = terminal.Close() }, nil
	}
	output, input, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	cmd.Stdout, cmd.Stderr = input, input
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	_ = input.Close()
	if err != nil {
		_ = output.Close()
		return nil, nil, err
	}
	return output, func() { _ = output.Close() }, nil
}
