package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/recurser/bossd-plugin-acp/internal/signin"
	"github.com/recurser/bossd-plugin-acp/internal/state"
)

const (
	optionDone     = "Done"
	optionContinue = "Continue"
	optionTerminal = "Use the terminal"

	// signInWait is how long a program has to act on an answer before the
	// question comes back.
	signInWait = 5 * time.Second
	// shownLines is how much of a screen a question repeats.
	shownLines = 6
)

// signIn asks how to sign in until one way works. A program that signed in
// leaves the agent restarted, with no session open.
func (s *Session) signIn(ctx context.Context, problem string) error {
	if len(s.methods) == 0 {
		return fmt.Errorf("%s is signed out, and offers no way to sign in from here", s.opts.Agent.Title())
	}
	q := state.Question{Kind: state.KindQuestion, Title: "Sign in"}
	for _, m := range s.methods {
		name, about := methodWords(m)
		// What an agent says about its program is how to run it by hand.
		if about != "" && s.signInProgram(m) == nil {
			name += ": " + about
		}
		q.Options = append(q.Options, name)
	}
	for {
		q.Text = strings.TrimSpace(problem + " " + s.opts.Agent.Title() + " is signed out. How do you want to sign in?")
		a, err := s.ask(ctx, q)
		if err != nil {
			return s.stillSignedOut()
		}
		err = s.authenticate(ctx, s.methods[a.Options[0]])
		switch {
		case err == nil:
			return nil
		case errors.Is(err, errNoAnswer):
			return s.stillSignedOut()
		}
		problem = "That did not work: " + strings.TrimRight(errorText(err), ".") + "."
	}
}

func (s *Session) stillSignedOut() error {
	return errors.New(s.opts.Agent.Title() + " is signed out.")
}

func methodWords(m acp.AuthMethod) (name, about string) {
	if m.Terminal != nil {
		return m.Terminal.Name, value(m.Terminal.Description)
	}
	return m.Agent.Name, value(m.Agent.Description)
}

func value(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

func (s *Session) authenticate(ctx context.Context, m acp.AuthMethod) error {
	program := s.signInProgram(m)
	if program == nil {
		_, err := s.conn.Authenticate(ctx, acp.AuthenticateRequest{MethodId: m.Agent.Id})
		return err
	}
	if err := s.runSignIn(ctx, program); err != nil {
		return err
	}
	return s.restart(ctx)
}

// restart starts the agent again, which reads what its sign-in program saved.
func (s *Session) restart(ctx context.Context) error {
	s.end()
	s.stderr, s.exited, s.isOpen = &tail{}, make(chan struct{}), false
	if s.isUnused {
		// There is nothing in it to return to.
		meta := s.opts.Chat.Meta()
		meta.AgentSessionID = ""
		if err := s.opts.Chat.SaveMeta(meta); err != nil {
			return err
		}
	}
	if err := s.launch(); err != nil {
		return err
	}
	return s.initialize(ctx)
}

// signInProgram makes the command that signs in, or returns nil when the agent
// does it over the protocol.
func (s *Session) signInProgram(m acp.AuthMethod) func(context.Context) *exec.Cmd {
	a := s.opts.Agent
	command, args := a.Command, slices.Clone(a.Args)
	var env map[string]string
	switch {
	case m.Terminal != nil:
		args, env = append(args, m.Terminal.Args...), m.Terminal.Env
	case m.Agent != nil && m.Agent.Meta[terminalAuthKey] != nil:
		// The form from before the protocol had one. It names a whole command,
		// which is not always installed under that name.
		var old struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		}
		if json.Unmarshal(m.Agent.Meta[terminalAuthKey], &old) != nil || len(old.Args) == 0 {
			return nil
		}
		env = old.Env
		if path, err := exec.LookPath(old.Command); err == nil {
			command, args = path, old.Args
		} else {
			args = append(packageArgs(a), old.Args...)
		}
	default:
		return nil
	}
	base := slices.Clone(s.cmd.Env)
	for _, k := range slices.Sorted(maps.Keys(env)) {
		if !unsafeEnv.MatchString(k) {
			base = append(base, k+"="+env[k])
		}
	}
	return func(ctx context.Context) *exec.Cmd {
		// #nosec G204 -- the agent's own sign-in command, run with the agent's binary
		cmd := exec.CommandContext(ctx, command, args...)
		// npx passes on a request to stop, but not a kill.
		cmd.Cancel, cmd.WaitDelay = func() error { return cmd.Process.Signal(syscall.SIGTERM) }, stopTimeout
		cmd.Dir, cmd.Env = s.opts.WorkDir, base
		return cmd
	}
}

const terminalAuthKey = "terminal-auth"

