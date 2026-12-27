package client

import (
	"strconv"
	"sync"
	"time"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

// replyFlush is how long a reply's pieces are gathered before they are written,
// so a chat read elsewhere follows along without a line per word.
const replyFlush = 250 * time.Millisecond

// recorder writes what happens to the chat's transcript and shows it.
type recorder struct {
	transcript *state.Transcript
	show       func(state.Record)

	mu      sync.Mutex
	pending string
	message string
	replies int
	timer   *time.Timer
	err     error
}

// add records r after whatever the agent was still saying.
func (r *recorder) add(rec state.Record) {
	r.mu.Lock()
	r.flush()
	r.message = ""
	r.write(rec)
	r.mu.Unlock()
	r.show(rec)
}

// reply records the next piece of what the agent says. id names the message it
// belongs to, or is empty for an agent that does not name them.
func (r *recorder) reply(id, text string) {
	r.mu.Lock()
	if r.message == "" || (id != "" && id != r.message) {
		r.flush()
		r.replies++
		r.message = id
		if id == "" {
			r.message = "reply-" + strconv.Itoa(r.replies) + "-" + strconv.FormatInt(time.Now().UnixMilli(), 36)
		}
	}
	r.pending += text
	if r.timer == nil {
		r.timer = time.AfterFunc(replyFlush, func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.flush()
		})
	}
	rec := state.Record{Kind: state.RecordReply, Text: text, Message: r.message}
	r.mu.Unlock()
	r.show(rec)
}

func (r *recorder) flush() {
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	if r.pending == "" {
		return
	}
	r.write(state.Record{Kind: state.RecordReply, Text: r.pending, Message: r.message})
	r.pending = ""
}

func (r *recorder) write(rec state.Record) {
	if err := r.transcript.Add(rec); err != nil && r.err == nil {
		r.err = err
	}
}

func (r *recorder) close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flush()
	if err := r.transcript.Close(); err != nil {
		return err
	}
	return r.err
}
