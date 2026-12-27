package client

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"slices"
	"strings"

	acp "github.com/coder/acp-go-sdk"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

// handler answers what the agent asks of its client.
type handler struct{ *Session }

var _ acp.Client = handler{}

func (h handler) SessionUpdate(_ context.Context, n acp.SessionNotification) error {
	s := h.Session
	s.mu.Lock()
	isOurs := !s.isLoading && (s.id == "" || n.SessionId == s.id)
	s.mu.Unlock()
	// Another session is one of the agent's own helpers. The call that started
	// it already shows in this chat.
	if !isOurs {
		return nil
	}
	switch u := n.Update; {
	case u.AgentMessageChunk != nil:
		if text := u.AgentMessageChunk.Content.Text; text != nil && text.Text != "" {
			id := ""
			if u.AgentMessageChunk.MessageId != nil {
				id = string(*u.AgentMessageChunk.MessageId)
			}
			s.log.reply(id, text.Text)
		}
	case u.ToolCall != nil:
		c := newToolCall(u.ToolCall)
		s.mu.Lock()
		s.calls[c.id] = c
		s.mu.Unlock()
		s.showStep(c, state.Step{})
	case u.ToolCallUpdate != nil:
		s.updateCall(u.ToolCallUpdate)
	case u.SessionInfoUpdate != nil:
		if title, ok := u.SessionInfoUpdate.Title.Value(); ok {
			meta := s.opts.Chat.Meta()
			meta.Title = title
			return s.opts.Chat.SaveMeta(meta)
		}
	case u.ConfigOptionUpdate != nil:
		if o := offered(u.ConfigOptionUpdate.ConfigOptions); len(o.Models) > 0 {
			return s.opts.Dir.SaveOptions(o)
		}
	case u.Notice != nil:
		text := u.Notice.Title
		if about := value(u.Notice.Description); about != "" {
			text += ": " + about
		}
		s.notice(text)
	}
	return nil
}

func (s *Session) updateCall(u *acp.SessionToolCallUpdate) {
	s.mu.Lock()
	c, ok := s.calls[u.ToolCallId]
	if !ok {
		// Some agents update a call they never announced.
		c = &toolCall{id: u.ToolCallId, title: "a tool"}
		s.calls[c.id] = c
	}
	before := c.step(s.opts.WorkDir)
	c.update(u)
	s.mu.Unlock()
	if !ok {
		before = state.Step{}
	}
	s.showStep(c, before)
}

// showStep records a call when what it says has changed.
func (s *Session) showStep(c *toolCall, before state.Step) {
	s.mu.Lock()
	step := c.step(s.opts.WorkDir)
	if !step.IsRunning {
		delete(s.calls, c.id)
	}
	s.mu.Unlock()
	if step != before {
		s.log.add(state.Record{Kind: state.RecordStep, Step: &step})
	}
}

func (h handler) RequestPermission(ctx context.Context, p acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	s := h.Session
	s.mu.Lock()
	c := &toolCall{id: p.ToolCall.ToolCallId}
	if known, ok := s.calls[c.id]; ok {
		*c = *known
	}
	c.describe(p.ToolCall)
	s.mu.Unlock()

	chosen := func(id acp.PermissionOptionId) (acp.RequestPermissionResponse, error) {
		return acp.RequestPermissionResponse{Outcome: acp.RequestPermissionOutcome{
			Selected: &acp.RequestPermissionOutcomeSelected{Outcome: "selected", OptionId: id},
		}}, nil
	}
	cancelled := acp.RequestPermissionResponse{Outcome: acp.RequestPermissionOutcome{
		Cancelled: &acp.RequestPermissionOutcomeCancelled{Outcome: "cancelled"},
	}}
	if v := s.opts.Policy.decide(c); v != askPerson {
		if id, ok := pick(p.Options, v); ok {
			if v == refuse {
				s.notice("Refused, because nobody is here to allow it: " + firstNonEmpty(c.command(), firstLine(c.title)))
			}
			return chosen(id)
		}
		if s.opts.Policy.NobodyWatches {
			return cancelled, nil
		}
	}
	if len(p.Options) == 0 {
		return cancelled, nil
	}
	a, err := s.ask(ctx, c.permissionQuestion(s.opts.Agent.Title(), s.opts.WorkDir, p.Options))
	if err != nil {
		return cancelled, nil
	}
	return chosen(p.Options[a.Options[0]].OptionId)
}

func (h handler) CreateElicitation(ctx context.Context, p acp.CreateElicitationRequest) (acp.CreateElicitationResponse, error) {
	s := h.Session
	switch {
	case s.opts.Policy.NobodyWatches:
		return declined, nil
	case p.Url != nil:
		return s.openLink(p.Url), nil
	case p.Form != nil:
		return s.fillForm(ctx, p.Form)
	}
	return acp.CreateElicitationResponse{}, acp.NewInvalidParams(map[string]any{"error": "unknown elicitation mode"})
}

var (
	declined  = acp.CreateElicitationResponse{Decline: &acp.CreateElicitationDecline{Action: "decline"}}
	dismissed = acp.CreateElicitationResponse{Cancel: &acp.CreateElicitationCancel{Action: "cancel"}}
)

