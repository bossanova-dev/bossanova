package attention

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The sentences that name a PR's fault or a merge: the check, the branch or the
// run. A list shows each one as the row's reason, so each stays near 80
// characters. RowStatus reads the two prefixes below off a paused repair.
//
// No dated apiversion bump, and why: Session.attention.sentence is prose for a
// person, read by the version-skewed TUI and web through bosso. No client
// parses these words, and a down-convert would only restore the generic text.
// See docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.

const (
	conflictPrefix = "Conflicts with "
	// plainConflict stands in when the base branch is unknown.
	plainConflict = "Merge conflict"
	// ChangesRequestedSentence names a PR whose review asked for changes.
	ChangesRequestedSentence = "Review requested changes"
	// checkListMaxRunes bounds the check names a sentence spells out.
	checkListMaxRunes = 40
)

// ConflictSentence names the branch the PR conflicts with.
func ConflictSentence(base string) string {
	if base == "" {
		return plainConflict
	}
	return conflictPrefix + base
}

func isConflictSentence(sentence string) bool {
	return strings.HasPrefix(sentence, conflictPrefix) || strings.HasPrefix(sentence, plainConflict)
}

// checkList names failed checks, each once, as far as checkListMaxRunes
// allows, and counts the rest. It is empty for no names.
func checkList(names []string) string {
	var unique []string
	for _, name := range names {
		if name = singleLine(name); name != "" && !slices.Contains(unique, name) {
			unique = append(unique, name)
		}
	}
	if len(unique) == 0 {
		return ""
	}
	list := capRunes(unique[0], checkListMaxRunes)
	shown := 1
	for _, name := range unique[1:] {
		if utf8.RuneCountInString(list+", "+name) > checkListMaxRunes {
			break
		}
		list += ", " + name
		shown++
	}
	if rest := len(unique) - shown; rest > 0 {
		list += " and " + strconv.Itoa(rest) + " more"
	}
	return list
}

// FailingSentence names the failed checks.
func FailingSentence(checks []string) string {
	if list := checkList(checks); list != "" {
		return list + " failing"
	}
	return "Checks failing"
}

// RepairFault is what automatic repair was last working on.
type RepairFault struct {
	// IsConflict, IsChangesRequested and IsFailing say what the PR shows.
	IsConflict         bool
	IsChangesRequested bool
	IsFailing          bool
	Base               string
	FailingChecks      []string
}

// RepairExhaustedSentence says what still stands after the last attempt.
func RepairExhaustedSentence(f RepairFault, attempts int) string {
	after := " after " + strconv.Itoa(attempts) + " repair attempts"
	switch {
	case f.IsConflict && f.Base != "":
		return "Still conflicts with " + f.Base + after
	case f.IsChangesRequested:
		return "Review still requests changes" + after
	case f.IsFailing:
		if list := checkList(f.FailingChecks); list != "" {
			return list + " still failing" + after
		}
		return "Checks still failing" + after
	default:
		return "Automatic repair gave up" + after
	}
}

// SignedOutSentence names the agent whose login failed.
func SignedOutSentence(agent string) string {
	if agent == "" {
		agent = "The agent"
	}
	return agent + " cannot sign in · log in again on this machine"
}

// mergeSentenceFor counts the checks that passed, and says so when verify has
// not passed the head. One another chat built only counts them.
func mergeSentenceFor(in Input) string {
	if in.ChecksTotal <= 0 {
		return mergeSentence
	}
	checks := strconv.Itoa(in.ChecksTotal) + " checks passed"
	if in.ChecksTotal == 1 {
		checks = "1 check passed"
	}
	if in.HasBuilder && !in.Verified {
		return checks
	}
	if in.Verified {
		return checks + ", ready to merge"
	}
	return checks + ", not verified"
}
