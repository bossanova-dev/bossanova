// Package client runs one chat with an agent over the Agent Client Protocol.
package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

const (
	// startTimeout covers an agent that npx downloads first.
	startTimeout = 3 * time.Minute
	stopTimeout  = 3 * time.Second
	// clientName is how the client introduces itself to agents.
	clientName = "bossanova"
)

// Host shows a chat to a person and carries their answers back.
type Host interface {
	// Show is called with each thing that happens, in order.
	Show(state.Record)
	// Ask shows a question until it is answered or ctx ends. code names it.
	Ask(ctx context.Context, code string, q state.Question) (state.Answer, error)
	// Run hands the terminal to cmd, for an agent that signs in that way.
	Run(cmd *exec.Cmd) error
}

// Options describe the chat to run.
type Options struct {
	Dir     state.Dir
	Chat    state.Chat
	Agent   state.Agent
	WorkDir string
	// SystemPrompt is the context Boss gives the agent.
	SystemPrompt string
	Model        string
	Effort       string
	Mode         string
	Policy       Policy
	Host         Host
}

// Session is a running agent with one session open.
type Session struct {
	opts Options
	conn *acp.ClientSideConnection
	cmd  *exec.Cmd
	log  *recorder
	// stop ends the agent's process.
	stop   context.CancelFunc
	stdin  io.Closer
	stderr *tail
	exited chan struct{}
	exit   error

	capabilities acp.AgentCapabilities
	methods      []acp.AuthMethod
	id           acp.SessionId
	// preamble is the context an agent with no system prompt setting is given
	// ahead of the first message.
	preamble string

	asking chan struct{}
	forms  *formOrders

	mu        sync.Mutex
	isLoading bool
	calls     map[acp.ToolCallId]*toolCall
	asks      context.Context
	stopAsks  context.CancelFunc
	links     map[acp.ElicitationId]context.CancelFunc
}

// Start launches the agent and opens the chat's session: the one it had, or a
// new one. It signs in first when the agent asks for that.
func Start(ctx context.Context, opts Options) (*Session, error) {
	transcript, err := opts.Chat.OpenTranscript()
	if err != nil {
		return nil, err
	}
	s := newSession(opts, transcript)
	if err := s.launch(); err != nil {
		return nil, errors.Join(err, s.log.close())
	}
	if err := s.open(ctx); err != nil {
		return nil, errors.Join(s.explain(err), s.Close())
	}
	return s, nil
}

func newSession(opts Options, transcript *state.Transcript) *Session {
	s := &Session{
		opts:   opts,
		log:    &recorder{transcript: transcript, show: opts.Host.Show},
		stderr: &tail{},
		exited: make(chan struct{}),
		asking: make(chan struct{}, 1),
		forms:  &formOrders{},
		calls:  map[acp.ToolCallId]*toolCall{},
		links:  map[acp.ElicitationId]context.CancelFunc{},
	}
	s.asks, s.stopAsks = context.WithCancel(context.Background())
	return s
}

func (s *Session) launch() error {
	a := s.opts.Agent
	ctx, stop := context.WithCancel(context.Background())
	s.stop = stop
	// #nosec G204 -- the command is the agent the operator added
	s.cmd = exec.CommandContext(ctx, a.Command, a.Args...)
	s.cmd.Dir = s.opts.WorkDir
	s.cmd.Env = os.Environ()
	for k, v := range a.Env {
		s.cmd.Env = append(s.cmd.Env, k+"="+v)
	}
	s.cmd.Stderr = s.stderr
	s.cmd.WaitDelay = stopTimeout
	stdin, err := s.cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := s.cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := s.cmd.Start(); err != nil {
		stop()
		return fmt.Errorf("%s could not start: %w", a.Title(), err)
	}
	s.stdin = stdin
	s.conn = acp.NewClientSideConnection(handler{s}, stdin, &messageReader{from: stdout, forms: s.forms})
	// Its default writes to stderr, which is the chat's screen.
	s.conn.SetLogger(slog.New(slog.DiscardHandler))
	go func() {
		<-s.conn.Done()
		s.exit = s.cmd.Wait()
		close(s.exited)
	}()
	return nil
}

