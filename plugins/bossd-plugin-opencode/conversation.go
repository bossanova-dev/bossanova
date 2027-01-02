package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/plugin/agentturns"
	"github.com/recurser/bossalib/contract/plugin/userturn"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

var errNoDatabase = errors.New("opencode's database cannot be opened")

// messageData is the part of a message row's JSON the conversation needs.
type messageData struct {
	Role string `json:"role"`
	// Summary is true on the summary a compaction writes in the assistant's
	// name. A user's message has an object here.
	Summary json.RawMessage `json:"summary"`
	Error   *struct {
		Name string `json:"name"`
		Data struct {
			Message string `json:"message"`
		} `json:"data"`
	} `json:"error"`
}

// partData is one part of a message: words, or a tool call with its result.
type partData struct {
	Type string `json:"type"`
	Text string `json:"text"`
	// Synthetic words are opencode's own, such as the text of an attached file.
	Synthetic bool      `json:"synthetic"`
	Ignored   bool      `json:"ignored"`
	Tool      string    `json:"tool"`
	State     toolState `json:"state"`
}

// revision changes whenever the session's conversation may have.
func (s *opencodeStore) revision(ctx context.Context, sessionID string) string {
	db, closeDB, ok := s.openDB()
	if !ok {
		return ""
	}
	defer closeDB()
	var messages, parts, messageAt, partAt int64
	if err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM message WHERE session_id = ?1), (SELECT coalesce(max(time_updated), 0) FROM message WHERE session_id = ?1),
		(SELECT count(*) FROM part WHERE session_id = ?1), (SELECT coalesce(max(time_updated), 0) FROM part WHERE session_id = ?1)`,
		sessionID).Scan(&messages, &messageAt, &parts, &partAt); err != nil {
		return ""
	}
	return fmt.Sprintf("%d-%d-%d-%d", messages, messageAt, parts, partAt)
}

// conversation is what a session says so far.
type conversation struct {
	workDir string
	// isDetailed adds steps, events and questions to the spoken messages.
	isDetailed bool

	messages       []*bossanovav1.ChatMessage
	finalAssistant string
	turnError      string
}

func (s *opencodeStore) readConversation(ctx context.Context, sessionID, workDir string, isDetailed bool, maxMessages int) (*conversation, error) {
	db, closeDB, ok := s.openDB()
	if !ok {
		return nil, errNoDatabase
	}
	defer closeDB()
	rows, err := db.QueryContext(ctx, `SELECT m.id, m.time_created, m.data, coalesce(p.time_created, m.time_created), coalesce(p.data, '{}')
		FROM message m LEFT JOIN part p ON p.message_id = m.id
		WHERE m.session_id = ? ORDER BY m.time_created, m.id, p.id`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("read a session's messages: %w", err)
	}
	defer func() { _ = rows.Close() }()

	c := &conversation{workDir: workDir, isDetailed: isDetailed}
	var turn turnParts
	for rows.Next() {
		var id, message, part string
		var createdAt, partAt int64
		if err := rows.Scan(&id, &createdAt, &message, &partAt, &part); err != nil {
			return nil, fmt.Errorf("read a session's message: %w", err)
		}
		if id != turn.id {
			c.add(turn)
			turn = turnParts{id: id, at: createdAt}
			_ = json.Unmarshal([]byte(message), &turn.message)
		}
		var p partData
		if json.Unmarshal([]byte(part), &p) == nil {
			turn.parts = append(turn.parts, timedPart{p, partAt})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read a session's messages: %w", err)
	}
	c.add(turn)
	if maxMessages > 0 {
		c.messages = c.messages[max(0, len(c.messages)-maxMessages):]
	}
	return c, nil
}

// turnParts is one message with its parts.
type turnParts struct {
	id      string
	at      int64
	message messageData
	parts   []timedPart
}

type timedPart struct {
	partData
	at int64
}

func (c *conversation) add(t turnParts) {
	switch t.message.Role {
	case "user":
		c.addUser(t)
	case "assistant":
		c.addAssistant(t)
	}
}

func (c *conversation) addUser(t turnParts) {
	c.turnError = ""
	at := timestamp(t.at)
	if slices.ContainsFunc(t.parts, func(p timedPart) bool { return p.Type == "compaction" }) {
		c.event(at, userturn.Notice{Source: userturn.SourceAgent, Text: "Conversation compacted"})
		return
	}
	var words []string
	for _, p := range t.parts {
		if p.Type == "text" && !p.Synthetic && !p.Ignored {
			words = append(words, p.Text)
		}
	}
	turn := userturn.Classify(strings.Join(words, "\n"))
	switch turn.Kind {
	case userturn.Message, userturn.Command:
		kind := "text"
		if c.isDetailed && turn.Kind == userturn.Command {
			kind = "command"
		}
		c.push(&bossanovav1.ChatMessage{Role: "user", Kind: kind, Text: turn.Text, Timestamp: at, Sender: agentturns.SenderOf(turn)})
	case userturn.Event:
		c.event(at, turn.Event)
	case userturn.Harness:
	}
}

func (c *conversation) addAssistant(t turnParts) {
	if string(t.message.Summary) == "true" {
		return
	}
	for _, p := range t.parts {
		switch {
		case p.Type == "text" && !p.Synthetic && !p.Ignored && strings.TrimSpace(p.Text) != "":
			c.finalAssistant = strings.TrimSpace(p.Text)
			c.push(&bossanovav1.ChatMessage{Role: "assistant", Kind: "text", Text: c.finalAssistant, Timestamp: timestamp(p.at)})
		case p.Type == "tool" && c.isDetailed:
			c.push(toolMessage(p, c.workDir))
		}
	}
	// A turn the user stopped did not fail.
	if e := t.message.Error; e != nil && e.Name != "MessageAbortedError" {
		c.turnError = e.Data.Message
		if c.turnError == "" {
			c.turnError = e.Name
		}
	}
}

func (c *conversation) event(at string, n userturn.Notice) {
	if !c.isDetailed {
		return
	}
	c.push(&bossanovav1.ChatMessage{
		Role: "system", Kind: "event", Text: n.Text, Timestamp: at,
		Event: &bossanovav1.ChatEvent{Source: n.Source, Text: n.Text, Url: n.URL},
	})
}

func (c *conversation) push(m *bossanovav1.ChatMessage) { c.messages = append(c.messages, m) }

func timestamp(ms int64) string { return time.UnixMilli(ms).UTC().Format(time.RFC3339Nano) }
