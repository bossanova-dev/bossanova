package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// stepObjectMax caps a step's object in bytes; a long command keeps its start.
const stepObjectMax = 160

const (
	toolAskUser  = "ask_user_question"
	toolExitPlan = "exit_plan_mode"
	toolMCP      = "use_tool"
)

// toolInput is the union of the input fields a step names.
type toolInput struct {
	TargetFile      string `json:"target_file"`
	FilePath        string `json:"file_path"`
	TargetDirectory string `json:"target_directory"`
	Command         string `json:"command"`
	Description     string `json:"description"`
	Pattern         string `json:"pattern"`
	Query           string `json:"query"`
	URL             string `json:"url"`
	Prompt          string `json:"prompt"`
	ToolName        string `json:"tool_name"`
}

type stepName struct {
	verb   string
	object func(in toolInput, roots []string) string
}

func fixedObject(object string) func(toolInput, []string) string {
	return func(toolInput, []string) string { return object }
}

// stepNames says each grok tool call the way a person would.
var stepNames = map[string]stepName{
	"read_file":            {"Read", func(in toolInput, dirs []string) string { return relPath(in.TargetFile, dirs) }},
	"search_replace":       {"Edited", func(in toolInput, dirs []string) string { return relPath(in.FilePath, dirs) }},
	"write":                {"Wrote", func(in toolInput, dirs []string) string { return relPath(in.FilePath, dirs) }},
	"list_dir":             {"Listed", func(in toolInput, dirs []string) string { return relPath(in.TargetDirectory, dirs) }},
	"grep":                 {"Searched", func(in toolInput, _ []string) string { return in.Pattern }},
	"run_terminal_command": {"Ran", func(in toolInput, _ []string) string { return firstLine(in.Command) }},
	"spawn_subagent":       {"Ran an agent", func(in toolInput, _ []string) string { return in.Description }},
	"web_search":           {"Searched the web for", func(in toolInput, _ []string) string { return in.Query }},
	"web_fetch":            {"Fetched", func(in toolInput, _ []string) string { return in.URL }},
	"search_tool":          {"Searched for a tool", func(in toolInput, _ []string) string { return in.Query }},
	"todo_write":           {"Updated", fixedObject("the todo list")},
	"enter_plan_mode":      {"Started", fixedObject("a plan")},
	toolExitPlan:           {"Proposed", fixedObject("a plan")},
	"image_gen":            {"Drew", func(in toolInput, _ []string) string { return firstLine(in.Prompt) }},
}

func stepFor(tool string, raw json.RawMessage, roots []string) *bossanovav1.ChatStep {
	var in toolInput
	_ = json.Unmarshal(raw, &in)
	if name, ok := stepNames[tool]; ok {
		return &bossanovav1.ChatStep{Verb: name.verb, Object: clip(name.object(in, roots))}
	}
	if tool == toolMCP && in.ToolName != "" {
		// <server>__<tool>
		return &bossanovav1.ChatStep{Verb: "Called", Object: strings.Replace(in.ToolName, "__", " ", 1)}
	}
	return &bossanovav1.ChatStep{Verb: "Used", Object: strings.ReplaceAll(tool, "_", " ")}
}

func stepText(step *bossanovav1.ChatStep) string {
	return strings.TrimSpace(step.GetVerb() + " " + step.GetObject())
}

// resultSummary is the few words a step's result shows.
func resultSummary(u update) string {
	if u.Meta.ToolNotRun != "" {
		return u.Meta.ToolNotRun
	}
	var out struct {
		Type     string `json:"type"`
		ExitCode int    `json:"exit_code"`
		TimedOut bool   `json:"timed_out"`
		Signal   any    `json:"signal"`
	}
	if json.Unmarshal(u.RawOutput, &out) != nil {
		return ""
	}
	switch {
	case out.Type == "SearchReplace":
		return diffSize(u.Content)
	case out.Type != "Bash":
		return ""
	case out.TimedOut:
		return "timed out"
	case out.Signal != nil:
		return "interrupted"
	case out.ExitCode != 0:
		return fmt.Sprintf("exit %d", out.ExitCode)
	}
	return ""
}

// diffSize counts the lines an edit added and removed, ignoring the lines a
// replacement kept at its start and end.
func diffSize(content json.RawMessage) string {
	var blocks []struct {
		Type    string `json:"type"`
		OldText string `json:"oldText"`
		NewText string `json:"newText"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	added, removed := 0, 0
	for _, b := range blocks {
		if b.Type != "diff" {
			continue
		}
		before, after := splitLines(b.OldText), splitLines(b.NewText)
		for len(before) > 0 && len(after) > 0 && before[0] == after[0] {
			before, after = before[1:], after[1:]
		}
		for len(before) > 0 && len(after) > 0 && before[len(before)-1] == after[len(after)-1] {
			before, after = before[:len(before)-1], after[:len(after)-1]
		}
		added, removed = added+len(after), removed+len(before)
	}
	var parts []string
	if added > 0 {
		parts = append(parts, fmt.Sprintf("+%d", added))
	}
	if removed > 0 {
		parts = append(parts, fmt.Sprintf("−%d", removed))
	}
	return strings.Join(parts, " ")
}

func splitLines(s string) []string {
	if s = strings.TrimSuffix(s, "\n"); s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// askedQuestion reads grok's question tool call. A call with several questions
// shows them one at a time; the first stands for the call.
func askedQuestion(tool string, raw json.RawMessage) *bossanovav1.ChatQuestion {
	if tool != toolAskUser {
		return nil
	}
	var in struct {
		Questions []struct {
			Question    string `json:"question"`
			MultiSelect bool   `json:"multiSelect"`
			// Models also use this spelling, and grok accepts it.
			MultiSelectAlias bool `json:"multi_select"`
			Options          []struct {
				Label string `json:"label"`
			} `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(raw, &in) != nil || len(in.Questions) == 0 {
		return nil
	}
	first := in.Questions[0]
	q := &bossanovav1.ChatQuestion{
		Kind:          kindQuestion,
		Text:          strings.TrimSpace(first.Question),
		IsMultiSelect: first.MultiSelect || first.MultiSelectAlias,
		HasFreeText:   true,
		IsAnswerable:  true,
	}
	for _, option := range first.Options {
		q.Options = append(q.Options, strings.TrimSpace(option.Label))
	}
	q.Id = questionID(questionPrefix, q.GetText(), q.GetOptions()...)
	return q
}

// relPath shows path relative to the first of roots that holds it.
func relPath(path string, roots []string) string {
	for _, root := range roots {
		if root == "" {
			continue
		}
		if rel, err := filepath.Rel(filepath.Clean(root), path); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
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
