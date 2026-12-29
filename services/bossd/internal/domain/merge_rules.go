package domain

import "time"

// MergeRule is one rule of a repository's base branch by which pull requests
// merge without a person.
type MergeRule struct {
	// ID names the rule: a changed one has another.
	ID string
	// Source is the rule as the file has it.
	Source string
	Name   string
	Level  string
	Area   string
	// Paths are globs that hold every file of a pull request it merges.
	Paths []string
	// Since is the first day it counts from, as in "2026-12-02".
	Since string
	// Merged is how many it merged since then, nil when that is not known.
	Merged *int
	// PausedAt is set once a change under its paths was reverted.
	PausedAt *time.Time
	// RevertedPR is the pull request that was reverted, 0 when it is not known.
	RevertedPR int
}

// MergedPR is one pull request the person merged.
type MergedPR struct {
	Number   int
	Title    string
	URL      string
	MergedAt time.Time
}

// MergeRuleSuggestion is a rule the person's own merges suggest.
type MergeRuleSuggestion struct {
	Name  string
	Level string
	// Path is the glob the rule is for.
	Path   string
	Merged []MergedPR
}

// MergeRulesReport is what a repository's rules did, and may become.
type MergeRulesReport struct {
	Rules []MergeRule
	// AlwaysAsk are globs of the files a person always reviews.
	AlwaysAsk  []string
	Suggestion *MergeRuleSuggestion
}

// MergeRuleAnswers is what the person said about a repository's suggestions.
type MergeRuleAnswers struct {
	RepoID string
	// SuggestedPath is the open suggestion's, shown since SuggestedAt.
	SuggestedPath string
	SuggestedAt   time.Time
	// Dismissed are the paths never to suggest.
	Dismissed []string
	// ChangeSessionID is the session whose pull request changes the rules.
	ChangeSessionID string
}

// PRReply is when the person last wrote to the agent of a ready pull request.
type PRReply struct {
	Number int
	At     time.Time
}
