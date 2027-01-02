// Package claude provides helpers for reading Claude Code project data.
package agent

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/recurser/bossalib/contract/plugin/claudetranscript"
	"github.com/recurser/bossalib/contract/plugin/userturn"
)

const maxScanLines = 50
const maxSummaryLen = 80

// Claude transcript JSONL line limits (BOS-1281).
//
// titleScanInitialBytes is what bufio allocates up front; titleScanMaxBytes is
// the ceiling it may GROW to. Splitting them matters: the previous code passed
// 256 KiB for both, so every scan paid the ceiling eagerly and a line one byte
// over it failed. bufio only grows to what a line actually needs, so raising
// the ceiling raises a bound, not a steady-state cost.
//
// Scanning only the first maxScanLines is no protection here — it is the
// opposite. An oversized FIRST line kills the read before any title can be
// found, and a Claude session that opens with a large pasted prompt or an
// inlined tool result does exactly that.
//
// 256 KiB was too small in practice, not in theory: a single entry carrying an
// inlined tool result was observed at roughly 742 KiB. 8 MiB is ~11x that
// observed maximum — chosen against the measurement rather than picked round,
// since a ceiling raised without a named reason is the same defect one order of
// magnitude later. The same budget the claude runner's transcript ceiling and
// lib/bossalib/contract/plugin/jsonlscan — which the codex runner reads through since
// BOS-1297 — are sized against: same family of JSONL, and a divergent cap is
// this defect reappearing at a different call site. That path now SKIPS and
// counts a record past the budget instead of failing the read; this one still
// fails, so adopting jsonlscan here is follow-up work.
const (
	titleScanInitialBytes = 64 * 1024
	titleScanMaxBytes     = 8 * 1024 * 1024
)

// ellipsis is the house truncation marker (U+2026). It is 3 bytes in UTF-8,
// which is why the byte budget above still reserves 3 for it.
const ellipsis = "…"

// ChatTitle reads the JSONL file for the given Claude session and returns
// the first user message as a title. Returns "" if the file doesn't exist
// or no user message is found.
func ChatTitle(worktreePath, agentSessionID string) string {
	path, err := claudetranscript.Path(worktreePath, agentSessionID)
	if err != nil {
		return ""
	}
	return chatTitleInDir(filepath.Dir(path), agentSessionID)
}

// chatTitleInDir reads the JSONL file for a Claude session from a specific
// directory. Used by ChatTitle and useful for testing.
func chatTitleInDir(projectDir, agentSessionID string) string {
	path := filepath.Join(projectDir, agentSessionID+".jsonl")
	_, summary := parseSessionMeta(path)
	return summary
}

// TranscriptAbsentOrEmpty reports whether a chat's Claude transcript is safe to
// treat as a never-used orphan — i.e. whether auto-deleting the chat row would
// destroy no history. It returns true ONLY when the transcript path resolves
// and the file is affirmatively absent or a zero-length regular file.
//
// Any ambiguity returns false so a transient failure can never trigger a
// destructive delete: an unresolvable home dir, a stat error other than
// not-exist (permissions, an unreadable parent dir), a directory at the path,
// or a non-empty file all mean "keep the chat". This is deliberately stricter
// than "ChatTitle returned empty": a mis-encoded project key (e.g. a stored
// path with a trailing slash) makes a rich transcript look title-less, and
// keying deletion off that lost real chats.
func TranscriptAbsentOrEmpty(worktreePath, agentSessionID string) bool {
	path, err := claudetranscript.Path(worktreePath, agentSessionID)
	if err != nil {
		return false
	}
	return transcriptAbsentOrEmptyInDir(filepath.Dir(path), agentSessionID)
}

// transcriptAbsentOrEmptyInDir is the testable core of TranscriptAbsentOrEmpty.
func transcriptAbsentOrEmptyInDir(projectDir, agentSessionID string) bool {
	path := filepath.Join(projectDir, agentSessionID+".jsonl")
	info, err := os.Stat(path)
	if err != nil {
		// The only safe-to-delete failure is a confirmed absent file.
		return errors.Is(err, fs.ErrNotExist)
	}
	return !info.IsDir() && info.Size() == 0
}

// jsonlLine is a minimal representation of a JSONL line for parsing.
//
// NOTE: this struct and parseSessionMeta are duplicated in
// plugins/bossd-plugin-claude/transcript.go — keep the two copies in sync.
type jsonlLine struct {
	Type    string   `json:"type"`
	Message jsonlMsg `json:"message"`
	// IsMeta flags Claude Code's synthetic messages (e.g. the
	// <local-command-caveat> line injected when a session starts via a local
	// command). Meta lines must not be chosen as the first-user-message title.
	IsMeta bool `json:"isMeta"`
}

type jsonlMsg struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// parseSessionMeta scans the first maxScanLines of a JSONL file to extract
// the slug and first user message text.
func parseSessionMeta(path string) (slug, summary string) {
	// #nosec G304 -- reads a Claude Code session JSONL transcript at an internally-derived path; not attacker-controlled
	// owner=@recurser review-by=2027-01-18 issue=BOS-28
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, titleScanInitialBytes), titleScanMaxBytes)

	for i := 0; i < maxScanLines && scanner.Scan(); i++ {
		var line jsonlLine
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			continue
		}

		if line.Type == "user" && line.Message.Role == "user" && !line.IsMeta && summary == "" {
			summary = extractText(line.Message.Content)
		}

		if summary != "" {
			break
		}
	}

	return "", summary
}

// extractText pulls the first text content from a user message.
// Content can be a string or an array of content blocks.
func extractText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}

	// Try as a plain string first.
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return truncate(firstLine(userturn.WithoutSentBy(stripXMLTags(s))))
	}

	// Try as array of content blocks.
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &blocks); err == nil {
		for _, b := range blocks {
			if b.Type == "text" {
				if t := truncate(firstLine(userturn.WithoutSentBy(stripXMLTags(b.Text)))); t != "" {
					return t
				}
			}
		}
	}

	return ""
}

var xmlTagRe = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)

func stripXMLTags(s string) string {
	return strings.TrimSpace(xmlTagRe.ReplaceAllString(s, ""))
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

func truncate(s string) string {
	if len(s) <= maxSummaryLen {
		return s
	}
	// maxSummaryLen is a byte budget and the ellipsis marker is 3 bytes in
	// UTF-8, so the reservation is unchanged. Back the cut off to a rune
	// boundary first: a fixed byte offset can land inside a multi-byte rune
	// and emit invalid UTF-8.
	cut := maxSummaryLen - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + ellipsis
}
