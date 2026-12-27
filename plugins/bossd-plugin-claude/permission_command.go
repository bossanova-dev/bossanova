package main

import (
	"encoding/json"
	"strings"
	"unicode"
)

// minVisibleCommand is how much of a cut off command, whitespace aside, must
// be on screen to find the rest of it in the transcript.
const minVisibleCommand = 24

// withWholeDetail is the prompt with the whole of what it asks about, as the
// transcript has it.
func (m permissionMenu) withWholeDetail(workDir, agentSessionID string) permissionMenu {
	if m.isPlan {
		return m.withWholePlan(workDir, agentSessionID)
	}
	return m.withWholeCommand(workDir, agentSessionID)
}

// withWholeCommand is the prompt with the whole of a command the pane showed
// only the end of. Claude Code records a tool call before it asks to run it,
// so the transcript has the command while the prompt waits. The prompt is
// returned as it was when nothing was cut off, or when the transcript does not
// name exactly one waiting command that ends as the visible part does.
func (m permissionMenu) withWholeCommand(workDir, agentSessionID string) permissionMenu {
	visible := withoutSpace(m.detail)
	if !m.truncated || len(visible) < minVisibleCommand {
		return m
	}
	path, err := transcriptPath(workDir, agentSessionID)
	if err != nil {
		return m
	}
	commands, err := waitingCalls(path, "Bash", func(c shellCommand) bool { return c.Command != "" })
	if err != nil {
		return m
	}
	var whole shellCommand
	for _, c := range commands {
		if !strings.HasSuffix(withoutSpace(c.Command), visible) {
			continue
		}
		if whole.Command != "" && whole.Command != c.Command {
			return m
		}
		whole = c
	}
	if whole.Command == "" {
		return m
	}
	m.detail, m.truncated = strings.TrimSpace(whole.Command), false
	if m.title == "" {
		m.title = "Bash command"
		if whole.Description != "" {
			m.title += " · " + whole.Description
		}
	}
	return m
}

// shellCommand is the Bash tool call's input.
type shellCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

// waitingCalls lists the inputs of the calls to tool in the transcript at path
// that have no result yet and that keep accepts, by call id.
func waitingCalls[T any](path, tool string, keep func(T) bool) (map[string]T, error) {
	waiting := map[string]T{}
	_, err := scanTranscript(path, func(raw []byte) {
		var line activityLine
		if json.Unmarshal(raw, &line) != nil || (line.Type != "assistant" && line.Type != "user") {
			return
		}
		var blocks []contentBlock
		if json.Unmarshal(line.Message.Content, &blocks) != nil {
			return
		}
		for _, b := range blocks {
			switch {
			case b.Type == "tool_result":
				delete(waiting, b.ToolUseID)
			case b.Type == "tool_use" && b.Name == tool:
				var input T
				if json.Unmarshal(b.Input, &input) == nil && keep(input) {
					waiting[b.ID] = input
				}
			}
		}
	})
	return waiting, err
}

// withoutSpace drops every space and line break: the pane wraps a command at
// its own width.
func withoutSpace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}
