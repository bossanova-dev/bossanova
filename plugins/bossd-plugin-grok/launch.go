package main

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// launchConfig is the plugin-wide launch policy from the operator's settings.
// Every grok launch renders its flags from it so headless and interactive runs
// cannot drift.
type launchConfig struct {
	model                      string
	effort                     string
	permissionMode             string
	dangerouslySkipPermissions bool
	loginShell                 string
}

// permissionModeAuto has Grok's reviewer decide each call. A blocked call is
// reported to the model, which carries on; under every other mode a call that
// needs approval cancels a whole headless run.
const permissionModeAuto = "auto"

// grokPermissionModes are the --permission-mode values offered as a setting.
// dontAsk is left out: in a headless run it cancels at the first call it would
// have to ask about, which its name does not suggest.
var grokPermissionModes = []string{"default", "acceptEdits", permissionModeAuto, "plan"}

// grokEfforts is the set `grok --effort` knows. Grok ignores a known effort
// the model lacks but exits 1 on an unknown word, so those are dropped.
var grokEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

func validPermissionMode(mode string) bool { return slices.Contains(grokPermissionModes, mode) }

// launchEnv is set on every grok process.
//
// Grok also runs the hooks in .claude/settings.local.json. In a worktree with
// a Claude chat those are Bossanova's own, and Grok firing them would report
// that chat's turns as finished.
var launchEnv = map[string]string{"GROK_CLAUDE_HOOKS_ENABLED": "false"}

// interactiveEnv adds to launchEnv for a terminal chat. Grok fills an empty
// composer with a suggested next prompt, which reads as typed text.
var interactiveEnv = map[string]string{"GROK_PROMPT_SUGGESTIONS": "false"}

// headlessEnv adds to launchEnv for runs nobody watches.
var headlessEnv = map[string]string{"GROK_DISABLE_AUTOUPDATER": "1"}

// sessionFlags renders the per-launch flags shared by every surface. A model or
// effort on the request wins over the plugin's fallback.
func (c launchConfig) sessionFlags(requestModel, requestEffort, workDir string, policy *bossanovav1.UnattendedPermissionPolicy) []string {
	var args []string
	if model := firstNonEmpty(requestModel, c.model); model != "" {
		args = append(args, "--model", model)
	}
	if effort := firstNonEmpty(requestEffort, c.effort); slices.Contains(grokEfforts, effort) {
		args = append(args, "--effort", effort)
	}
	if c.dangerouslySkipPermissions {
		return append(args, "--always-approve")
	}
	mode := c.permissionMode
	if mode == "" && policy != nil {
		mode = permissionModeAuto
	}
	if mode != "" {
		args = append(args, "--permission-mode", mode)
	}
	return append(args, unattendedAllowRules(policy, workDir)...)
}

// safeCommandPrefix is an executable name that cannot widen a Bash(...) rule.
var safeCommandPrefix = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`)

// unattendedAllowRules renders bossd's unattended policy as --allow rules: the
// listed commands, and edits inside the worktree. A Bash rule is a plain
// prefix without a word boundary, so "git *" and not "git" keeps gitleaks out.
func unattendedAllowRules(policy *bossanovav1.UnattendedPermissionPolicy, workDir string) []string {
	if policy == nil {
		return nil
	}
	var args []string
	for _, raw := range policy.GetAllowedCommandPrefixes() {
		if prefix := strings.TrimSpace(raw); safeCommandPrefix.MatchString(prefix) {
			args = append(args, "--allow", "Bash("+prefix+" *)")
		}
	}
	for _, root := range worktreeRoots(firstNonEmpty(policy.GetWorktreePath(), workDir)) {
		args = append(args, "--allow", "Edit("+root+"/**)")
	}
	return args
}

// worktreeRoots is dir in both spellings of a symlinked path. A path holding a
// glob character gets no rule, because it would match other directories.
func worktreeRoots(dir string) []string {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) == "/" || strings.ContainsAny(dir, "*?[]{}()") {
		return nil
	}
	roots := []string{filepath.Clean(dir)}
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != roots[0] && !strings.ContainsAny(real, "*?[]{}()") {
		roots = append(roots, real)
	}
	return roots
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// errUntrustedProject is returned for launches the user has not trusted. Grok
// keeps trust per repository in its own store, where a linked worktree
// inherits its main checkout's entry, and has no flag that runs one launch
// untrusted, so a repository the user trusted in Grok would load its hooks,
// MCP servers and skills regardless.
var errUntrustedProject = status.Error(codes.FailedPrecondition,
	"Grok cannot run an untrusted repository: it may load the repository's own hooks and MCP servers. Trust the repository in its Bossanova settings first")

func requireTrustedProject(decision bossanovav1.ProjectTrustDecision) error {
	switch decision {
	case bossanovav1.ProjectTrustDecision_PROJECT_TRUST_DECISION_UNSPECIFIED,
		bossanovav1.ProjectTrustDecision_PROJECT_TRUST_DECISION_GRANT:
		return nil
	case bossanovav1.ProjectTrustDecision_PROJECT_TRUST_DECISION_REVOKE,
		bossanovav1.ProjectTrustDecision_PROJECT_TRUST_DECISION_DENY:
		return errUntrustedProject
	default:
		return status.Errorf(codes.InvalidArgument, "unknown project trust decision %d", decision)
	}
}
