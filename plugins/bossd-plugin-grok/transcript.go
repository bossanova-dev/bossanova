package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/plugin/agentturns"
	"github.com/recurser/bossalib/contract/plugin/jsonlscan"
	"github.com/recurser/bossalib/contract/plugin/userturn"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// The kinds of update grok records that the plugin reads.
const (
	updateUser       = "user_message_chunk"
	updateAssistant  = "agent_message_chunk"
	updateToolCall   = "tool_call"
	updateToolResult = "tool_call_update"
	updateTurnDone   = "turn_completed"
	updateCompacted  = "auto_compact_completed"

	stopEndTurn   = "end_turn"
	stopCancelled = "cancelled"
)

// record is one line of a session's updates.jsonl: an ACP session update, as
// grok sent it to its own screen, with the time it was written.
type record struct {
	TimestampUS int64 `json:"timestamp_us"`
	Params      struct {
		Update update `json:"update"`
		Meta   struct {
			StreamStartMS int64 `json:"streamStartMs"`
		} `json:"_meta"`
	} `json:"params"`
}

type update struct {
	Kind string `json:"sessionUpdate"`
	// Content is one block on a message and a list of them on a tool call.
	Content json.RawMessage `json:"content"`

	ToolCallID string          `json:"toolCallId"`
	Status     string          `json:"status"`
	RawInput   json.RawMessage `json:"rawInput"`
	RawOutput  json.RawMessage `json:"rawOutput"`
	Meta       struct {
		Tool struct {
			Name string `json:"name"`
		} `json:"x.ai/tool"`
		// ToolNotRun says why a call never ran, such as "rejected".
		ToolNotRun string `json:"toolNotRun"`
	} `json:"_meta"`

	StopReason string `json:"stop_reason"`
	Error      *struct {
		Message string `json:"message"`
		Data    any    `json:"data"`
	} `json:"error"`
	Usage *turnUsage `json:"usage"`
}

func (r record) at() time.Time { return time.UnixMicro(r.TimestampUS).UTC() }

// lineTime is the time of a transcript line, zero for one without.
func lineTime(line []byte) time.Time {
	var r struct {
		TimestampUS int64 `json:"timestamp_us"`
	}
	if json.Unmarshal(line, &r) != nil || r.TimestampUS == 0 {
		return time.Time{}
	}
	return time.UnixMicro(r.TimestampUS).UTC()
}

// timestamp keeps the microseconds: bossd matches a message it delivered
// against the time it sent it.
func (r record) timestamp() string { return r.at().Format(time.RFC3339Nano) }

// text is a message update's words.
func (u update) text() string {
	var block struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(u.Content, &block) != nil {
		return ""
	}
	return block.Text
}

func scanRecords(r io.Reader, visit func(record)) error {
	scanner := jsonlscan.New(r)
	for scanner.Scan() {
		var rec record
		if json.Unmarshal(scanner.Bytes(), &rec) == nil && rec.Params.Update.Kind != "" {
			visit(rec)
		}
	}
	return scanner.Err()
}

// conversation is what a transcript says so far.
type conversation struct {
	// roots are the directories a step's paths are shown relative to.
	roots []string
	// isDetailed adds steps, events and questions to the spoken messages.
	isDetailed bool

	messages       []*bossanovav1.ChatMessage
	calls          map[string]*openCall
	finalAssistant string
	// stream is the reply being written, so its parts join into one message.
	stream    int64
	turnError string
	// proposal is the newest step that asked to approve a plan.
	proposal *bossanovav1.ChatMessage
}

// openCall is a tool call still waiting on its result.
type openCall struct {
	msg *bossanovav1.ChatMessage
}

func readConversation(path, workDir string, isDetailed bool, maxMessages int) (*conversation, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	sessionDir := filepath.Dir(path)
	c := &conversation{roots: []string{workDir, sessionDir}, isDetailed: isDetailed, calls: map[string]*openCall{}}
	if err := scanRecords(f, c.add); err != nil {
		return nil, err
	}
	c.showPlan(sessionDir)
	if maxMessages > 0 && len(c.messages) > maxMessages {
		c.messages = c.messages[len(c.messages)-maxMessages:]
	}
	return c, nil
}

