package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/contract/plugin/claudetranscript"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

func fixturePath(name string) string {
	return filepath.Join("testdata", "progress", name)
}

// TestReadProgressTailPhaseMapping pins the transcript-tail → phase mapping the
// daemon thresholds on. The trailing-tool_result row is the regression case:
// it reproduces the shape observed on 2026-08-03 (a tool_result followed by
// nothing at all while the spinner kept animating) and must report
// AWAITING_MODEL carrying the tool_result's own timestamp.
func TestReadProgressTailPhaseMapping(t *testing.T) {
	tests := []struct {
		name      string
		fixture   string
		wantPhase bossanovav1.AgentProgressPhase
		wantKnown bool
		wantTS    string
		// wantAskedTS is lastAssistantMessageAt: the last semantic record's own
		// time when the agent wrote it, empty when a user record is last.
		wantAskedTS string
	}{
		{
			name:      "trailing tool_result means the agent owes an assistant message",
			fixture:   "trailing_tool_result.jsonl",
			wantPhase: bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL,
			wantKnown: true,
			wantTS:    "2026-08-03T15:12:38.921Z",
		},
		{
			name:        "trailing tool_use means a tool is still executing",
			fixture:     "trailing_tool_use.jsonl",
			wantPhase:   bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_EXECUTING_TOOL,
			wantKnown:   true,
			wantTS:      "2026-08-03T15:11:09.507Z",
			wantAskedTS: "2026-08-03T15:11:09.507Z",
		},
		{
			name:        "trailing assistant text means the turn is complete",
			fixture:     "trailing_assistant_text.jsonl",
			wantPhase:   bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_IDLE,
			wantKnown:   true,
			wantTS:      "2026-08-03T15:11:41.002Z",
			wantAskedTS: "2026-08-03T15:11:41.002Z",
		},
		{
			name:      "truncated final line falls back to the last complete record",
			fixture:   "truncated_final_line.jsonl",
			wantPhase: bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL,
			wantKnown: true,
			wantTS:    "2026-08-03T15:12:38.921Z",
		},
		{
			// The recall regression. Real transcripts almost never end on a
			// semantic record — `…assistant, system, last-prompt` is the most
			// common tail by a wide margin — so a walk that stopped at the
			// first bookkeeping line would answer known=false for most live
			// chats and the detector would never fire in production. The phase
			// must still come from the tool_result behind the bookkeeping.
			name:      "bookkeeping tail is walked past to the last semantic record",
			fixture:   "trailing_bookkeeping.jsonl",
			wantPhase: bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL,
			wantKnown: true,
			// The trailing `system` write is newer than the tool_result and is
			// itself evidence the process is alive, so it carries the liveness
			// timestamp.
			wantTS: "2026-08-03T15:12:39.100Z",
		},
		{
			// last-prompt / mode / permission-mode carry no timestamp at all in
			// real transcripts, so the semantic record's own timestamp has to
			// survive them rather than being lost.
			name:        "untimestamped bookkeeping keeps the semantic timestamp",
			fixture:     "untimestamped_bookkeeping.jsonl",
			wantPhase:   bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_EXECUTING_TOOL,
			wantKnown:   true,
			wantTS:      "2026-08-03T15:11:09.507Z",
			wantAskedTS: "2026-08-03T15:11:09.507Z",
		},
		{
			// The false-positive guard. Records still landing after the last
			// semantic one show the process is alive while that record ages
			// past the AWAITING_MODEL threshold, so the newest write wins.
			name:      "bookkeeping still landing keeps the chat off the stall threshold",
			fixture:   "bookkeeping_still_writing.jsonl",
			wantPhase: bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL,
			wantKnown: true,
			wantTS:    "2026-08-03T15:40:00.000Z",
		},
		{
			// The question regression from #3329's verdict. Claude keeps writing
			// pr-link and away_summary records while a question waits. They keep
			// the chat alive for the stall detector, so lastProgressAt follows
			// them, but the question stays dated from the turn that asked it.
			name:        "a waiting question keeps its ask time under later bookkeeping",
			fixture:     "question_then_bookkeeping.jsonl",
			wantPhase:   bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_IDLE,
			wantKnown:   true,
			wantTS:      "2026-10-19T10:20:46.531Z",
			wantAskedTS: "2026-10-19T10:15:46.531Z",
		},
		{
			name:        "an AskUserQuestion call keeps its ask time under later bookkeeping",
			fixture:     "ask_user_question_then_bookkeeping.jsonl",
			wantPhase:   bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_EXECUTING_TOOL,
			wantKnown:   true,
			wantTS:      "2026-10-19T10:20:46.531Z",
			wantAskedTS: "2026-10-19T10:15:46.531Z",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readProgressTail(fixturePath(tt.fixture))
			if err != nil {
				t.Fatalf("readProgressTail returned an error for a readable fixture: %v", err)
			}
			if got.known != tt.wantKnown {
				t.Fatalf("known = %v, want %v", got.known, tt.wantKnown)
			}
			if got.phase != tt.wantPhase {
				t.Errorf("phase = %v, want %v", got.phase, tt.wantPhase)
			}
			if !tt.wantKnown {
				if !got.lastProgressAt.IsZero() || !got.lastAssistantMessageAt.IsZero() {
					t.Errorf("lastProgressAt = %v, lastAssistantMessageAt = %v, want both zero when known=false", got.lastProgressAt, got.lastAssistantMessageAt)
				}
				return
			}
			want, err := time.Parse(time.RFC3339Nano, tt.wantTS)
			if err != nil {
				t.Fatalf("bad want timestamp: %v", err)
			}
			if !got.lastProgressAt.Equal(want) {
				t.Errorf("lastProgressAt = %v, want %v", got.lastProgressAt, want)
			}
			var wantAsked time.Time
			if tt.wantAskedTS != "" {
				if wantAsked, err = time.Parse(time.RFC3339Nano, tt.wantAskedTS); err != nil {
					t.Fatalf("bad want asked timestamp: %v", err)
				}
			}
			if !got.lastAssistantMessageAt.Equal(wantAsked) {
				t.Errorf("lastAssistantMessageAt = %v, want %v", got.lastAssistantMessageAt, wantAsked)
			}
		})
	}
}

