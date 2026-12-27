package main

import (
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/plugin/userturn"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

// conversation is what a chat's records say so far.
type conversation struct {
	// isDetailed adds steps and events to the spoken messages.
	isDetailed bool

	messages []*bossanovav1.ChatMessage
	steps    map[string]*bossanovav1.ChatMessage
	// message names the reply being written, so its pieces join into one.
	message        string
	finalAssistant string
	turnError      string
}

func readConversation(chat state.Chat, isDetailed bool, most int) (*conversation, error) {
	c := &conversation{isDetailed: isDetailed, steps: map[string]*bossanovav1.ChatMessage{}}
	if err := chat.ReadTranscript(c.add); err != nil {
		return nil, err
	}
	for _, m := range c.messages {
		m.Text = strings.TrimSpace(m.GetText())
	}
	c.finalAssistant = strings.TrimSpace(c.finalAssistant)
	if most > 0 && len(c.messages) > most {
		c.messages = c.messages[len(c.messages)-most:]
	}
	return c, nil
}

func (c *conversation) add(r state.Record) {
	at := r.At.Format(time.RFC3339Nano)
	if r.Kind != state.RecordReply {
		c.message = ""
	}
	switch r.Kind {
	case state.RecordUser:
		c.turnError = ""
		c.addUser(r.Text, at)
	case state.RecordReply:
		c.addReply(r, at)
	case state.RecordStep:
		c.addStep(*r.Step, at)
	case state.RecordQuestion:
		c.activity(&bossanovav1.ChatMessage{Role: "assistant", Kind: "step", Timestamp: at}, &bossanovav1.ChatStep{
			Verb: "Asked", Object: r.Question.Text, Result: r.Answer,
		})
	case state.RecordNotice:
		c.event(userturn.Notice{Source: userturn.SourceAgent, Text: r.Text}, at)
	case state.RecordTurnEnd:
		c.turnError = r.End.Error
		c.closeSteps()
	}
}

// addUser places a user turn. bossd's own turns arrive the same way, and
// userturn tells them apart.
func (c *conversation) addUser(text, at string) {
	turn := userturn.Classify(text)
	switch turn.Kind {
	case userturn.Message:
		c.push(&bossanovav1.ChatMessage{Role: "user", Kind: "text", Text: turn.Text, Timestamp: at})
	case userturn.Command:
		kind := "text"
		if c.isDetailed {
			kind = "command"
		}
		c.push(&bossanovav1.ChatMessage{Role: "user", Kind: kind, Text: turn.Text, Timestamp: at})
	case userturn.Event:
		c.event(turn.Event, at)
	case userturn.Harness:
	}
}

func (c *conversation) addReply(r state.Record, at string) {
	if r.Message == c.message && len(c.messages) > 0 {
		last := c.messages[len(c.messages)-1]
		last.Text += r.Text
		c.finalAssistant = last.GetText()
		return
	}
	if strings.TrimSpace(r.Text) == "" {
		return
	}
	c.message, c.finalAssistant = r.Message, r.Text
	c.push(&bossanovav1.ChatMessage{Role: "assistant", Kind: "text", Text: r.Text, Timestamp: at})
}

// addStep places a tool call, or brings the one already placed up to date.
func (c *conversation) addStep(s state.Step, at string) {
	step := &bossanovav1.ChatStep{Verb: s.Verb, Object: s.Object, Result: s.Result, IsError: s.IsError}
	if msg, ok := c.steps[s.ID]; ok {
		msg.Step, msg.Text = step, s.String()
	} else {
		msg := &bossanovav1.ChatMessage{Role: "assistant", Kind: "step", Timestamp: at}
		c.activity(msg, step)
		c.steps[s.ID] = msg
	}
	if !s.IsRunning {
		delete(c.steps, s.ID)
	}
}

// closeSteps forgets the calls a stopped turn left open.
func (c *conversation) closeSteps() { clear(c.steps) }

func (c *conversation) activity(msg *bossanovav1.ChatMessage, step *bossanovav1.ChatStep) {
	msg.Step, msg.Text = step, strings.TrimSpace(step.GetVerb()+" "+step.GetObject())
	if c.isDetailed {
		c.push(msg)
	}
}

func (c *conversation) event(n userturn.Notice, at string) {
	if c.isDetailed {
		c.push(&bossanovav1.ChatMessage{
			Role: "system", Kind: "event", Text: n.Text, Timestamp: at,
			Event: &bossanovav1.ChatEvent{Source: n.Source, Text: n.Text, Url: n.URL},
		})
	}
}

func (c *conversation) push(msg *bossanovav1.ChatMessage) { c.messages = append(c.messages, msg) }

// progress says what the newest record leaves the agent doing.
type progress struct {
	at          time.Time
	assistantAt time.Time
	phase       bossanovav1.AgentProgressPhase
}

func (p *progress) add(r state.Record) {
	switch r.Kind {
	case state.RecordUser:
		p.phase, p.assistantAt = bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, time.Time{}
	case state.RecordReply:
		p.phase, p.assistantAt = bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, r.At
	case state.RecordStep:
		p.phase, p.assistantAt = bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, time.Time{}
		if r.Step.IsRunning {
			p.phase = bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_EXECUTING_TOOL
		}
	case state.RecordTurnEnd:
		p.phase = bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_IDLE
	default:
		return
	}
	p.at = r.At
}

// usage adds up what a chat did in a window.
type usage struct {
	since, until time.Time
	calls        map[string]struct{}
	turns        int64
	output       *int64
	reasoning    *int64
	lastOutputAt time.Time
}

func (u *usage) add(r state.Record) {
	if (!u.since.IsZero() && r.At.Before(u.since)) || (!u.until.IsZero() && !r.At.Before(u.until)) {
		return
	}
	switch r.Kind {
	case state.RecordStep:
		u.calls[r.Step.ID] = struct{}{}
	case state.RecordReply:
		u.lastOutputAt = r.At
	case state.RecordTurnEnd:
		if r.End.HasUsage {
			u.turns++
			u.output = sum(u.output, r.End.OutputTokens)
			u.reasoning = sum(u.reasoning, r.End.ReasoningTokens)
		}
	}
}

func sum(total *int64, n int64) *int64 {
	if total != nil {
		n += *total
	}
	return &n
}
