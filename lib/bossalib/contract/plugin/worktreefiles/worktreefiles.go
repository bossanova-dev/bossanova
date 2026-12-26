// Package worktreefiles names the files an agent plugin, or the agent it runs,
// writes into a session worktree. A plugin writes to a path named here, and
// bossd's unsaved-work check lets an archive delete it. The agent plugin
// conformance suite fails a plugin that reports a path this package does not
// know, so a new writer cannot silently hold every archive.
package worktreefiles

import "strings"

// Paths are relative to the worktree, with forward slashes.
const (
	// ClaudeHookConfig is the settings file that carries bossd's Claude hooks.
	ClaudeHookConfig = ".claude/settings.local.json"
	// ClaudeHookConfigTempPrefix starts the name of the file ClaudeHookConfig
	// is written to before it is renamed into place.
	ClaudeHookConfigTempPrefix = ".claude/.settings.local.json.tmp-"
	// ClaudeScheduledTasksLock is Claude Code's scheduler lock.
	ClaudeScheduledTasksLock = ".claude/scheduled_tasks.lock"
	// OpencodeQuestionHook is the event hook dropped in for an opencode run.
	OpencodeQuestionHook = ".opencode/plugins/bossd-question.js"
)

// IsAgentFile reports whether rel is one of the files named above.
func IsAgentFile(rel string) bool {
	switch rel {
	case ClaudeHookConfig, ClaudeScheduledTasksLock, OpencodeQuestionHook:
		return true
	}
	return strings.HasPrefix(rel, ClaudeHookConfigTempPrefix)
}