// TestReadProgressTailWalksPastUnlistedRecordTypes pins the probe against the
// record types Claude keeps adding. Only user, assistant and api-request
// records say what the agent is doing; every other type is walked past, so a
// new one can never blind the probe again. The four real types below are
// synthesised with the shape Claude writes (cost-state, atis-latch and
// api-request-blob carry no timestamp; api-request does), and foo-bar stands in
// for whatever Claude adds next.
func TestReadProgressTailWalksPastUnlistedRecordTypes(t *testing.T) {
	const (
		prompt     = `{"type":"user","timestamp":"2026-10-19T10:00:00.000Z","message":{"role":"user","content":"run the build"}}` + "\n"
		toolUse    = `{"type":"assistant","timestamp":"2026-10-19T10:00:05.000Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_01A","name":"Bash","input":{"command":"make build"}}]}}` + "\n"
		toolResult = `{"type":"user","timestamp":"2026-10-19T10:01:00.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_01A","content":"build ok"}]}}` + "\n"
		answer     = `{"type":"assistant","timestamp":"2026-10-19T10:00:30.000Z","message":{"role":"assistant","content":[{"type":"text","text":"Done."}]}}` + "\n"

		costState  = `{"type":"cost-state","sessionId":"s1","totalCostUSD":0.5,"totalAPIDuration":1000,"totalAPIDurationWithoutRetries":1000,"totalToolDuration":10,"totalLinesAdded":1,"totalLinesRemoved":0,"totalDuration":2000,"startTime":1792404000000,"modelUsage":{},"hasUnknownModelCost":false}` + "\n"
		atisLatch  = `{"type":"atis-latch","atis":"","sessionId":"s1"}` + "\n"
		blob       = `{"type":"api-request-blob","sessionId":"s1","hash":"h1","message":{"role":"user","content":[{"type":"text","text":"x"}]}}` + "\n"
		apiRequest = `{"type":"api-request","sessionId":"s1","id":"r1","timestamp":"2026-10-19T10:01:00.040Z","version":"2.9.0","querySource":"repl_main_thread","shapeHash":"h2","params":{"model":"m","max_tokens":1},"keep":1,"tail":[],"cacheControl":[],"requestDigest":"h3"}` + "\n"
		thinking   = `{"type":"assistant","timestamp":"2026-10-19T10:01:04.000Z","message":{"role":"assistant","content":[{"type":"thinking","thinking":""}]}}` + "\n"
		fooBar     = `{"type":"foo-bar","sessionId":"s1","timestamp":"2026-10-19T10:01:30.000Z"}` + "\n"
		fooBarNoTS = `{"type":"foo-bar","sessionId":"s1"}` + "\n"
		// Written after prompt but dated 23 minutes before it, a shape seen in
		// a real transcript.
		earlierAttachment = `{"type":"attachment","sessionId":"s1","timestamp":"2026-10-19T09:37:00.000Z","attachment":{"type":"file","filename":"notes.md"}}` + "\n"
	)
	const (
		awaiting  = bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL
		idle      = bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_IDLE
		liveTurn  = prompt + toolUse + toolResult
		doneTurn  = prompt + answer
		resultTS  = "2026-10-19T10:01:00.000Z"
		answerTS  = "2026-10-19T10:00:30.000Z"
		requestTS = "2026-10-19T10:01:00.040Z"
	)

	tests := []struct {
		name      string
		content   string
		wantPhase bossanovav1.AgentProgressPhase
		wantTS    string
		// wantAskedTS is lastAssistantMessageAt, empty when a user or
		// api-request record is the last semantic one.
		wantAskedTS string
	}{
		{name: "live turn ending in cost-state", content: liveTurn + costState, wantPhase: awaiting, wantTS: resultTS},
		{name: "live turn ending in atis-latch", content: liveTurn + atisLatch, wantPhase: awaiting, wantTS: resultTS},
		{name: "live turn ending in api-request-blob", content: liveTurn + blob, wantPhase: awaiting, wantTS: resultTS},
		{
			// The shape every live turn writes after a tool result. The request
			// is in flight from its own timestamp, so a model that never answers
			// is measured from the moment it was asked.
			name: "live turn ending in api-request", content: liveTurn + blob + apiRequest,
			wantPhase: awaiting, wantTS: requestTS,
		},
		{
			// A thinking block is the model answering. If the stream dies after
			// it, the agent still owes the rest of the message.
			name: "live turn ending in a thinking-only block", content: liveTurn + blob + apiRequest + thinking,
			wantPhase: awaiting, wantTS: "2026-10-19T10:01:04.000Z",
		},
		{
			name: "live turn ending in an unknown future type", content: liveTurn + blob + apiRequest + fooBar,
			wantPhase: awaiting, wantTS: "2026-10-19T10:01:30.000Z",
		},
		{name: "finished turn ending in cost-state", content: doneTurn + costState, wantPhase: idle, wantTS: answerTS, wantAskedTS: answerTS},
		{name: "finished turn ending in atis-latch", content: doneTurn + atisLatch, wantPhase: idle, wantTS: answerTS, wantAskedTS: answerTS},
		{name: "finished turn ending in api-request-blob", content: doneTurn + blob, wantPhase: idle, wantTS: answerTS, wantAskedTS: answerTS},
		{
			// Claude sends a request after a finished answer only to start a new
			// one, for a queued prompt or a blocking Stop hook. The agent owes
			// that answer.
			name: "finished turn followed by api-request starts a new request", content: doneTurn + blob + apiRequest,
			wantPhase: awaiting, wantTS: requestTS,
		},
		{
			// Dated from the attachment, a turn that just started would read
			// as 23 minutes without progress and stalled at once.
			name: "a later record dated before the prompt does not move progress earlier", content: prompt + earlierAttachment + costState,
			wantPhase: awaiting, wantTS: "2026-10-19T10:00:00.000Z",
		},
		{
			name: "finished turn ending in an untimestamped unknown type", content: doneTurn + fooBarNoTS + costState,
			wantPhase: idle, wantTS: answerTS, wantAskedTS: answerTS,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "transcript.jsonl")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := readProgressTail(path)
			if err != nil {
				t.Fatalf("readProgressTail: %v", err)
			}
			if !got.known {
				t.Fatal("known = false, want true: an unlisted record type blinded the probe")
			}
			if got.phase != tt.wantPhase {
				t.Errorf("phase = %v, want %v", got.phase, tt.wantPhase)
			}
			want, err := time.Parse(time.RFC3339Nano, tt.wantTS)
			if err != nil {
				t.Fatal(err)
			}
			if !got.lastProgressAt.Equal(want) {
				t.Errorf("lastProgressAt = %v, want %v", got.lastProgressAt, want)
			}
			var wantAsked time.Time
			if tt.wantAskedTS != "" {
				if wantAsked, err = time.Parse(time.RFC3339Nano, tt.wantAskedTS); err != nil {
					t.Fatal(err)
				}
			}
			if !got.lastAssistantMessageAt.Equal(wantAsked) {
				t.Errorf("lastAssistantMessageAt = %v, want %v", got.lastAssistantMessageAt, wantAsked)
			}
		})
	}
}