func accepted(content map[string]acp.ElicitationContentValue) acp.CreateElicitationResponse {
	return acp.CreateElicitationResponse{Accept: &acp.CreateElicitationAccept{Action: "accept", Content: content}}
}

func (s *Session) fillForm(ctx context.Context, form *acp.CreateElicitationForm) (acp.CreateElicitationResponse, error) {
	order := s.forms.of(slices.Collect(maps.Keys(form.RequestedSchema.Properties)))
	fields, ok := formFields(form, order)
	if !ok {
		s.notice(s.opts.Agent.Title() + " asked something this chat cannot show: " + form.Message)
		return declined, nil
	}
	content := map[string]acp.ElicitationContentValue{}
	for _, f := range fields {
		q := f.question
		for {
			a, err := s.ask(ctx, q)
			if err != nil {
				return dismissed, nil
			}
			var wrong state.ErrAnswer
			if err := f.put(content, a); errors.As(err, &wrong) {
				q.Text = wrong.Error() + " " + f.question.Text
				continue
			}
			break
		}
	}
	return accepted(content), nil
}

// openLink agrees to open the page and keeps its link on show until the agent
// says it is finished with it, or the person does.
func (s *Session) openLink(u *acp.CreateElicitationUrl) acp.CreateElicitationResponse {
	s.mu.Lock()
	ctx, done := context.WithCancel(s.asks)
	s.links[u.ElicitationId] = done
	s.mu.Unlock()
	go func() {
		defer done()
		_, _ = s.ask(ctx, state.Question{
			Kind:    state.KindQuestion,
			Title:   "Open a page",
			Text:    strings.TrimSpace(u.Message) + " [Open the page](" + u.Url + ")",
			Options: []string{"Done"},
		})
	}()
	return accepted(nil)
}

func (h handler) CompleteElicitation(_ context.Context, n acp.CompleteElicitationNotification) error {
	h.mu.Lock()
	done, ok := h.links[n.ElicitationId]
	delete(h.links, n.ElicitationId)
	h.mu.Unlock()
	if ok {
		done()
	}
	return nil
}

// errNoAnswer means the question was withdrawn or the turn stopped.
var errNoAnswer = errors.New("the question was not answered")

// ask puts a question to the person and records the answer.
func (s *Session) ask(ctx context.Context, q state.Question) (state.Answer, error) {
	a, err := s.put(ctx, q)
	if err == nil {
		s.log.add(state.Record{Kind: state.RecordQuestion, Question: &q, Answer: answerText(q, a)})
	}
	return a, err
}

// put puts a question to the person, one at a time.
func (s *Session) put(ctx context.Context, q state.Question) (state.Answer, error) {
	s.mu.Lock()
	turn := s.asks
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(turn, cancel)()

	select {
	case s.asking <- struct{}{}:
		defer func() { <-s.asking }()
	case <-ctx.Done():
		return state.Answer{}, errNoAnswer
	}
	code := NewCode()
	if err := s.opts.Dir.SavePending(code, q); err != nil {
		return state.Answer{}, err
	}
	defer s.opts.Dir.RemovePending(code)
	a, err := s.opts.Host.Ask(ctx, code, q)
	if err != nil {
		return state.Answer{}, errNoAnswer
	}
	return a, nil
}

const codeLetters = "0123456789abcdefghijklmnopqrstuv"

// NewCode names a question on screen. 32 letters divide a byte evenly.
func NewCode() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = codeLetters[b[i]%32]
	}
	return string(b)
}

// The client does not offer files or terminals, so no agent should ask for
// them.

func (handler) ReadTextFile(context.Context, acp.ReadTextFileRequest) (acp.ReadTextFileResponse, error) {
	return acp.ReadTextFileResponse{}, acp.NewMethodNotFound("fs/read_text_file")
}

func (handler) WriteTextFile(context.Context, acp.WriteTextFileRequest) (acp.WriteTextFileResponse, error) {
	return acp.WriteTextFileResponse{}, acp.NewMethodNotFound("fs/write_text_file")
}

func (handler) CreateTerminal(context.Context, acp.CreateTerminalRequest) (acp.CreateTerminalResponse, error) {
	return acp.CreateTerminalResponse{}, acp.NewMethodNotFound("terminal/create")
}

func (handler) KillTerminal(context.Context, acp.KillTerminalRequest) (acp.KillTerminalResponse, error) {
	return acp.KillTerminalResponse{}, acp.NewMethodNotFound("terminal/kill")
}

func (handler) TerminalOutput(context.Context, acp.TerminalOutputRequest) (acp.TerminalOutputResponse, error) {
	return acp.TerminalOutputResponse{}, acp.NewMethodNotFound("terminal/output")
}

func (handler) ReleaseTerminal(context.Context, acp.ReleaseTerminalRequest) (acp.ReleaseTerminalResponse, error) {
	return acp.ReleaseTerminalResponse{}, acp.NewMethodNotFound("terminal/release")
}

func (handler) WaitForTerminalExit(context.Context, acp.WaitForTerminalExitRequest) (acp.WaitForTerminalExitResponse, error) {
	return acp.WaitForTerminalExitResponse{}, acp.NewMethodNotFound("terminal/wait_for_exit")
}
