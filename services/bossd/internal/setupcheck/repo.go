package setupcheck

import (
	"fmt"
	"strings"
)

const repoChecksAddedInVersion = "v1.210.0"

// CommandFact carries the effective command and its resolver provenance.
type CommandFact struct {
	Value  string
	Source string
}

// CronFact contains only stable configuration, never run timestamps.
type CronFact struct {
	Enabled  []string
	Disabled []string
}

type RepoFacts struct {
	IsTrusted        bool
	SetupScript      string
	ServeScript      string
	Commands         map[string]CommandFact
	Tracker          string
	TrackerTeam      string
	TrackerReadiness string
	MergePolicy      string
	ResolverError    string
	Crons            map[string]CronFact
	CronError        string
}

var repoChecks = []Check{
	{ID: "repo-trusted", Area: AreaRepo, Title: "Repository configuration trusted", AddedInVersion: repoChecksAddedInVersion},
	{ID: "setup-script", Area: AreaRepo, Title: "Worktree setup script configured", AddedInVersion: repoChecksAddedInVersion},
	{ID: "serve-script", Area: AreaRepo, Title: "UI proof serve script configured", AddedInVersion: repoChecksAddedInVersion},
	{ID: "command-build", Area: AreaRepo, Title: "Build command configured", AddedInVersion: repoChecksAddedInVersion},
	{ID: "command-test", Area: AreaRepo, Title: "Test command configured", AddedInVersion: repoChecksAddedInVersion},
	{ID: "command-lint", Area: AreaRepo, Title: "Lint command configured", AddedInVersion: repoChecksAddedInVersion},
	{ID: "tracker-chosen", Area: AreaTracker, Title: "Issue tracker configured", AddedInVersion: repoChecksAddedInVersion},
	{ID: "tracker-team", Area: AreaTracker, Title: "Tracker team configured", AddedInVersion: repoChecksAddedInVersion},
	{ID: "merge-policy", Area: AreaRepo, Title: "Automatic merge rules configured", AddedInVersion: repoChecksAddedInVersion},
	{ID: "cron-plan", Area: AreaCrons, Title: "Planning cron enabled", AddedInVersion: repoChecksAddedInVersion},
	{ID: "cron-build", Area: AreaCrons, Title: "Build cron enabled", AddedInVersion: repoChecksAddedInVersion},
	{ID: "cron-verify", Area: AreaCrons, Title: "Verify cron enabled", AddedInVersion: repoChecksAddedInVersion},
	{ID: "cron-retro", Area: AreaCrons, Title: "Retrospective cron enabled", AddedInVersion: repoChecksAddedInVersion},
}

func evaluateRepoCheck(c Check, f Facts) Result {
	r := baseResult(c)
	if !f.RepoRegistered || f.RepoUnreadable != "" {
		r.Status = StatusBlocked
		r.Evidence = nonEmpty(f.RepoUnreadable, "checkout is not registered with bossd")
		r.Recommendation = "Register the repository before checking its configuration."
		r.Fix = commandFix(registerRepoCommand(f.WorkspacePath))
		return r
	}
	if strings.HasPrefix(c.ID, "cron-") {
		return evaluateRepoCron(c, f.Repo)
	}
	switch c.ID {
	case "repo-trusted":
		r.Status = StatusOK
		r.Evidence = fmt.Sprintf("repository %s is trusted", f.RepoID)
		if !f.Repo.IsTrusted {
			r.Status = StatusRecommended
			r.Evidence = fmt.Sprintf("repository %s is not trusted", f.RepoID)
			r.Recommendation = "Trust grants Codex project trust, Claude and Antigravity project configuration, and proof secrets for sessions. Enable it only for repositories you trust."
			r.Fix = commandFix("boss repo update " + shellQuotePath(f.RepoID) + " --trusted")
		}
	case "setup-script", "serve-script":
		return evaluateRepoScript(c, f)
	default:
		if f.Repo.ResolverError != "" {
			r.Status = StatusBlocked
			r.Evidence = "skill-config resolver: " + f.Repo.ResolverError
			r.Recommendation = "Repair the skill-config resolver and re-run boss init check."
			r.Fix = agentTaskFix("Inspect Node.js and .boss-skills.json resolver errors for repository " + f.RepoID + ".")
		} else {
			return evaluateRepoConfig(c, f.Repo)
		}
	}
	return r
}

