package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/recurser/bossd-plugin-acp/internal/client"
	"github.com/recurser/bossd-plugin-acp/internal/state"
)

const hookTimeout = 10 * time.Second

// chat runs the agent behind the screen.
type chat struct {
	opts    client.Options
	program *tea.Program
	width   atomic.Int64

	// records are printed by one goroutine, so the scrollback keeps the order
	// things happened in.
	records chan state.Record
	printed chan struct{}

	mu      sync.Mutex
	session *client.Session
	queue   []string
	wake    chan struct{}
	// cancelTurn withdraws what is asked while no session is open yet.
	cancelTurn context.CancelFunc
}

// Run shows the chat until the person leaves it or ctx ends. first, when not
// empty, is sent as soon as the agent is ready.
func Run(ctx context.Context, opts client.Options, first string) error {
	c := &chat{
		opts:    opts,
		records: make(chan state.Record, 256),
		printed: make(chan struct{}),
		wake:    make(chan struct{}, 1),
	}
	c.width.Store(fallback)
	c.opts.Host = c
	if first != "" {
		c.queue = []string{first}
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	c.program = tea.NewProgram(newModel(opts.Agent.Title(), actions{
		send:   c.send,
		cancel: c.cancel,
		resize: func(width int) { c.width.Store(int64(width)) },
		notice: func(text string) { go c.Show(state.Record{Kind: state.RecordNotice, Text: text}) },
	}), tea.WithContext(ctx))

	done := make(chan struct{})
	go c.print()
	go func() {
		defer close(done)
		c.loop(ctx)
	}()
	_, err := c.program.Run()
	stop()
	<-done
	close(c.records)
	<-c.printed
	if ctx.Err() != nil && err != nil && strings.Contains(err.Error(), "context") {
		return nil
	}
	return err
}

func (c *chat) send(text string) {
	c.mu.Lock()
	c.queue = append(c.queue, text)
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// cancel stops the turn. It runs apart from the screen, which must stay free
// to draw what the stopped turn still sends.
func (c *chat) cancel() {
	c.mu.Lock()
	session, cancelTurn := c.session, c.cancelTurn
	c.mu.Unlock()
	if session != nil {
		go session.Cancel(context.Background())
	} else if cancelTurn != nil {
		cancelTurn()
	}
}

func (c *chat) next() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.queue) == 0 {
		return "", false
	}
	text := c.queue[0]
	c.queue = c.queue[1:]
	return text, true
}

// loop keeps the agent running and sends it one message at a time.
func (c *chat) loop(ctx context.Context) {
	defer c.close()
	if !c.start(ctx) {
		return
	}
	c.program.Send(stateMsg{})
	for {
		text, ok := c.next()
		if !ok {
			select {
			case <-c.wake:
				continue
			case <-c.session.Exited():
				c.Show(state.Record{Kind: state.RecordNotice, Text: c.session.ExitText() + " It starts again with your next message."})
				select {
				case <-c.wake:
				case <-ctx.Done():
					return
				}
				continue
			case <-ctx.Done():
				return
			}
		}
		if !c.start(ctx) {
			return
		}
		c.program.Send(stateMsg{busy: "Working", since: time.Now()})
		end := c.session.Prompt(ctx, text)
		if ctx.Err() != nil {
			return
		}
		shown := stateMsg{}
		if end.IsLimited {
			shown.limit = &end
		}
		c.program.Send(shown)
		c.report(end)
	}
}

// start opens the agent's session unless it is open. When that fails it says
// why and asks to try again, so the chat can be put right from anywhere. It
// reports false once the chat is over.
func (c *chat) start(ctx context.Context) bool {
	if c.session != nil {
		select {
		case <-c.session.Exited():
			c.close()
		default:
			return true
		}
	}
	for {
		c.program.Send(stateMsg{busy: "Starting " + c.opts.Agent.Title(), since: time.Now()})
		starting, cancel := context.WithCancel(ctx)
		c.mu.Lock()
		c.cancelTurn = cancel
		c.mu.Unlock()
		session, err := client.Start(starting, c.opts)
		cancel()
		if err == nil {
			c.mu.Lock()
			c.session = session
			c.mu.Unlock()
			return true
		}
		if ctx.Err() != nil || !c.askToRetry(ctx, err) {
			return false
		}
	}
}

func (c *chat) askToRetry(ctx context.Context, err error) bool {
	q := state.Question{
		Kind:    state.KindQuestion,
		Title:   c.opts.Agent.Title() + " could not start",
		Text:    err.Error(),
		Options: []string{"Try again"},
	}
	code := client.NewCode()
	if c.opts.Dir.SavePending(code, q) != nil {
		return false
	}
	defer c.opts.Dir.RemovePending(code)
	_, askErr := c.Ask(ctx, code, q)
	return askErr == nil
}

func (c *chat) close() {
	c.mu.Lock()
	session := c.session
	c.session = nil
	c.mu.Unlock()
	if session != nil {
		_ = session.Close()
	}
}

// report tells bossd the agent has stopped, when a run waits on that and
// nothing else is queued.
func (c *chat) report(end state.TurnEnd) {
	c.mu.Lock()
	isQueued := len(c.queue) > 0
	c.mu.Unlock()
	if isQueued {
		return
	}
	body, err := json.Marshal(map[string]string{"exit_error": end.Error})
	if err != nil {
		return
	}
	for _, hook := range c.opts.Dir.Hooks(c.opts.WorkDir, c.opts.Chat.ID) {
		post(hook, body)
	}
}

func post(hook state.Hook, body []byte) {
	ctx, cancel := context.WithTimeout(context.Background(), hookTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+hook.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}

// Show prints a record.
func (c *chat) Show(r state.Record) { c.records <- r }

func (c *chat) print() {
	defer close(c.printed)
	partial := ""
	for r := range c.records {
		if r.Kind == state.RecordReply {
			partial += r.Text
			if at := strings.LastIndexByte(partial, '\n'); at >= 0 {
				c.println(wrap(partial[:at], c.columns()))
				partial = partial[at+1:]
			}
			c.program.Send(partialMsg(partial))
			continue
		}
		if partial != "" {
			c.println(wrap(partial, c.columns()))
			partial = ""
			c.program.Send(partialMsg(""))
		}
		c.println(printed(r, c.columns()))
	}
}

func (c *chat) columns() int { return int(c.width.Load()) }

func (c *chat) println(lines []string) {
	if len(lines) > 0 {
		c.program.Println(strings.Join(lines, "\n"))
	}
}

// Ask shows a question until it is answered. What it asks about goes to the
// scrollback in full, where a long command or change can be read.
func (c *chat) Ask(ctx context.Context, code string, q state.Question) (state.Answer, error) {
	if q.Detail != "" {
		c.program.Println(strings.Join(append([]string{""}, detailLines(q.Detail, c.columns())...), "\n"))
	}
	reply := make(chan state.Answer, 1)
	c.program.Send(askMsg{code: code, q: q, reply: reply})
	select {
	case a := <-reply:
		return a, nil
	case <-ctx.Done():
		c.program.Send(withdrawMsg{code: code})
		return state.Answer{}, ctx.Err()
	}
}

func detailLines(detail string, width int) []string {
	lines := wrap(detail, width-4)
	for i := range lines {
		lines[i] = "  │ " + lines[i]
	}
	return lines
}

// Run hands the terminal to cmd until it ends or the chat does.
func (c *chat) Run(ctx context.Context, cmd *exec.Cmd) error {
	done := make(chan error, 1)
	c.program.Send(runMsg{cmd: cmd, done: done})
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
