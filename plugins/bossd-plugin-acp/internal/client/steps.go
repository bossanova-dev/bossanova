package client

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	acp "github.com/coder/acp-go-sdk"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

// objectMax caps a step's object in bytes; a long command keeps its start.
const objectMax = 160

// pullRequestAddress matches the web address of a pull request.
var pullRequestAddress = regexp.MustCompile(`https://[^\s"'\\<>)\]]+/pull/[0-9]+`)

// linksMax caps the addresses a step keeps, as a list of pull requests opens none.
const linksMax = 8

// toolCall is a tool call as the agent has described it so far.
type toolCall struct {
	id        acp.ToolCallId
	title     string
	kind      acp.ToolKind
	status    acp.ToolCallStatus
	content   []acp.ToolCallContent
	locations []acp.ToolCallLocation
	input     json.RawMessage
	output    json.RawMessage
}

func newToolCall(u *acp.SessionUpdateToolCall) *toolCall {
	return &toolCall{
		id: u.ToolCallId, title: u.Title, kind: u.Kind, status: u.Status,
		content: u.Content, locations: u.Locations, input: u.RawInput, output: u.RawOutput,
	}
}

func set[T any](to *T, from acp.Patch[T]) {
	if v, ok := from.Value(); ok {
		*to = v
	}
}

func (c *toolCall) update(u *acp.SessionToolCallUpdate) {
	set(&c.title, u.Title)
	set(&c.kind, u.Kind)
	set(&c.status, u.Status)
	set(&c.content, u.Content)
	set(&c.locations, u.Locations)
	set(&c.input, u.RawInput)
	set(&c.output, u.RawOutput)
}

// describe is the call as a permission request states it, which may be all the
// agent ever says about it.
func (c *toolCall) describe(u acp.ToolCallUpdate) {
	set(&c.title, u.Title)
	set(&c.kind, u.Kind)
	set(&c.content, u.Content)
	set(&c.locations, u.Locations)
	set(&c.input, u.RawInput)
}

// step says the call the way a person would.
func (c *toolCall) step(workDir string) state.Step {
	verb, object := c.words(workDir)
	s := state.Step{
		ID: string(c.id), Verb: verb, Object: clip(firstLine(object)),
		IsRunning: c.status != acp.ToolCallStatusCompleted && c.status != acp.ToolCallStatusFailed,
		IsError:   c.status == acp.ToolCallStatusFailed,
	}
	if !s.IsRunning {
		s.Links = c.links()
	}
	if c.kind == acp.ToolKindEdit && !s.IsRunning && !s.IsError {
		s.Result = c.diffSize()
	}
	return s
}

func (c *toolCall) words(workDir string) (verb, object string) {
	title := strings.Trim(strings.TrimSpace(c.title), "`")
	switch c.kind {
	case acp.ToolKindRead:
		return "Read", c.pathOr(workDir, title, "Read ")
	case acp.ToolKindEdit:
		return "Edited", c.pathOr(workDir, title, "Edit ", "Write ")
	case acp.ToolKindDelete:
		return "Deleted", c.pathOr(workDir, title, "Delete ")
	case acp.ToolKindMove:
		return "Moved", c.pathOr(workDir, title, "Move ")
	case acp.ToolKindSearch:
		return "Searched", withoutPrefix(title, "Search ", "Grep ")
	case acp.ToolKindExecute:
		return "Ran", firstNonEmpty(firstLine(withoutShell(c.command())), withoutPrefix(title, "Run "))
	case acp.ToolKindFetch:
		return "Fetched", withoutPrefix(title, "Fetch ")
	case acp.ToolKindSwitchMode:
		return "Proposed", "a plan"
	case acp.ToolKindThink, acp.ToolKindOther:
	}
	// A title of several words already says what the tool does.
	if verb, object, ok := strings.Cut(title, " "); ok {
		return verb, object
	}
	return "Used", title
}

func (c *toolCall) pathOr(workDir, title string, verbs ...string) string {
	if len(c.locations) > 0 && c.locations[0].Path != "" {
		return relPath(workDir, c.locations[0].Path)
	}
	return withoutPrefix(title, verbs...)
}

// links are the pull request addresses in the call's output, space separated.
func (c *toolCall) links() string {
	var output strings.Builder
	for _, block := range c.content {
		if block.Content != nil && block.Content.Content.Text != nil {
			output.WriteString(block.Content.Content.Text.Text + "\n")
		}
	}
	output.Write(c.output)
	found := pullRequestAddress.FindAllString(output.String(), -1)
	slices.Sort(found)
	found = slices.Compact(found)
	return strings.Join(found[:min(len(found), linksMax)], " ")
}

// diffs are the file changes the call carries.
func (c *toolCall) diffs() []*acp.ToolCallContentDiff {
	var diffs []*acp.ToolCallContentDiff
	for _, block := range c.content {
		if block.Diff != nil {
			diffs = append(diffs, block.Diff)
		}
	}
	return diffs
}

func (c *toolCall) diffSize() string {
	added, removed := 0, 0
	for _, d := range c.diffs() {
		gone, come := changedLines(d)
		added, removed = added+len(come), removed+len(gone)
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

// changedLines is what a change takes out and puts in, without the lines it
// kept at its start and end.
func changedLines(d *acp.ToolCallContentDiff) (removed, added []string) {
	if d.OldText != nil {
		removed = splitLines(*d.OldText)
	}
	added = splitLines(d.NewText)
	for len(removed) > 0 && len(added) > 0 && removed[0] == added[0] {
		removed, added = removed[1:], added[1:]
	}
	for len(removed) > 0 && len(added) > 0 && removed[len(removed)-1] == added[len(added)-1] {
		removed, added = removed[:len(removed)-1], added[:len(added)-1]
	}
	return removed, added
}

// text is the words among the call's content.
func (c *toolCall) text() string {
	var parts []string
	for _, block := range c.content {
		if block.Content != nil && block.Content.Content.Text != nil {
			parts = append(parts, strings.TrimSpace(block.Content.Content.Text.Text))
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

// command is the exact command the call would run, or "".
func (c *toolCall) command() string {
	var in struct {
		Command json.RawMessage `json:"command"`
	}
	if json.Unmarshal(c.input, &in) != nil {
		return ""
	}
	var line string
	if json.Unmarshal(in.Command, &line) == nil {
		return line
	}
	var argv []string
	if json.Unmarshal(in.Command, &argv) == nil {
		return strings.Join(argv, " ")
	}
	return ""
}

var shellWrapper = regexp.MustCompile(`(?s)^(?:\S*/)?(?:ba|z|da)?sh -l?c (?:'([^']*)'|"(.*)")$`)

// withoutShell is the command inside the shell Codex runs each one through.
func withoutShell(command string) string {
	if m := shellWrapper.FindStringSubmatch(command); m != nil {
		return m[1] + strings.NewReplacer(`\"`, `"`, `\$`, `$`).Replace(m[2])
	}
	return command
}

func splitLines(s string) []string {
	if s = strings.TrimSuffix(s, "\n"); s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func withoutPrefix(s string, prefixes ...string) string {
	for _, prefix := range prefixes {
		if rest, ok := strings.CutPrefix(s, prefix); ok {
			return strings.Trim(rest, "`")
		}
	}
	return s
}

func relPath(root, path string) string {
	if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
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
	if len(s) <= objectMax {
		return s
	}
	cut := objectMax
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
