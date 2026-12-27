package client

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	acp "github.com/coder/acp-go-sdk"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

// Policy settles a permission request without asking a person.
type Policy struct {
	// AllowAll grants every request.
	AllowAll bool `json:"allow_all,omitempty"`
	// Roots are the directories edits are granted in, and Commands the programs
	// that may run. They apply to a chat nobody watches.
	Roots    []string `json:"roots,omitempty"`
	Commands []string `json:"commands,omitempty"`
	// NobodyWatches refuses what the rest of the policy does not grant.
	NobodyWatches bool `json:"nobody_watches,omitempty"`
}

type verdict int

const (
	askPerson verdict = iota
	allow
	refuse
)

func (p Policy) decide(c *toolCall) verdict {
	isPlan := c.kind == acp.ToolKindSwitchMode
	switch {
	case isPlan && !p.NobodyWatches:
		return askPerson
	case p.AllowAll, p.covers(c):
		return allow
	case p.NobodyWatches:
		return refuse
	}
	return askPerson
}

func (p Policy) covers(c *toolCall) bool {
	switch c.kind {
	case acp.ToolKindRead, acp.ToolKindSearch, acp.ToolKindThink:
		return p.NobodyWatches && len(p.Roots) > 0 && p.holds(c.paths())
	case acp.ToolKindEdit, acp.ToolKindMove, acp.ToolKindDelete:
		return len(c.paths()) > 0 && p.holds(c.paths())
	case acp.ToolKindExecute:
		return p.allowsCommand(c.command())
	case acp.ToolKindFetch, acp.ToolKindSwitchMode, acp.ToolKindOther:
	}
	return false
}

// paths are the files the call says it touches.
func (c *toolCall) paths() []string {
	diffs := c.diffs()
	paths := make([]string, 0, len(c.locations)+len(diffs))
	for _, l := range c.locations {
		paths = append(paths, l.Path)
	}
	for _, d := range diffs {
		paths = append(paths, d.Path)
	}
	return paths
}

// holds reports whether every path is inside one of the roots, following
// links, so a link in the worktree cannot point an edit outside it.
func (p Policy) holds(paths []string) bool {
	for _, path := range paths {
		if !slices.ContainsFunc(p.Roots, func(root string) bool { return isInside(root, path) }) {
			return false
		}
	}
	return true
}

func isInside(root, path string) bool {
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	rel, err := filepath.Rel(realPath(root), realPath(path))
	return err == nil && filepath.IsLocal(rel)
}

// realPath resolves links in the part of path that exists.
func realPath(path string) string {
	path = filepath.Clean(path)
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(realPath(parent), filepath.Base(path))
}

// allowsCommand grants one plain command that starts with a listed program.
// Anything a shell would read as more than that is not granted.
func (p Policy) allowsCommand(command string) bool {
	if command == "" || strings.ContainsAny(command, ";&|<>$`\n\\(){}") {
		return false
	}
	program, _, _ := strings.Cut(strings.TrimSpace(command), " ")
	return slices.Contains(p.Commands, program)
}

// pick finds the option that carries out v, preferring the one that settles
// this request only.
func pick(options []acp.PermissionOption, v verdict) (acp.PermissionOptionId, bool) {
	kinds := []acp.PermissionOptionKind{acp.PermissionOptionKindAllowOnce, acp.PermissionOptionKindAllowAlways}
	if v == refuse {
		kinds = []acp.PermissionOptionKind{acp.PermissionOptionKindRejectOnce, acp.PermissionOptionKindRejectAlways}
	}
	for _, kind := range kinds {
		for _, o := range options {
			if o.Kind == kind {
				return o.OptionId, true
			}
		}
	}
	return "", false
}

// permissionQuestion is the request as a person sees it: the exact command,
// change or input it asks about.
func (c *toolCall) permissionQuestion(agent, workDir string, options []acp.PermissionOption) state.Question {
	q := state.Question{Kind: state.KindPermission, Text: "Do you want to allow this?"}
	for _, o := range options {
		q.Options = append(q.Options, optionWords(o))
	}
	switch c.kind {
	case acp.ToolKindSwitchMode:
		q.Kind, q.Title, q.Text = state.KindPlan, "Plan", agent+" has a plan. Do you want to go ahead?"
		q.Detail = c.text()
	case acp.ToolKindExecute:
		q.Title = agent + " wants to run a command"
		q.Detail = firstNonEmpty(c.command(), c.title)
	case acp.ToolKindEdit, acp.ToolKindDelete, acp.ToolKindMove:
		q.Title = agent + " wants to change files"
		q.Detail = firstNonEmpty(c.diffText(workDir), c.inputText(), c.title)
	case acp.ToolKindRead, acp.ToolKindSearch, acp.ToolKindThink, acp.ToolKindFetch, acp.ToolKindOther:
		q.Title = agent + " asks: " + firstLine(c.title)
		q.Detail = c.inputText()
	default:
		q.Title = agent + " asks: " + firstLine(c.title)
		q.Detail = c.inputText()
	}
	return q
}

var codeName = regexp.MustCompile(`^[a-z]+(_[a-z]+)+$`)

// optionWords is an option's name. Some agents send only a code for it, such as
// "allow_once".
func optionWords(o acp.PermissionOption) string {
	name := strings.TrimSpace(o.Name)
	if name != "" && !codeName.MatchString(name) {
		return name
	}
	switch o.Kind {
	case acp.PermissionOptionKindAllowOnce:
		return "Allow once"
	case acp.PermissionOptionKindAllowAlways:
		return "Always allow"
	case acp.PermissionOptionKindRejectOnce:
		return "Reject once"
	case acp.PermissionOptionKindRejectAlways:
		return "Always reject"
	}
	return name
}

func (c *toolCall) diffText(workDir string) string {
	var b strings.Builder
	for _, d := range c.diffs() {
		removed, added := changedLines(d)
		b.WriteString(relPath(workDir, d.Path) + "\n")
		for _, line := range removed {
			b.WriteString("- " + line + "\n")
		}
		for _, line := range added {
			b.WriteString("+ " + line + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (c *toolCall) inputText() string {
	var fields map[string]any
	if json.Unmarshal(c.input, &fields) != nil || len(fields) == 0 {
		return ""
	}
	if command := c.command(); command != "" && len(fields) == 1 {
		return command
	}
	var text strings.Builder
	out := json.NewEncoder(&text)
	// A person reads this, so ">" stays ">".
	out.SetEscapeHTML(false)
	out.SetIndent("", "  ")
	if out.Encode(fields) != nil {
		return ""
	}
	return strings.TrimSpace(text.String())
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
