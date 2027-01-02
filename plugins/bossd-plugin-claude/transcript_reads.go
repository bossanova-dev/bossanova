package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/recurser/bossalib/contract/plugin/agentturns"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// An open chat is read every few seconds, and a long chat's transcript is tens
// of megabytes, so reading the whole file each time costs most of a second per
// read. These reads keep what they parsed and add only the lines written since.

const (
	// activityKept is how many of a chat's newest messages stay in memory. A
	// read that asks for more, or for all, reads the whole file.
	activityKept = 1000
	// activityReadsLimit bounds the chats kept; the one read longest ago goes first.
	activityReadsLimit = 32
	// activityMarkBytes is how much of the text before the read position must
	// still be there for the file to count as the same one, only longer.
	activityMarkBytes = 256
)

// activityReads keeps each chat's parsed transcript. The zero value is ready to use.
type activityReads struct {
	mu    sync.Mutex
	chats map[string]*activityRead
}

type activityRead struct {
	// usedAt is guarded by activityReads.mu, the rest by mu.
	usedAt time.Time

	mu       sync.Mutex
	activity *activity
	file     os.FileInfo
	offset   int64
	mark     []byte
	// final is the last assistant text seen before older messages were dropped.
	final string
	// older folds the messages dropped, so that a chat of many agents still has
	// what its person wrote long ago.
	older agentturns.Folder
}

// read answers what readActivity does, from memory and the lines added since.
func (r *activityReads) read(path string, req *bossanovav1.ReadTranscriptRequest) (transcriptRead, error) {
	workDir := req.GetWorkDir()
	if most := req.GetMaxMessages(); most <= 0 || most > activityKept {
		return readActivity(path, req)
	}
	key := path + "\x00" + workDir
	chat := r.chat(key)
	chat.mu.Lock()
	defer chat.mu.Unlock()
	if err := chat.catchUp(path, workDir); err != nil {
		chat.activity = nil
		r.forget(key)
		if os.IsNotExist(err) {
			return transcriptRead{}, nil
		}
		return transcriptRead{exists: true}, err
	}
	if id := req.GetAgentTurnsId(); id != "" && chat.older.Holds(id) {
		return readActivity(path, req)
	}
	read := transcriptRead{exists: true}
	_, read.final = tailTranscript(chat.activity.messages, 0)
	if read.final == "" {
		read.final = chat.final
	}
	read.Read = chat.older.Answer(chat.activity.messages, req)
	// A later line can change a message already read, such as a step's result.
	messages := make([]*bossanovav1.ChatMessage, len(read.Messages))
	for i, m := range read.Messages {
		messages[i] = proto.CloneOf(m)
	}
	read.Messages = messages
	return read, nil
}

func (r *activityReads) chat(key string) *activityRead {
	r.mu.Lock()
	defer r.mu.Unlock()
	chat, ok := r.chats[key]
	if !ok {
		if r.chats == nil {
			r.chats = make(map[string]*activityRead)
		}
		if len(r.chats) >= activityReadsLimit {
			oldest := ""
			for k, c := range r.chats {
				if oldest == "" || c.usedAt.Before(r.chats[oldest].usedAt) {
					oldest = k
				}
			}
			delete(r.chats, oldest)
		}
		chat = &activityRead{}
		r.chats[key] = chat
	}
	chat.usedAt = time.Now()
	return chat
}

func (r *activityReads) forget(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.chats, key)
}

// catchUp parses the lines written since the last read, or the whole file when
// it is not the one read before.
func (c *activityRead) catchUp(path, workDir string) error {
	// Clean last before the read: path is built by transcriptPath, which
	// rejects traversal in the caller-supplied session id (G304).
	cleaned := filepath.Clean(path)
	f, err := os.Open(cleaned)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if c.activity == nil || !os.SameFile(c.file, info) || !c.isUnchanged(f) {
		c.activity = &activity{workDir: workDir, calls: map[string]openCall{}}
		c.offset, c.mark, c.final, c.older = 0, nil, "", agentturns.Folder{}
	}
	c.file = info
	if _, err := f.Seek(c.offset, io.SeekStart); err != nil {
		return err
	}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, transcriptScanInitialBytes), transcriptScanMaxBytes)
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		advance, line, err := bufio.ScanLines(data, atEOF)
		// The agent may be halfway through its last line, which the next read has whole.
		if atEOF && advance > 0 && data[advance-1] != '\n' && !json.Valid(line) {
			return 0, nil, bufio.ErrFinalToken
		}
		c.offset += int64(advance)
		return advance, line, err
	})
	line := 0
	for scanner.Scan() {
		line++
		c.activity.add(scanner.Bytes())
		c.drop()
	}
	if err := classifyTranscriptScanErr(scanner.Err(), cleaned, line); err != nil {
		return err
	}
	c.mark = make([]byte, min(c.offset, activityMarkBytes))
	_, err = f.ReadAt(c.mark, c.offset-int64(len(c.mark)))
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return err
}

// isUnchanged reports whether what was read last time still ends where it did.
func (c *activityRead) isUnchanged(f *os.File) bool {
	now := make([]byte, len(c.mark))
	n, err := f.ReadAt(now, c.offset-int64(len(c.mark)))
	return n == len(now) && (err == nil || errors.Is(err, io.EOF)) && bytes.Equal(now, c.mark)
}

// drop lets go of messages older than any read here answers with.
func (c *activityRead) drop() {
	all := c.activity.messages
	if len(all) < 2*activityKept {
		return
	}
	if _, final := tailTranscript(all, 0); final != "" {
		c.final = final
	}
	for _, m := range all[:len(all)-activityKept] {
		c.older.Add(m)
	}
	c.older.Trim(activityKept)
	c.activity.messages = append([]*bossanovav1.ChatMessage(nil), all[len(all)-activityKept:]...)
}
