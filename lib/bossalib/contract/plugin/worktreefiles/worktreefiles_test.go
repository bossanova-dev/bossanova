package worktreefiles

import "testing"

func TestIsAgentFile(t *testing.T) {
	for path, want := range map[string]bool{
		ClaudeHookConfig:                       true,
		ClaudeHookConfigTempPrefix + "K3JQ":    true,
		ClaudeScheduledTasksLock:               true,
		OpencodeQuestionHook:                   true,
		".claude/settings.json":                false,
		".claude/scratch/notes.md":             false,
		".opencode/plugins/mine.js":            false,
		"x/" + ClaudeHookConfig:                false,
		".claude/.settings.local.json.tmpfile": false,
	} {
		if got := IsAgentFile(path); got != want {
			t.Errorf("IsAgentFile(%q) = %v, want %v", path, got, want)
		}
	}
}