func evaluateRepoScript(c Check, f Facts) Result {
	r := baseResult(c)
	value := f.Repo.SetupScript
	flag := "--setup-script"
	task := "Write a worktree setup script"
	if c.ID == "serve-script" {
		value = f.Repo.ServeScript
		flag = "--serve-script"
		task = "Write a serve script for UI proof"
	}
	r.Status = StatusOK
	r.Evidence = value
	if strings.TrimSpace(value) == "" {
		r.Status = StatusRecommended
		r.Evidence = fmt.Sprintf("repository %s has no %s", f.RepoID, c.ID)
		r.Recommendation = task + " so new sessions can prepare the checkout."
		r.Fix = agentTaskFix(task + " and store it with boss repo update " + shellQuotePath(f.RepoID) + " " + flag + " <script>.")
	}
	return r
}

func evaluateRepoConfig(c Check, f RepoFacts) Result {
	if strings.HasPrefix(c.ID, "command-") {
		return evaluateRepoCommand(c, f)
	}
	r := baseResult(c)
	r.Status = StatusOK
	switch c.ID {
	case "tracker-chosen":
		r.Evidence = "tracker: " + f.Tracker
		if f.TrackerReadiness != "ready" && f.TrackerReadiness != "needs-team" {
			r.Status = StatusMissing
			r.Evidence = "tracker is unconfigured"
			r.Recommendation = "Choose an issue tracker with boss init."
			r.Fix = commandFix("boss init")
		}
	case "tracker-team":
		r.Evidence = "tracker: " + f.Tracker + "; team: " + f.TrackerTeam
		switch f.TrackerReadiness {
		case "ready":
		case "needs-team":
			r.Status = StatusMissing
			r.Evidence = "Linear tracker has no team"
			r.Recommendation = "Select the backlog team in the existing skills configuration."
			r.Fix = agentTaskFix("Run boss init --merge --team <name> with the intended Linear backlog team.")
		default:
			r.Status = StatusBlocked
			r.Evidence = "choose a tracker before configuring its team"
			r.Recommendation = "Choose an issue tracker with boss init."
			r.Fix = commandFix("boss init")
		}
	case "merge-policy":
		r.Evidence = "merge policy: " + f.MergePolicy
		if f.MergePolicy != "rules" {
			r.Status = StatusRecommended
			r.Recommendation = "Verify parks every passing PR for boss pr approve or the TUI's [m]erge until verifyDefaults.merge.auto rules are merged to the base branch."
			action := "verifyDefaults.merge.auto rules to .boss-skills.json and merge that change to the base branch."
			task := "Add " + action
			if f.MergePolicy == "brake" {
				task = "Remove the ** verifyDefaults.alwaysHumanPaths entry, then add " + action
			}
			r.Fix = agentTaskFix(task)
		}
	}
	return r
}

func evaluateRepoCommand(c Check, f RepoFacts) Result {
	r := baseResult(c)
	key := strings.TrimPrefix(c.ID, "command-")
	cmd := f.Commands[key]
	r.Status = StatusOK
	r.Evidence = fmt.Sprintf("%s (source: %s)", cmd.Value, cmd.Source)
	if strings.TrimSpace(cmd.Value) == "" {
		r.Status = StatusMissing
		if key == "lint" {
			r.Status = StatusRecommended
		}
		r.Evidence = "no effective " + key + " command"
		r.Recommendation = "Declare commands." + key + " in .boss-skills.json."
		r.Fix = agentTaskFix("Declare the repository's commands." + key + " in .boss-skills.json.")
	}
	return r
}

func evaluateRepoCron(c Check, f RepoFacts) Result {
	r := baseResult(c)
	stage := strings.TrimPrefix(c.ID, "cron-")
	r.Fix = commandFix("boss init --cron " + stage)
	r.Recommendation = "Enable the " + stage + " pipeline cron with boss init --cron " + stage + "."
	if f.CronError != "" {
		r.Status = StatusBlocked
		r.Evidence = "cron store: " + f.CronError
		return r
	}
	cron := f.Crons[stage]
	names := sortedUniqueStrings(cron.Enabled)
	if len(names) > 0 {
		r.Status = StatusOK
		r.Evidence = "enabled cron jobs: " + strings.Join(names, ", ")
		r.Fix = nil
		r.Recommendation = ""
	} else {
		r.Status = StatusRecommended
		r.Evidence = "no enabled " + stage + " cron"
		if names = sortedUniqueStrings(cron.Disabled); len(names) > 0 {
			r.Evidence += "; disabled: " + strings.Join(names, ", ")
		}
	}
	return r
}