// unsafeEnv are the variables that could make a sign-in run something else.
var unsafeEnv = regexp.MustCompile(`(?i)^(PATH|LD_.*|DYLD_.*|NODE_OPTIONS|PYTHON(PATH|HOME|STARTUP)|BASH_ENV|ENV|(HTTPS?|ALL|NO)_PROXY|SSL_CERT_(FILE|DIR)|NODE_EXTRA_CA_CERTS)$`)

// packageArgs are the arguments before the agent's own, when npx runs it.
func packageArgs(a state.Agent) []string {
	if filepath.Base(a.Command) != "npx" {
		return nil
	}
	i := slices.IndexFunc(a.Args, func(arg string) bool { return !strings.HasPrefix(arg, "-") })
	return slices.Clone(a.Args[:i+1])
}

// runSignIn runs the program out of sight and asks for what its screen asks,
// so a person can sign in from any app.
func (s *Session) runSignIn(ctx context.Context, program func(context.Context) *exec.Cmd) error {
	if s.opts.Policy.NobodyWatches {
		return errNoAnswer
	}
	cmd := program(ctx)
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	p, err := signin.Start(cmd)
	if err != nil {
		return err
	}
	defer p.Close()
	problem := ""
	for view := p.Settled(ctx.Done()); ; {
		if isDone(p.Done()) {
			return p.Err()
		}
		a, next, err := s.askSignIn(ctx, p, view, problem)
		if err != nil {
			return err
		}
		if a == nil {
			view, problem = next, ""
			continue
		}
		if a.option == optionTerminal {
			p.Close()
			return s.opts.Host.Run(ctx, program(ctx))
		}
		problem = a.give(p, view)
		view = p.Changed(ctx.Done(), view, signInWait)
	}
}

func isDone(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// signInAnswer is what the person chose or typed.
type signInAnswer struct{ option, text string }

// give passes the answer to the program and returns what was wrong with it.
func (a signInAnswer) give(p *signin.Program, view signin.View) string {
	switch {
	case a.text != "":
		isAddress, err := view.Return(a.text)
		if err != nil {
			return "That did not work: " + err.Error() + "."
		}
		if !isAddress {
			p.Type(a.text)
		}
	case slices.Contains(view.Options, a.option):
		if !p.Choose(a.option) {
			return "That option could not be chosen."
		}
	case a.option == optionContinue:
		p.Enter()
	}
	return ""
}

// askSignIn asks for what view shows. When the screen moves on by itself it
// returns the new view instead of an answer.
func (s *Session) askSignIn(ctx context.Context, p *signin.Program, view signin.View, problem string) (*signInAnswer, signin.View, error) {
	q := signInQuestion(s.opts.Agent.Title(), view, problem)
	asking, withdraw := context.WithCancel(ctx)
	defer withdraw()
	moved := make(chan signin.View, 1)
	go func() {
		next := p.Changed(asking.Done(), view, 0)
		if asking.Err() == nil {
			moved <- next
			withdraw()
		}
	}()
	// The answer can be a key, so it stays out of the transcript.
	a, err := s.put(asking, q)
	select {
	case next := <-moved:
		return nil, next, nil
	default:
	}
	if err != nil {
		return nil, view, err
	}
	answer := signInAnswer{text: strings.TrimSpace(a.Text)}
	if len(a.Options) > 0 {
		answer.option = q.Options[a.Options[0]]
	}
	return &answer, view, nil
}

func signInQuestion(agent string, view signin.View, problem string) state.Question {
	q := state.Question{Kind: state.KindQuestion, Title: "Sign in to " + agent, HasFreeText: true}
	var text []string
	add := func(words string) {
		if words != "" {
			text = append(text, words)
		}
	}
	add(problem)
	asks, holds := view.Field()
	switch {
	case asks != "":
		add(asks)
		if holds != "" {
			add("It now shows “" + holds + "”.")
		}
		q.Options = []string{optionContinue}
	case len(view.Options) > 0:
		add(view.Heading())
		q.Options = slices.Clone(view.Options)
	case view.Link != "":
		add("[Open the page](" + strings.NewReplacer("(", "%28", ")", "%29").Replace(view.Link) + ") and sign in.")
		if view.Code != "" {
			add("If it asks for a code, use " + view.Code + ".")
		}
		if view.ReturnsHere() {
			add("If it ends on an address that does not open, paste that address here.")
		} else {
			add(firstNonEmpty(view.Prompt(), "If it gives you a code or a key, paste it here."))
		}
		q.Options = []string{optionDone}
	default:
		add(view.Words(shownLines))
		q.Options = []string{optionContinue}
	}
	q.Text = firstNonEmpty(strings.Join(text, " "), "The sign-in is waiting.")
	q.Options = append(q.Options, optionTerminal)
	return q
}
