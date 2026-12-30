package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/recurser/bossalib/contract/plugin/jsonlscan"
)

// The kinds of transcript record.
const (
	RecordUser     = "user"
	RecordReply    = "reply"
	RecordStep     = "step"
	RecordQuestion = "question"
	RecordTurnEnd  = "turn_end"
	RecordNotice   = "notice"
)

// Record is one line of a chat's transcript.
type Record struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	// Text is what the person or the agent said, or a notice's words. A reply
	// arrives in pieces: records of one Message join into one.
	Text    string `json:"text,omitempty"`
	Message string `json:"message,omitempty"`
	Step    *Step  `json:"step,omitempty"`
	// Question and Answer record a prompt once it is settled.
	Question *Question `json:"question,omitempty"`
	Answer   string    `json:"answer,omitempty"`
	End      *TurnEnd  `json:"end,omitempty"`
}

// Step is one tool call, said the way a person would. A later record with the
// same ID replaces an earlier one.
type Step struct {
	ID     string `json:"id"`
	Verb   string `json:"verb"`
	Object string `json:"object,omitempty"`
	Result string `json:"result,omitempty"`
	// Links are the pull request addresses the call's output printed, kept so
	// that the chat that opened one can be found.
	Links     string `json:"links,omitempty"`
	IsRunning bool   `json:"is_running,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
}

// String is the step in words.
func (s Step) String() string { return strings.TrimSpace(s.Verb + " " + s.Object) }

// TurnEnd is how a turn finished.
type TurnEnd struct {
	StopReason string `json:"stop_reason,omitempty"`
	Error      string `json:"error,omitempty"`
	// IsLimited marks a turn the agent's plan refused, until ResetsAt when the
	// agent said so.
	IsLimited bool       `json:"is_limited,omitempty"`
	ResetsAt  *time.Time `json:"resets_at,omitempty"`

	OutputTokens    int64 `json:"output_tokens,omitempty"`
	ReasoningTokens int64 `json:"reasoning_tokens,omitempty"`
	HasUsage        bool  `json:"has_usage,omitempty"`
}

// Transcript appends a chat's records.
type Transcript struct {
	mu   sync.Mutex
	file *os.File
}

// OpenTranscript opens the chat's transcript for adding to.
func (c Chat) OpenTranscript() (*Transcript, error) {
	if err := os.MkdirAll(c.dir, dirPerm); err != nil {
		return nil, fmt.Errorf("create chat directory: %w", err)
	}
	f, err := os.OpenFile(filepath.Clean(c.TranscriptPath()), os.O_CREATE|os.O_WRONLY|os.O_APPEND, filePerm)
	if err != nil {
		return nil, fmt.Errorf("open transcript: %w", err)
	}
	return &Transcript{file: f}, nil
}

// Add writes one record, stamped now unless it says when it happened.
func (t *Transcript) Add(r Record) error {
	if r.At.IsZero() {
		r.At = time.Now().UTC()
	}
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	_, err = t.file.Write(append(line, '\n'))
	return err
}

// Close closes the transcript.
func (t *Transcript) Close() error { return t.file.Close() }

// ReadTranscript calls visit with each record in order. A line that cannot be
// read is skipped.
func (c Chat) ReadTranscript(visit func(Record)) error {
	f, err := os.Open(filepath.Clean(c.TranscriptPath()))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	scanner := jsonlscan.New(f)
	for scanner.Scan() {
		var r Record
		if json.Unmarshal(scanner.Bytes(), &r) == nil && r.Kind != "" {
			visit(r)
		}
	}
	return scanner.Err()
}