// showPlan puts the plan's words ahead of the step that proposed it, so it can
// be read wherever it is approved. Grok keeps only the newest plan, in a file
// beside the transcript.
func (c *conversation) showPlan(sessionDir string) {
	at := slices.Index(c.messages, c.proposal)
	if c.proposal == nil || at < 0 {
		return
	}
	plan, err := os.ReadFile(filepath.Join(sessionDir, planFile))
	if text := strings.TrimSpace(string(plan)); err == nil && text != "" {
		c.messages = slices.Insert(c.messages, at, &bossanovav1.ChatMessage{
			Role: "assistant", Kind: "text", Text: text, Timestamp: c.proposal.GetTimestamp(),
		})
	}
}

func (c *conversation) add(rec record) {
	u := rec.Params.Update
	if u.Kind != updateAssistant {
		c.stream = 0
	}
	switch u.Kind {
	case updateUser:
		c.turnError = ""
		c.addUser(u.text(), rec.timestamp())
	case updateAssistant:
		c.addAssistant(u.text(), rec)
	case updateToolCall:
		c.addCall(u, rec.timestamp())
	case updateToolResult:
		c.settle(u)
	case updateTurnDone:
		c.turnError = turnErrorMessage(u)
		c.closeCalls()
	case updateCompacted:
		c.event(rec.timestamp(), userturn.Notice{Source: userturn.SourceAgent, Text: "Conversation compacted"})
	}
}

// addUser places a user turn. Grok also writes its own there, such as a
// finished background task's notice, which userturn tells apart.
func (c *conversation) addUser(text, timestamp string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	turn := userturn.Classify(text)
	switch turn.Kind {
	case userturn.Message:
		c.push(&bossanovav1.ChatMessage{Role: "user", Kind: "text", Text: turn.Text, Timestamp: timestamp, Sender: agentturns.SenderOf(turn)})
	case userturn.Command:
		kind := "text"
		if c.isDetailed {
			kind = "command"
		}
		c.push(&bossanovav1.ChatMessage{Role: "user", Kind: kind, Text: turn.Text, Timestamp: timestamp, Sender: agentturns.SenderOf(turn)})
	case userturn.Event:
		c.event(timestamp, turn.Event)
	case userturn.Harness:
	}
}

func (c *conversation) addAssistant(text string, rec record) {
	stream := rec.Params.Meta.StreamStartMS
	if n := len(c.messages); n > 0 && stream != 0 && stream == c.stream {
		last := c.messages[n-1]
		last.Text = strings.TrimRight(last.Text+text, " \n")
		c.finalAssistant = last.Text
		return
	}
	if text = strings.TrimSpace(text); text == "" {
		return
	}
	c.stream, c.finalAssistant = stream, text
	c.push(&bossanovav1.ChatMessage{Role: "assistant", Kind: "text", Text: text, Timestamp: rec.timestamp()})
}

func (c *conversation) addCall(u update, timestamp string) {
	if !c.isDetailed {
		return
	}
	tool := u.Meta.Tool.Name
	msg := &bossanovav1.ChatMessage{Role: "assistant", Timestamp: timestamp}
	if q := askedQuestion(tool, u.RawInput); q != nil {
		msg.Kind, msg.Text, msg.Question = "question", q.GetText(), q
	} else {
		step := stepFor(tool, u.RawInput, c.roots)
		msg.Kind, msg.Text, msg.Step = "step", stepText(step), step
	}
	if tool == toolExitPlan {
		c.proposal = msg
	}
	c.calls[u.ToolCallID] = &openCall{msg: msg}
	c.push(msg)
}

// settle records a call's result. An update without a status only restates the
// call.
func (c *conversation) settle(u update) {
	call, ok := c.calls[u.ToolCallID]
	if !ok || (u.Status != "completed" && u.Status != "failed") {
		return
	}
	delete(c.calls, u.ToolCallID)
	call.close()
	call.msg.Step.IsError = u.Status == "failed"
	call.msg.Step.Result = resultSummary(u)
}

