package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/recurser/bossalib/contract/plugin/agentruntime"
)

// titleCacheLimit bounds the memo map. One entry per live chat is the real
// population; the cap only stops a long-running plugin accumulating entries for
// transcripts of chats that no longer exist.
const titleCacheLimit = 512

// titleState is the accumulated result of scanning a transcript's title
// records, plus how far into the file the scan has got. It is the whole state
// needed to resume: a transcript only ever grows by appending, so the title
// after N more bytes is the old state advanced over just those bytes.
type titleState struct {
	// offset is the byte just past the last newline-terminated line consumed.
	offset int64
	// lines counts the lines consumed, for the first-user-message window.
	lines int

	customTitle      string
	renameSummary    string
	firstUserSummary string
}

// consume folds one JSONL line into the state. A line that is not valid JSON is
// skipped but still occupies a slot in the opening window, as it always has.
func (st *titleState) consume(lineBytes []byte) {
	i := st.lines
	st.lines++
	var line jsonlLine
	if err := json.Unmarshal(bytes.TrimSpace(lineBytes), &line); err != nil {
		return
	}
	if line.Type == "custom-title" {
		// Claude Code appends a fresh custom-title line on every explicit
		// rename and never writes an empty one, so keeping the last
		// non-empty value tracks the user's most recent chosen title.
		if t := agentruntime.TruncateSummary(agentruntime.FirstLine(agentruntime.StripXMLTags(line.CustomTitle))); t != "" {
			st.customTitle = t
		}
	}
	if line.Type == "summary" {
		if t := agentruntime.TruncateSummary(agentruntime.FirstLine(agentruntime.StripXMLTags(line.Summary))); t != "" {
			st.renameSummary = t
		}
	}
	if i < maxScanLines && line.Type == "user" && line.Message.Role == "user" && !line.IsMeta && st.firstUserSummary == "" {
		st.firstUserSummary = extractText(line.Message.Content)
	}
}

// result reports the title: the last explicit rename, else the first user
// message in the opening window.
func (st *titleState) result() (summary string, explicit bool) {
	if st.customTitle != "" {
		return st.customTitle, true
	}
	if st.renameSummary != "" {
		return st.renameSummary, true
	}
	return st.firstUserSummary, false
}

// advance reads f from st.offset to EOF, committing every complete line to st.
// A trailing fragment with no newline may be a line still being written, so it
// is folded into a throwaway copy for the returned result and left uncommitted:
// the next call re-reads it once it is complete.
func (st *titleState) advance(f *os.File) (summary string, explicit bool) {
	if _, err := f.Seek(st.offset, io.SeekStart); err != nil {
		return st.result()
	}
	reader := bufio.NewReader(f)
	for {
		lineBytes, err := reader.ReadBytes('\n')
		if err == nil {
			st.consume(lineBytes)
			st.offset += int64(len(lineBytes))
			continue
		}
		if len(lineBytes) == 0 {
			return st.result()
		}
		tentative := *st
		tentative.consume(lineBytes)
		return tentative.result()
	}
}

// parseSessionMeta scans a JSONL transcript to extract a title. It prefers the
// last Claude /rename summary line, falling back to the first user message in
// the bounded opening window. It reads the whole file; the daemon's per-tick
// path goes through titleProbe instead.
func parseSessionMeta(path string) (summary string, explicit bool) {
	// Clean last before the read: this ~/.claude/projects/<key>/<id>.jsonl path
	// is built by chatTitleInDir, which rejects traversal in the caller-supplied
	// session id before the join (G304).
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	var st titleState
	return st.advance(f)
}

// titleEntry is one transcript's resumable scan. Its own mutex serialises reads
// of that file without making other chats wait behind a large first parse.
type titleEntry struct {
	mu      sync.Mutex
	size    int64
	modTime time.Time
	state   titleState
}

// titleProbe memoizes per-transcript titles. The daemon asks for every live
// chat's title on each poll tick, and the title only changes when the
// transcript does, so a hit costs one stat and growth costs only the appended
// bytes. The zero value is ready to use.
type titleProbe struct {
	mu    sync.Mutex
	cache map[string]*titleEntry
}

func (p *titleProbe) entry(path string) *titleEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e, ok := p.cache[path]; ok {
		return e
	}
	if p.cache == nil {
		p.cache = make(map[string]*titleEntry, 16)
	}
	for len(p.cache) >= titleCacheLimit {
		for k := range p.cache { // map iteration order is unspecified: random victim
			delete(p.cache, k)
			break
		}
	}
	e := &titleEntry{}
	p.cache[path] = e
	return e
}

func (p *titleProbe) forget(path string) {
	p.mu.Lock()
	delete(p.cache, path)
	p.mu.Unlock()
}

// title returns the title for the transcript at path. Unchanged (size, mtime)
// answers from the memo; growth parses only the appended bytes; a shrink or an
// mtime change at the same size means the file was rewritten, so it rescans.
func (p *titleProbe) title(path string) (summary string, explicit bool) {
	cleaned := filepath.Clean(path)
	info, err := os.Stat(cleaned)
	if err != nil || info.IsDir() {
		p.forget(cleaned)
		return "", false
	}
	size, modTime := info.Size(), info.ModTime()

	e := p.entry(cleaned)
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.size == size && e.modTime.Equal(modTime) && e.size != 0 {
		return e.state.result()
	}
	if size < e.state.offset || (size == e.size && !e.modTime.Equal(modTime)) {
		e.state = titleState{}
	}

	f, err := os.Open(cleaned)
	if err != nil {
		e.size, e.modTime, e.state = 0, time.Time{}, titleState{}
		return "", false
	}
	defer func() { _ = f.Close() }()

	summary, explicit = e.state.advance(f)
	e.size, e.modTime = size, modTime
	return summary, explicit
}