// TestReadProgressTailFailsOpen asserts the open direction by name: every
// unreadable shape must yield known=false so the daemon raises NOTHING. A
// false "your session is dead" banner is worse than a missed detection.
func TestReadProgressTailFailsOpen(t *testing.T) {
	dir := t.TempDir()

	empty := filepath.Join(dir, "empty.jsonl")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	blankLines := filepath.Join(dir, "blank.jsonl")
	if err := os.WriteFile(blankLines, []byte("\n\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	noTimestamp := filepath.Join(dir, "no_ts.jsonl")
	if err := os.WriteFile(noTimestamp, []byte(`{"type":"assistant","message":{"role":"assistant","content":"hi"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	onlyTruncated := filepath.Join(dir, "only_truncated.jsonl")
	if err := os.WriteFile(onlyTruncated, []byte(`{"type":"assis`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Bookkeeping and unknown records are walked past, but a window containing
	// NOTHING else must not be answered from — skipping them may never turn
	// into inventing a phase.
	onlyBookkeeping := filepath.Join(dir, "only_bookkeeping.jsonl")
	if err := os.WriteFile(onlyBookkeeping, []byte(
		`{"type":"system","timestamp":"2026-08-03T15:12:39.100Z","content":"hook ok"}`+"\n"+
			`{"type":"foo-bar","timestamp":"2026-08-03T15:12:40.000Z"}`+"\n"+
			`{"type":"last-prompt","prompt":"go"}`+"\n"+
			`{"type":"cost-state","sessionId":"s1","totalCostUSD":0.5}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// wantErr separates the two kinds of fail-open answer. A read failure says
	// nothing about the file's CONTENT, so the caller must not memoize it; an
	// unclassifiable-but-read file is a property of the bytes and is cacheable.
	tests := []struct {
		name    string
		path    string
		wantErr bool
	}{
		{name: "absent transcript", path: filepath.Join(dir, "does-not-exist.jsonl"), wantErr: true},
		{name: "empty transcript", path: empty, wantErr: true},
		{name: "blank lines only", path: blankLines},
		{name: "record without a parsable timestamp", path: noTimestamp},
		{name: "every line truncated", path: onlyTruncated},
		{name: "path is a directory", path: dir, wantErr: true},
		{name: "bookkeeping records only", path: onlyBookkeeping},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readProgressTail(tt.path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tt.wantErr)
			}
			if got.known {
				t.Fatalf("known = true, want false (fail open) for %s", tt.name)
			}
			if got.phase != bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_UNKNOWN {
				t.Errorf("phase = %v, want UNKNOWN", got.phase)
			}
			if !got.lastProgressAt.IsZero() {
				t.Errorf("lastProgressAt = %v, want zero (never fabricate one)", got.lastProgressAt)
			}
		})
	}
}

// TestReadProgressTailUnterminatedFinalRecord covers the mid-write read where
// the partial final record carries no trailing newline at all.
func TestReadProgressTailUnterminatedFinalRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "partial.jsonl")
	content := `{"type":"user","timestamp":"2026-08-03T15:12:38.921Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}` + "\n" +
		`{"type":"assistant","timestamp":"2026-08-03T15:12:40.0`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readProgressTail(path)
	if err != nil {
		t.Fatalf("readProgressTail: %v", err)
	}
	if !got.known {
		t.Fatal("known = false, want true (last complete record is usable)")
	}
	if got.phase != bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL {
		t.Errorf("phase = %v, want AWAITING_MODEL", got.phase)
	}
}

// TestReadProgressTailReadsOnlyTheTail proves the probe never depends on the
// head of the file: a transcript whose leading records exceed the tail window
// is still classified from its final record.
func TestReadProgressTailReadsOnlyTheTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	filler := `{"type":"assistant","timestamp":"2026-08-03T14:00:00.000Z","message":{"role":"assistant","content":[{"type":"text","text":"` +
		"padpadpadpadpadpadpadpadpadpadpadpadpadpadpadpadpadpadpadpad" + `"}]}}` + "\n"
	for written := 0; written < progressTailSize*2; written += len(filler) {
		if _, err := f.WriteString(filler); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.WriteString(`{"type":"user","timestamp":"2026-08-03T15:12:38.921Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}` + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	got, err := readProgressTail(path)
	if err != nil {
		t.Fatalf("readProgressTail: %v", err)
	}
	if !got.known {
		t.Fatal("known = false, want true")
	}
	if got.phase != bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL {
		t.Errorf("phase = %v, want AWAITING_MODEL", got.phase)
	}
}

// TestProgressProbeMemoizesUnchangedTranscript proves the stat-first memo: the
// probe is called on the daemon's 3 s tick for every chat, so an unchanged
// (size, mtime) must NOT re-read the file. Rewriting the content in place
// while restoring size and mtime makes a re-read observable — a cache miss
// would report the new phase.
func TestProgressProbeMemoizesUnchangedTranscript(t *testing.T) {
	path := filepath.Join(t.TempDir(), "memo.jsonl")
	toolResult := `{"type":"user","timestamp":"2026-08-03T15:12:38.921Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"aa"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(toolResult), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	var probe progressProbe
	if got := probe.snapshot(path); got.phase != bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL {
		t.Fatalf("first probe phase = %v, want AWAITING_MODEL", got.phase)
	}

	// Same byte length, different trailing record — then restore the mtime.
	// The id is padded purely so this record is byte-for-byte the same length as
	// toolResult above; the guard below fails loudly if that ever drifts.
	toolUse := `{"type":"assistant","timestamp":"2026-08-03T15:12:38.921Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1abc","name":"Bash"}]}}` + "\n"
	if len(toolUse) != len(toolResult) {
		t.Fatalf("fixture lengths differ (%d vs %d); the memo test needs an equal-size rewrite", len(toolUse), len(toolResult))
	}
	if err := os.WriteFile(path, []byte(toolUse), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}

	if got := probe.snapshot(path); got.phase != bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL {
		t.Errorf("phase after in-place rewrite = %v, want the memoized AWAITING_MODEL (the probe re-read an unchanged file)", got.phase)
	}

	// Growing the file must invalidate the memo.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"type":"assistant","timestamp":"2026-08-03T15:13:00.000Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t2","name":"Bash"}]}}` + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if got := probe.snapshot(path); got.phase != bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_EXECUTING_TOOL {
		t.Errorf("phase after append = %v, want EXECUTING_TOOL", got.phase)
	}
}

// TestProgressProbeEvictsOneEntryAtTheCap proves the memo degrades gracefully
// at its bound instead of falling off a cliff. Dropping the map wholesale would
// make a daemon sitting just above the cap re-read and re-parse EVERY
// transcript on every 3 s tick — the memo would be worse than useless at
// exactly the scale it exists for. Random single eviction keeps the rest.
func TestProgressProbeEvictsOneEntryAtTheCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capped.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"user","timestamp":"2026-08-03T15:12:38.921Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"aa"}]}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Fill the memo to exactly its cap with entries for paths that no longer
	// exist, the way a long-lived daemon accumulates dead chats.
	probe := progressProbe{cache: make(map[string]progressCacheEntry, progressCacheLimit)}
	for i := range progressCacheLimit {
		probe.cache[fmt.Sprintf("/gone/%d.jsonl", i)] = progressCacheEntry{size: 1}
	}

	if got := probe.snapshot(path); got.phase != bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL {
		t.Fatalf("phase at the cap = %v, want AWAITING_MODEL", got.phase)
	}
	if got := len(probe.cache); got != progressCacheLimit {
		t.Fatalf("cache size after insert at the cap = %d, want %d (one evicted, one added)", got, progressCacheLimit)
	}
	if _, ok := probe.cache[path]; !ok {
		t.Fatal("the freshly probed transcript is not memoized")
	}
}

// TestProgressProbeDoesNotCacheReadFailures pins the difference between the two
// fail-open answers. A transient read failure (EACCES here; EMFILE and a
// transport hiccup on a networked home are the same shape) says nothing about
// the transcript's CONTENT, so memoizing it against the unchanged (size, mtime)
// would be self-defeating: in the stall this probe exists to detect the file
// never moves again, so a single failed open would suppress the detection for
// the life of the daemon. A content-derived unknown is a property of the bytes
// and must stay cacheable — otherwise every unclassifiable transcript is
// re-read and re-parsed on every 3 s tick.
func TestProgressProbeDoesNotCacheReadFailures(t *testing.T) {
	const classifiable = `{"type":"user","timestamp":"2026-08-03T15:12:38.921Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"aa"}]}}` + "\n"
	// Read fine, but the semantic record has no timestamp to answer with.
	const unclassifiable = `{"type":"user","message":{"role":"user","content":"hi"}}` + "\n"

	tests := []struct {
		name string
		// content is the transcript the probe first sees.
		content string
		// breaks makes that first read fail and returns the repair that undoes
		// it WITHOUT touching size or mtime, so the memo key is identical either
		// side of it. nil means nothing is broken.
		breaks func(t *testing.T, path string) (repair func())
		// wantCached is whether the first probe may memoize its answer.
		wantCached bool
		// wantKnownAfterRepair is what the second probe must report once the
		// transient failure has cleared.
		wantKnownAfterRepair bool
	}{
		{
			name:    "transient read failure is not memoized",
			content: classifiable,
			breaks: func(t *testing.T, path string) func() {
				t.Helper()
				if os.Geteuid() == 0 {
					t.Skip("running as root: file permissions do not deny reads")
				}
				if err := os.Chmod(path, 0o000); err != nil {
					t.Fatal(err)
				}
				return func() {
					// chmod moves ctime, never mtime or size — the probe's memo
					// key is byte-identical to the failed read's.
					if err := os.Chmod(path, 0o600); err != nil {
						t.Fatal(err)
					}
				}
			},
			wantCached:           false,
			wantKnownAfterRepair: true,
		},
		{
			name:                 "content-derived unknown stays memoized",
			content:              unclassifiable,
			wantCached:           true,
			wantKnownAfterRepair: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "probe.jsonl")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}

			repair := func() {}
			if tt.breaks != nil {
				repair = tt.breaks(t, path)
			}

			var probe progressProbe
			if got := probe.snapshot(path); got.known {
				t.Fatalf("first probe known = true, want false (fail open)")
			}
			if _, cached := probe.cache[path]; cached != tt.wantCached {
				t.Errorf("memoized after the first probe = %v, want %v", cached, tt.wantCached)
			}

			repair()

			after, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
				t.Fatalf("the repair moved the memo key (size %d→%d, mtime %v→%v); the test would prove nothing",
					before.Size(), after.Size(), before.ModTime(), after.ModTime())
			}

			got := probe.snapshot(path)
			if got.known != tt.wantKnownAfterRepair {
				t.Fatalf("second probe known = %v, want %v", got.known, tt.wantKnownAfterRepair)
			}
			if tt.wantKnownAfterRepair && got.phase != bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL {
				t.Errorf("second probe phase = %v, want AWAITING_MODEL (the real classification)", got.phase)
			}
		})
	}
}

// TestProgressProbeForgetsVanishedTranscript makes sure a deleted transcript
// does not keep serving a stale memoized snapshot.
func TestProgressProbeForgetsVanishedTranscript(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gone.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"user","timestamp":"2026-08-03T15:12:38.921Z","message":{"role":"user","content":"hi"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var probe progressProbe
	if got := probe.snapshot(path); !got.known {
		t.Fatal("first probe known = false, want true")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := probe.snapshot(path); got.known {
		t.Error("known = true after the transcript vanished, want false")
	}
}

func TestProbeProgressLiveness_ViaServer(t *testing.T) {
	work := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)

	dir := filepath.Join(home, ".claude", "projects", claudetranscript.ProjectKey(work))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(fixturePath("trailing_tool_result.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "0199a3c1-7b2e-7d40-9c55-1a2b3c4d5e6f.jsonl"), src, 0o600); err != nil {
		t.Fatal(err)
	}

	srv := &Server{logger: zerolog.Nop()}
	resp, err := srv.ProbeProgressLiveness(context.Background(), &bossanovav1.ProbeProgressLivenessRequest{
		WorkDir:        work,
		AgentSessionId: "0199a3c1-7b2e-7d40-9c55-1a2b3c4d5e6f",
	})
	if err != nil {
		t.Fatalf("ProbeProgressLiveness: %v", err)
	}
	if !resp.IsKnown {
		t.Fatal("IsKnown = false, want true")
	}
	if resp.Phase != bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_AWAITING_MODEL {
		t.Errorf("Phase = %v, want AWAITING_MODEL", resp.Phase)
	}
	want, err := time.Parse(time.RFC3339Nano, "2026-08-03T15:12:38.921Z")
	if err != nil {
		t.Fatal(err)
	}
	if resp.LastProgressAt == nil {
		t.Fatal("LastProgressAt = nil, want the tool_result's own timestamp")
	}
	if !resp.LastProgressAt.AsTime().Equal(want) {
		t.Errorf("LastProgressAt = %v, want %v", resp.LastProgressAt.AsTime(), want)
	}
	if resp.LastAssistantMessageAt != nil {
		t.Errorf("LastAssistantMessageAt = %v, want absent when a tool_result is the last semantic record", resp.LastAssistantMessageAt.AsTime())
	}
}

// TestProbeProgressLiveness_ViaServerDatesAQuestionFromItsAsk serves a question
// followed by a pr-link record three minutes later and an away_summary five
// minutes later. The answer the daemon dates the question from stays at the
// ask, while the liveness time follows the newest write.
func TestProbeProgressLiveness_ViaServerDatesAQuestionFromItsAsk(t *testing.T) {
	work := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".claude", "projects", claudetranscript.ProjectKey(work))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const id = "0199a3c1-7b2e-7d40-9c55-1a2b3c4d5e6f"
	srv := &Server{logger: zerolog.Nop()}
	for _, fixture := range []string{"question_then_bookkeeping.jsonl", "ask_user_question_then_bookkeeping.jsonl"} {
		src, err := os.ReadFile(fixturePath(fixture))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), src, 0o600); err != nil {
			t.Fatal(err)
		}
		resp, err := srv.ProbeProgressLiveness(context.Background(), &bossanovav1.ProbeProgressLivenessRequest{WorkDir: work, AgentSessionId: id})
		if err != nil {
			t.Fatalf("%s: ProbeProgressLiveness: %v", fixture, err)
		}
		asked := time.Date(2026, 10, 19, 10, 15, 46, 531_000_000, time.UTC)
		if got := resp.GetLastAssistantMessageAt(); got == nil || !got.AsTime().Equal(asked) {
			t.Errorf("%s: LastAssistantMessageAt = %v, want the ask at %v", fixture, got.AsTime(), asked)
		}
		if got, want := resp.GetLastProgressAt().AsTime(), asked.Add(5*time.Minute); !resp.GetIsKnown() || !got.Equal(want) {
			t.Errorf("%s: LastProgressAt = %v known %v, want the away_summary at %v", fixture, got, resp.GetIsKnown(), want)
		}
	}
}

// TestProbeProgressLiveness_ViaServerFailsOpen asserts fail-open at the RPC
// boundary: a missing transcript and a traversal-rejected session id both
// return known=false with no error and no timestamp.
func TestProbeProgressLiveness_ViaServerFailsOpen(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	work := t.TempDir()
	srv := &Server{logger: zerolog.Nop()}

	for _, sessionID := range []string{"noexist", "../../etc/passwd"} {
		resp, err := srv.ProbeProgressLiveness(context.Background(), &bossanovav1.ProbeProgressLivenessRequest{
			WorkDir:        work,
			AgentSessionId: sessionID,
		})
		if err != nil {
			t.Fatalf("ProbeProgressLiveness(%q) should not error: %v", sessionID, err)
		}
		if resp.IsKnown {
			t.Errorf("IsKnown = true for %q, want false", sessionID)
		}
		if resp.LastProgressAt != nil {
			t.Errorf("LastProgressAt = %v for %q, want nil", resp.LastProgressAt, sessionID)
		}
		if resp.Phase != bossanovav1.AgentProgressPhase_AGENT_PROGRESS_PHASE_UNKNOWN {
			t.Errorf("Phase = %v for %q, want UNKNOWN", resp.Phase, sessionID)
		}
	}
}
