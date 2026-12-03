package setupcheck

// ApplyClass identifies who can carry out a setup fix.
type ApplyClass string

const (
	ApplyDaemon     ApplyClass = "daemon"
	ApplyRepo       ApplyClass = "repo"
	ApplyRunCommand ApplyClass = "run-command"
	ApplyNeedsHuman ApplyClass = "needs-human"
	ApplyAgentTask  ApplyClass = "agent-task"
)

// ApplyOutcome describes a completed apply or the action the caller must take.
type ApplyOutcome int

const (
	ApplyOutcomeUnspecified ApplyOutcome = iota
	ApplyApplied
	ApplyAlreadyOK
	ApplyWrittenToCheckout
	ApplyRefusedAgentTask
	ApplyRefusedRunCommand
	ApplyRefusedNeedsHuman
	ApplyRefusedBlocked
)

func applyDefinition(id string) (ApplyClass, string) {
	switch id {
	case "repo-registered":
		return ApplyDaemon, id
	case "gh-auth", "repo-trusted", "tracker-chosen", "tracker-team":
		return ApplyNeedsHuman, ""
	case "agent-cli-on-path", "node-on-daemon-path", "setup-script", "serve-script", "command-build", "command-test", "command-lint", "merge-policy":
		return ApplyAgentTask, ""
	default:
		return ApplyRunCommand, ""
	}
}

// ClassOf returns the declared class for a registered check.
func ClassOf(id string) (ApplyClass, bool) {
	for _, c := range registry {
		if c.ID == id {
			return c.ApplyClass, true
		}
	}
	return "", false
}

// ApplierIDs returns the typed appliers required by the registry.
func ApplierIDs() []string {
	var out []string
	for _, c := range registry {
		if c.ApplierID != "" {
			out = append(out, c.ApplierID)
		}
	}
	return out
}

// Plan makes no writes and never interprets a command as executable input.
func Plan(result Result) (ApplyClass, ApplyOutcome, *Fix) {
	class, _ := ClassOf(result.ID)
	if result.Status == StatusOK {
		return class, ApplyAlreadyOK, result.Fix
	}
	if result.Status == StatusBlocked {
		return class, ApplyRefusedBlocked, result.Fix
	}
	if class == ApplyDaemon || class == ApplyRepo {
		return class, ApplyOutcomeUnspecified, result.Fix
	}
	if class == ApplyNeedsHuman {
		return class, ApplyRefusedNeedsHuman, result.Fix
	}
	if result.Fix != nil && result.Fix.Kind == FixKindAgentTask {
		return ApplyAgentTask, ApplyRefusedAgentTask, result.Fix
	}
	return ApplyRunCommand, ApplyRefusedRunCommand, result.Fix
}
