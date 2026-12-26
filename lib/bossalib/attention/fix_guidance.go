package attention

import (
	"slices"
	"strings"
	"unicode/utf8"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// fixGuidance is what an operator reads about one fault: what went wrong, in
// words that need no knowledge of verify, and what they can do about it.
type fixGuidance struct{ problem, choice string }

// parkFixGuidance covers every known park code that is not a sign-off.
var parkFixGuidance = map[string]fixGuidance{
	ParkCodeTicketNeedsPerson: {
		"The ticket is waiting for your answer, so this pull request is on hold.",
		"Answer the ticket, or label it for build.",
	},
	ParkCodeTicketNotSelected: {
		"Verify is not set up to check this ticket, so it will not merge the pull request.",
		"Merge the pull request yourself.",
	},
	ParkCodePartial: {
		"Only part of the ticket was built.",
		"Ask a chat to finish the rest.",
	},
	ParkCodeLedgerOpen: {
		"The pull request's checklist is not finished.",
		"Ask a chat to finish it.",
	},
	"verify-post-failed": {
		"Verify finished, but could not save its result to the pull request.",
		"Read verify's note on the pull request. If you are happy with it, accept the pull request:",
	},
	"ci-absent": {
		"No CI checks ran on the latest commit, so verify will not merge it.",
		"Merge the pull request yourself, or ask a chat to get CI running.",
	},
	codeTrialPolicy: {
		"Verify ran with trial rules, and a trial can never merge.",
		"Archive this session. Verify then checks the pull request again with the normal rules.",
	},
	"repair-exhausted": {
		"Automatic repair tried several times and gave up.",
		"Open a chat and tell the agent how to fix it.",
	},
	"extension-failed": {
		"Verify could not finish, because one of its own checks failed to run. The pull request itself may be fine.",
		"If you are happy with the pull request, accept it without that check:",
	},
	"cannot-assess": {
		"Verify could not find enough evidence to judge this pull request.",
		"Ask a chat to add the missing evidence, or accept the pull request without it:",
	},
	"no-session": {
		"Verify passed this pull request, but could not find the session that built it on this machine, so it was not merged.",
		"Merge the pull request yourself.",
	},
	"worktree-diverged": {
		"This session has work that is not in the pull request.",
		"Ask a chat to push that work, or accept the pull request without it:",
	},
	"worktree-unsynced": {
		"Verify could not update this session's files to match the pull request.",
		"Ask a chat to bring its files up to date, then accept the pull request:",
	},
}

// waivableFixCodes are the faults an operator may accept as they stand, with
// the command that does it: the command follows their choice.
var waivableFixCodes = []string{"extension-failed", "cannot-assess", "verify-post-failed", "worktree-diverged", "worktree-unsynced"}

var unknownParkGuidance = fixGuidance{
	"Verify stopped for a reason this version of boss does not know.",
	"Open the pull request on GitHub to see why.",
}

// FixGuidance says what is wrong with a session that needs a fix, one line per
// fault, and what the operator can do about it. approve is the command that
// accepts the PR as it stands. It never names a confidence level: a fault
// stands whatever verify thinks of the rest.
func FixGuidance(a *pb.SessionAttention, approve string) (problems []string, choice string) {
	codes := ParkFailureCodes(a.GetParkCodes())
	for _, code := range codes {
		guidance := guidanceFor(code, a.GetSentence())
		if !slices.Contains(problems, guidance.problem) {
			problems = append(problems, guidance.problem)
		}
		// Nothing can be approved while a trial's park stands.
		if choice != "" && code != codeTrialPolicy {
			continue
		}
		choice = guidance.choice
		if slices.Contains(waivableFixCodes, code) {
			choice += "\n  " + approve
		}
	}
	if len(problems) > 0 {
		return problems, choice
	}
	sentence := strings.TrimSpace(a.GetSentence())
	if sentence == "" {
		sentence = genericFixSentence
	}
	return []string{endSentence(sentence)}, alertChoice(a)
}

const codeTrialPolicy = "trial-policy"

func guidanceFor(code, sentence string) fixGuidance {
	guidance, ok := parkFixGuidance[code]
	if !ok {
		return unknownParkGuidance
	}
	// The sentence names the selection rule the ticket failed, then the advice
	// that suits it.
	if problem, advice, found := strings.Cut(sentence, " · "); found && code == ParkCodeTicketNotSelected {
		return fixGuidance{endSentence(problem), endSentence(strings.ToUpper(advice[:1]) + advice[1:])}
	}
	return guidance
}

// alertChoice is what an operator can do about a fault that is not a verify
// park.
func alertChoice(a *pb.SessionAttention) string {
	// computeFix offers to dismiss a fault, and not to resume it, only once the
	// session's files are gone.
	if can := a.GetActions(); slices.Contains(can, pb.AttentionAction_ATTENTION_ACTION_DISMISS) && !slices.Contains(can, pb.AttentionAction_ATTENTION_ACTION_RESUME) {
		return "This session's files are gone, so no chat can carry on with it. Archive it."
	}
	key := a.GetAlertKey()
	short := fixShort(key, a.GetSentence())
	switch {
	case short == "conflict", key == MergeConflictAlertKey, strings.HasPrefix(key, stuckWaitPrefix+"conflict:"):
		return "Ask a chat to resolve the conflict."
	case short == "failing":
		return "Ask a chat to fix the checks."
	case short == "findings":
		return "Ask a chat to deal with the review comments."
	case short == "agent auth":
		return "Sign the agent in again, then open a chat and tell it to carry on."
	case short == "disk full":
		return "Free some disk space, then open a chat and tell the agent to carry on."
	default:
		return "Open a chat and tell the agent how to go on."
	}
}

func endSentence(s string) string {
	if last, _ := utf8.DecodeLastRuneInString(s); strings.ContainsRune(".!?…", last) {
		return s
	}
	return s + "."
}
