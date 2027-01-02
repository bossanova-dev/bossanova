package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/recurser/bossalib/contract/plugin/agentturns"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// stepObjectMax caps a step's object in bytes; a long command keeps its start.
const stepObjectMax = 160

const toolQuestion = "question"

// toolState is a tool call as opencode records it, before and after it ran.
type toolState struct {
	Status   string          `json:"status"`
	Input    json.RawMessage `json:"input"`
	Metadata json.RawMessage `json:"metadata"`
}

// toolCall is what a step shows of a call.
type toolCall struct {
	status string
	in     toolInput
	meta   toolMetadata
}

// call reads the fields it knows. A tool of an MCP server may use the same names
// for something else, so one that does not fit is left empty.
func (s toolState) call() toolCall {
	c := toolCall{status: s.Status}
	_ = json.Unmarshal(s.Input, &c.in)
	_ = json.Unmarshal(s.Metadata, &c.meta)
	return c
}

// toolInput is the union of the input fields a step names.
type toolInput struct {
	FilePath    string `json:"filePath"`
	Path        string `json:"path"`
	Command     string `json:"command"`
	Pattern     string `json:"pattern"`
	Description string `json:"description"`
	Name        string `json:"name"`
	Query       string `json:"query"`
	URL         string `json:"url"`
	Content     string `json:"content"`
	// Tool is the tool an invalid call meant.
	Tool      string `json:"tool"`
	Questions []struct {
		Question string `json:"question"`
		Multiple bool   `json:"multiple"`
		Options  []struct {
			Label string `json:"label"`
		} `json:"options"`
	} `json:"questions"`
}

type toolMetadata struct {
	Exit     *int  `json:"exit"`
	Matches  *int  `json:"matches"`
	Exists   *bool `json:"exists"`
	FileDiff *struct {
		Additions int `json:"additions"`
		Deletions int `json:"deletions"`
	} `json:"filediff"`
}

func toolMessage(p timedPart, workDir string) *bossanovav1.ChatMessage {
	m := &bossanovav1.ChatMessage{Role: "assistant", Timestamp: timestamp(p.at)}
	call := p.State.call()
	isOpen := call.status == "pending" || call.status == "running"
	if q := askedQuestion(p.Tool, call.in); q != nil && isOpen {
		m.Kind, m.Text, m.Question = "question", q.GetText(), q
		return m
	}
	step := stepFor(p.Tool, call.in, workDir)
	exit := call.meta.Exit
	step.IsError = call.status == "error" || p.Tool == "invalid" || exit != nil && *exit != 0
	if !isOpen {
		step.Result = resultSummary(call)
	}
	m.Kind, m.Step, m.Text = "step", step, strings.TrimSpace(step.GetVerb()+" "+step.GetObject())
	return m
}

// stepFor says a tool call the way a person would.
func stepFor(tool string, in toolInput, workDir string) *bossanovav1.ChatStep {
	verb, object := "Used", strings.ReplaceAll(tool, "_", " ")
	switch tool {
	case "read":
		verb, object = "Read", relPath(in.FilePath, workDir)
	case "edit":
		verb, object = "Edited", relPath(in.FilePath, workDir)
	case "write":
		verb, object = "Wrote", relPath(in.FilePath, workDir)
	case "patch", "apply_patch":
		verb, object = "Edited", "files"
	case "list":
		verb, object = "Listed", relPath(in.Path, workDir)
	case "grep":
		verb, object = "Searched", in.Pattern
	case "glob":
		verb, object = "Found files", in.Pattern
	case "bash":
		verb, object = "Ran", firstLine(in.Command)
	case "task":
		verb, object = "Ran an agent", in.Description
	case "skill":
		verb, object = "Used the skill", in.Name
	case "webfetch":
		verb, object = "Fetched", in.URL
	case "websearch":
		verb, object = "Searched the web for", in.Query
	case "todowrite":
		verb, object = "Updated", "the todo list"
	case toolQuestion:
		verb, object = agentturns.VerbAsked, ""
		if len(in.Questions) > 0 {
			object = in.Questions[0].Question
		}
	case "invalid":
		object = in.Tool
	}
	return &bossanovav1.ChatStep{Verb: verb, Object: clip(object)}
}

// resultSummary is the few words a step's result shows.
func resultSummary(c toolCall) string {
	m := c.meta
	switch {
	case m.Exit != nil && *m.Exit != 0:
		return fmt.Sprintf("exit %d", *m.Exit)
	case m.Matches != nil && *m.Matches == 1:
		return "1 match"
	case m.Matches != nil:
		return fmt.Sprintf("%d matches", *m.Matches)
	case m.FileDiff != nil:
		return lineChanges(m.FileDiff.Additions, m.FileDiff.Deletions)
	case m.Exists != nil && !*m.Exists && c.status == "completed":
		return lineChanges(lineCount(c.in.Content), 0)
	}
	return ""
}

// lineChanges writes a change's size as the app's size chips do, with a U+2212
// minus, leaving out a side that is zero.
func lineChanges(added, deleted int) string {
	var parts []string
	if added > 0 {
		parts = append(parts, fmt.Sprintf("+%d", added))
	}
	if deleted > 0 {
		parts = append(parts, fmt.Sprintf("−%d", deleted))
	}
	return strings.Join(parts, " ")
}

func lineCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(s, "\n"), "\n") + 1
}

// askedQuestion reads opencode's question tool. The daemon cannot work its menu,
// so the question is answered in the terminal.
func askedQuestion(tool string, in toolInput) *bossanovav1.ChatQuestion {
	if tool != toolQuestion || len(in.Questions) == 0 {
		return nil
	}
	first := in.Questions[0]
	q := &bossanovav1.ChatQuestion{Kind: "question", Text: strings.TrimSpace(first.Question), IsMultiSelect: first.Multiple, HasFreeText: true}
	for _, o := range first.Options {
		q.Options = append(q.Options, strings.TrimSpace(o.Label))
	}
	sum := sha256.Sum256([]byte(q.GetText() + "\x00" + strings.Join(q.GetOptions(), "\x00")))
	q.Id = "opencode-" + hex.EncodeToString(sum[:8])
	return q
}

func relPath(path, workDir string) string {
	if workDir == "" {
		return path
	}
	if rel, err := filepath.Rel(filepath.Clean(workDir), path); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return path
}

func firstLine(s string) string {
	first, _, isLonger := strings.Cut(strings.TrimSpace(s), "\n")
	if isLonger {
		return strings.TrimSpace(first) + " …"
	}
	return first
}

// clip keeps the start of an over-long object, cut on a rune boundary.
func clip(s string) string {
	if len(s) <= stepObjectMax {
		return s
	}
	cut := stepObjectMax
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
