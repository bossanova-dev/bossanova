package attention

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The sentences that name a PR's fault or a merge, in words that need no
// knowledge of verify or repair: what is wrong, and why it is a person's turn.
// A list shows each one as the row's reason, so each stays near 100
// characters. RowStatus reads a paused repair's fault off its opening words.
//
// No dated apiversion bump, and why: Session.attention.sentence is prose for a
// person, read by the version-skewed TUI and web through bosso. Clients read
// the alert key, not these words, and a down-convert would only restore the
// unclear text. See docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.

const (
	conflictWithPrefix = "It conflicts with "
	// plainConflict stands in when the base branch is unknown.
	plainConflict = "It has a merge conflict"
	// changesRequested names a PR whose review on GitHub asked for changes.
	changesRequested = "Its review asked for changes"
	reviewFound      = "The review found "
	// LostAgentSentence is a run whose agent went away.
	LostAgentSentence = "Its agent stopped before it was done."
	// DraftSentence is a draft PR that nothing will mark ready.
	DraftSentence = "It is still a draft, so its review can’t start."
	// checkListMaxRunes bounds the check names a sentence spells out.
	checkListMaxRunes = 40
)

// The opening words an older daemon used, which its paused repairs still send.
const (
	oldConflictPrefix   = "Conflicts with "
	oldPlainConflict    = "Merge conflict"
	oldChangesRequested = "Review requested changes"
)

func hasAnyPrefix(sentence string, prefixes ...string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(sentence, p) })
}

func isConflictSentence(sentence string) bool {
	return hasAnyPrefix(sentence, conflictWithPrefix, plainConflict, oldConflictPrefix, oldPlainConflict)
}

func isFindingsSentence(sentence string) bool {
	return hasAnyPrefix(sentence, changesRequested, reviewFound, oldChangesRequested)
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

// Fault is what a PR shows that an agent can fix.
type Fault struct {
	// IsConflict, IsChangesRequested and IsFailing say what the PR shows.
	IsConflict         bool
	IsChangesRequested bool
	IsFailing          bool
	Base               string
	FailingChecks      []string
	// IsReview says that only Bossanova's own review failed, with this many
	// problems, or 0 when it gave no count.
	IsReview       bool
	ReviewProblems int
}

// NoFixer is why no agent is fixing a fault.
type NoFixer int

const (
	// NoFixerRunning is a fault nothing has picked up.
	NoFixerRunning NoFixer = iota
	// NoFixerInRepo is a repository whose automatic repair is off.
	NoFixerInRepo
	// NoFixerPaused is a session whose automatic repair is paused.
	NoFixerPaused
)

// problem names the fault, what an agent would do about it, and whether that is
// done to one thing.
func (f Fault) problem() (what, doing, object string) {
	switch {
	case f.IsConflict && f.Base != "":
		return conflictWithPrefix + f.Base, "resolving", "it"
	case f.IsConflict:
		return plainConflict, "resolving", "it"
	case f.IsChangesRequested:
		return changesRequested, "making", "them"
	case f.IsReview && f.ReviewProblems == 1:
		return reviewFound + "1 problem", "fixing", "it"
	case f.IsReview && f.ReviewProblems > 1:
		return reviewFound + strconv.Itoa(f.ReviewProblems) + " problems", "fixing", "them"
	case f.IsReview:
		return reviewFound + "problems", "fixing", "them"
	default:
		return "Its checks fail" + inBrackets(checkList(f.FailingChecks)), "fixing", "them"
	}
}

func inBrackets(list string) string {
	if list == "" {
		return ""
	}
	return " (" + list + ")"
}

// FaultSentence says what is wrong with the PR and why no agent is on it.
func FaultSentence(f Fault, why NoFixer) string {
	what, doing, object := f.problem()
	switch why {
	case NoFixerInRepo:
		return what + ". Agents don’t fix that by themselves in this repository."
	case NoFixerPaused:
		return what + ". Automatic fixes are paused for this session."
	default:
		return what + ", and no agent is " + doing + " " + object + "."
	}
}

// RepairDueSentence says what is wrong with a PR an agent is about to take.
func RepairDueSentence(f Fault) string {
	what, doing, object := f.problem()
	return what + ". An agent starts " + doing + " " + object + " in a few minutes."
}

// SupervisedSentence says which session looks after a fault, and what it is.
func SupervisedSentence(supervisor, fault string) string {
	if supervisor = strings.TrimSpace(supervisor); supervisor == "" {
		supervisor = "The session that started this one"
	}
	return supervisor + " looks after this. " + strings.TrimSpace(fault)
}

// ConflictSentence names the branch the PR conflicts with.
func ConflictSentence(base string) string {
	return FaultSentence(Fault{IsConflict: true, Base: base}, NoFixerRunning)
}

// RepairExhaustedSentence says what still stands after the last attempt.
func RepairExhaustedSentence(f Fault, attempts int) string {
	tried := "An agent tried " + strconv.Itoa(attempts) + " times and couldn’t "
	switch {
	case f.IsConflict && f.Base != "":
		return tried + "resolve the conflict with " + f.Base + "."
	case f.IsConflict:
		return tried + "resolve the conflict."
	case f.IsChangesRequested:
		return tried + "make the changes its review asked for."
	case f.IsReview:
		return tried + "fix what the review found."
	case f.IsFailing:
		return tried + "fix the checks" + inBrackets(checkList(f.FailingChecks)) + "."
	default:
		return tried + "fix this pull request."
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