// close turns a question no longer waiting on its answer into the step that
// asked it.
func (o *openCall) close() {
	if q := o.msg.GetQuestion(); q != nil {
		o.msg.Kind, o.msg.Question = "step", nil
		o.msg.Step = &bossanovav1.ChatStep{Verb: agentturns.VerbAsked, Object: q.GetText()}
		o.msg.Text = stepText(o.msg.Step)
	}
}

// closeCalls settles what a finished turn left open: a stopped turn records no
// result for the call it interrupted.
func (c *conversation) closeCalls() {
	for id, call := range c.calls {
		call.close()
		delete(c.calls, id)
	}
}

func (c *conversation) event(timestamp string, n userturn.Notice) {
	if !c.isDetailed {
		return
	}
	c.push(&bossanovav1.ChatMessage{
		Role: "system", Kind: "event", Text: n.Text, Timestamp: timestamp,
		Event: &bossanovav1.ChatEvent{Source: n.Source, Text: n.Text, Url: n.URL},
	})
}

func (c *conversation) push(msg *bossanovav1.ChatMessage) { c.messages = append(c.messages, msg) }

// turnErrorMessage is why a turn failed. One the user stopped did not fail.
func turnErrorMessage(u update) string {
	switch {
	case u.Error == nil && (u.StopReason == stopEndTurn || u.StopReason == stopCancelled || u.StopReason == ""):
		return ""
	case u.Error == nil:
		return "Grok stopped early: " + strings.ReplaceAll(u.StopReason, "_", " ")
	}
	if data, ok := u.Error.Data.(string); ok && data != "" {
		return data
	}
	return u.Error.Message
}

const transcriptTailBytes = 256 * 1024

// readTail reads the newest records, enough to say what the chat is doing now.
func readTail(path string) ([]record, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	offset := max(info.Size()-transcriptTailBytes, 0)
	data, err := io.ReadAll(io.NewSectionReader(f, offset, info.Size()-offset))
	if err != nil {
		return nil, err
	}
	if offset > 0 {
		// The first line is almost certainly cut.
		_, data, _ = bytes.Cut(data, []byte("\n"))
	}
	var records []record
	err = scanRecords(bytes.NewReader(data), func(rec record) { records = append(records, rec) })
	return records, err
}

// lastTurnIsUser reports whether the user spoke last, tool results aside.
func lastTurnIsUser(records []record) bool {
	for i := len(records) - 1; i >= 0; i-- {
		switch records[i].Params.Update.Kind {
		case updateUser:
			return true
		case updateAssistant, updateToolCall:
			return false
		}
	}
	return false
}

type progress struct {
	at          time.Time
	assistantAt time.Time
	phase       bossanovav1.AgentProgressPhase
}

// lastProgress says what the newest telling record leaves grok doing.
func lastProgress(records []record) (progress, bool) {
	for i := len(records) - 1; i >= 0; i-- {
		p := progress{at: records[i].at()}
		switch u := records[i].Params.Update; {
		case u.Kind == updateUser, u.Kind == updateToolResult && u.Status != "":
			p.phase = bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL
		case u.Kind == updateToolCall, u.Kind == updateToolResult:
			p.phase = bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_EXECUTING_TOOL
		case u.Kind == updateAssistant:
			p.phase, p.assistantAt = bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL, p.at
		case u.Kind == updateTurnDone:
			p.phase = bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_IDLE
			p.assistantAt = lastAssistantAt(records[:i])
		default:
			continue
		}
		return p, true
	}
	return progress{}, false
}

func lastAssistantAt(records []record) time.Time {
	for i := len(records) - 1; i >= 0; i-- {
		switch records[i].Params.Update.Kind {
		case updateAssistant:
			return records[i].at()
		case updateUser:
			return time.Time{}
		}
	}
	return time.Time{}
}

// firstUserMessage is the first thing the user said, for a chat's title.
func firstUserMessage(path string) string {
	c, err := readConversation(path, "", false, 0)
	if err != nil {
		return ""
	}
	for _, msg := range c.messages {
		if msg.GetRole() == "user" {
			return msg.GetText()
		}
	}
	return ""
}