func (s *Session) open(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	if err := s.initialize(ctx); err != nil {
		return err
	}
	err := s.openSession(ctx)
	if !isAuthRequired(err) {
		return err
	}
	// Signing in waits on a person, not on the clock.
	if err := s.signIn(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	ctx, again := context.WithTimeout(context.WithoutCancel(ctx), startTimeout)
	defer again()
	return s.openSession(ctx)
}

func (s *Session) initialize(ctx context.Context) error {
	init, err := s.conn.Initialize(ctx, acp.InitializeRequest{
		ProtocolVersion: acp.ProtocolVersionNumber,
		ClientInfo:      &acp.Implementation{Name: clientName, Title: acp.Ptr("Bossanova"), Version: "1"},
		// Agents read files and run commands themselves, so the client offers
		// neither: they would do nothing the agent cannot already do.
		ClientCapabilities: acp.ClientCapabilities{
			Auth:    acp.AuthCapabilities{Terminal: true},
			Session: &acp.ClientSessionCapabilities{Notices: &acp.NoticeCapabilities{}},
			Elicitation: &acp.ElicitationCapabilities{
				Form: &acp.ElicitationFormCapabilities{},
				Url:  &acp.ElicitationUrlCapabilities{},
			},
		},
	})
	if err != nil {
		return err
	}
	s.capabilities, s.methods = init.AgentCapabilities, init.AuthMethods
	return nil
}

// openSession returns to the chat's session, or starts one when there is none
// or the agent no longer has it.
func (s *Session) openSession(ctx context.Context) error {
	meta := s.opts.Chat.Meta()
	if meta.AgentSessionID != "" {
		err := s.reopen(ctx, acp.SessionId(meta.AgentSessionID))
		if err == nil || isAuthRequired(err) || ctx.Err() != nil {
			return err
		}
		s.notice(s.opts.Agent.Title() + " could not return to this chat's earlier session, so it starts without its memory of it.")
	}
	req := acp.NewSessionRequest{Cwd: s.opts.WorkDir, McpServers: []acp.McpServer{}}
	if s.opts.SystemPrompt != "" {
		if s.capabilities.SessionCapabilities.SystemPrompt != nil {
			req.SystemPrompt = &acp.SystemPrompt{Mode: acp.SystemPromptModeAppend, Content: []acp.ContentBlock{acp.TextBlock(s.opts.SystemPrompt)}}
		} else {
			s.preamble = s.opts.SystemPrompt
		}
	}
	resp, err := s.conn.NewSession(ctx, req)
	if err != nil {
		return err
	}
	s.id = resp.SessionId
	meta.AgentSessionID, meta.WorkDir = string(s.id), s.opts.WorkDir
	if err := s.opts.Chat.SaveMeta(meta); err != nil {
		return fmt.Errorf("save chat: %w", err)
	}
	s.settle(ctx, resp.ConfigOptions, resp.Modes)
	return nil
}

// reopen returns to an earlier session. The transcript already holds what was
// said, so what the agent replays while loading is dropped.
func (s *Session) reopen(ctx context.Context, id acp.SessionId) error {
	s.id = id
	if s.capabilities.SessionCapabilities.Resume != nil {
		resp, err := s.conn.ResumeSession(ctx, acp.ResumeSessionRequest{SessionId: id, Cwd: s.opts.WorkDir, McpServers: []acp.McpServer{}})
		if err == nil {
			s.settle(ctx, resp.ConfigOptions, resp.Modes)
		}
		return err
	}
	if !s.capabilities.LoadSession {
		return errors.New("the agent cannot return to a session")
	}
	s.setLoading(true)
	defer s.setLoading(false)
	resp, err := s.conn.LoadSession(ctx, acp.LoadSessionRequest{SessionId: id, Cwd: s.opts.WorkDir, McpServers: []acp.McpServer{}})
	if err == nil {
		s.settle(ctx, resp.ConfigOptions, resp.Modes)
	}
	return err
}

func (s *Session) setLoading(v bool) {
	s.mu.Lock()
	s.isLoading = v
	s.mu.Unlock()
}

// settle remembers what the agent offers, for the model picker, and applies
// what the chat asked for.
func (s *Session) settle(ctx context.Context, options []acp.SessionConfigOption, modes *acp.SessionModeState) {
	if o := offered(options); len(o.Models) > 0 {
		_ = s.opts.Dir.SaveOptions(o)
	}
	s.choose(ctx, options, modes)
}

// signIn asks how to sign in until one way works.
func (s *Session) signIn(ctx context.Context) error {
	if len(s.methods) == 0 {
		return fmt.Errorf("%s is signed out, and offers no way to sign in from here", s.opts.Agent.Title())
	}
	q := state.Question{Kind: state.KindQuestion, Title: "Sign in"}
	for _, m := range s.methods {
		name, about := methodWords(m)
		if about != "" {
			name += ": " + about
		}
		q.Options = append(q.Options, name)
	}
	problem := ""
	for {
		q.Text = strings.TrimSpace(problem + " " + s.opts.Agent.Title() + " is signed out. How do you want to sign in?")
		a, err := s.ask(ctx, q)
		if err != nil {
			return err
		}
		if err := s.authenticate(ctx, s.methods[a.Options[0]]); err != nil {
			problem = "That did not work: " + strings.TrimRight(errorText(err), ".") + "."
			continue
		}
		return nil
	}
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
	if m.Terminal == nil {
		_, err := s.conn.Authenticate(ctx, acp.AuthenticateRequest{MethodId: m.Agent.Id})
		return err
	}
	// #nosec G204 -- the agent's own sign-in command, run with the agent's binary
	cmd := exec.CommandContext(ctx, s.opts.Agent.Command, append(slices.Clone(s.opts.Agent.Args), m.Terminal.Args...)...)
	cmd.Dir, cmd.Env = s.opts.WorkDir, slices.Clone(s.cmd.Env)
	for k, v := range m.Terminal.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	return s.opts.Host.Run(cmd)
}

// Prompt sends one message and waits for the turn it starts to end.
func (s *Session) Prompt(ctx context.Context, text string) state.TurnEnd {
	s.log.add(state.Record{Kind: state.RecordUser, Text: text})
	end := s.turn(ctx, text)
	s.log.add(state.Record{Kind: state.RecordTurnEnd, End: &end})
	return end
}

func (s *Session) turn(ctx context.Context, text string) state.TurnEnd {
	var blocks []acp.ContentBlock
	if s.preamble != "" {
		blocks = append(blocks, acp.TextBlock(s.preamble))
	}
	blocks = append(blocks, acp.TextBlock(text))
	resp, err := s.conn.Prompt(ctx, acp.PromptRequest{SessionId: s.id, Prompt: blocks})
	if isAuthRequired(err) {
		if err = s.signIn(ctx); err == nil {
			resp, err = s.conn.Prompt(ctx, acp.PromptRequest{SessionId: s.id, Prompt: blocks})
		}
	}
	if err != nil {
		return turnError(s.explain(err), time.Now())
	}
	s.preamble = ""
	end := state.TurnEnd{StopReason: string(resp.StopReason)}
	if resp.Usage != nil {
		end.HasUsage, end.OutputTokens = true, resp.Usage.OutputTokens
		if resp.Usage.ThoughtTokens != nil {
			end.ReasoningTokens = *resp.Usage.ThoughtTokens
		}
	}
	return end
}

// Cancel stops the running turn and withdraws whatever it asks.
func (s *Session) Cancel(ctx context.Context) {
	s.mu.Lock()
	s.stopAsks()
	s.asks, s.stopAsks = context.WithCancel(context.Background())
	s.mu.Unlock()
	if s.id != "" {
		_ = s.conn.Cancel(ctx, acp.CancelNotification{SessionId: s.id})
	}
}

// Exited is closed when the agent's process has ended.
func (s *Session) Exited() <-chan struct{} { return s.exited }

// ExitText says why the agent ended.
func (s *Session) ExitText() string {
	text := s.opts.Agent.Title() + " stopped."
	if said := s.stderr.reason(); said != "" {
		text += " It said: " + said
	}
	return text
}

// Close ends the agent and the transcript.
func (s *Session) Close() error {
	s.mu.Lock()
	s.stopAsks()
	s.mu.Unlock()
	s.end()
	return s.log.close()
}

// end lets the agent finish by closing its input, then stops it.
func (s *Session) end() {
	_ = s.stdin.Close()
	select {
	case <-s.exited:
	case <-time.After(stopTimeout):
		s.stop()
		<-s.exited
	}
	s.stop()
}

// explain gives an error in the agent's own words, and a lost connection as why
// the agent went away.
func (s *Session) explain(err error) error {
	select {
	case <-s.exited:
		return errors.New(s.ExitText())
	case <-time.After(100 * time.Millisecond):
	}
	// The connection passes on only the words of a timeout.
	if errorText(err) == context.DeadlineExceeded.Error() {
		text := s.opts.Agent.Title() + " did not answer in time."
		if watchersUsedUp() {
			text += " This computer has no file watchers left, and some agents wait for one without saying so. Close some chats or other programs, then try again."
		}
		return errors.New(text)
	}
	return agentError{err}
}

func (s *Session) notice(text string) {
	s.log.add(state.Record{Kind: state.RecordNotice, Text: text})
}
