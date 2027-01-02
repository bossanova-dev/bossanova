package userturn

import (
	"regexp"
	"strings"
)

// What bossd tells an agent by itself. bossd sends these very texts.
const (
	// LimitEnded is for a chat that waited for its usage limit to end.
	LimitEnded = "Your usage limit has ended. Go on from where you stopped."
	// ResumeLost is for a turn that a lost connection cut short.
	ResumeLost = "Transient API error detected (connection lost mid-response). Resume the interrupted work: continue from committed state; do not restart completed work."
)

// runLine is the line a schedule's run carries: when it ran, and the schedule's
// name (services/bossd/internal/cron).
const runLine = `(?:Scheduled|Manual) run · [^\n·]+ · ([^\n]+?)`

var (
	runRe = regexp.MustCompile(`^` + runLine + `\n\n`)
	// commandRunRe is that line behind a command, which has to stay first.
	commandRunRe = regexp.MustCompile(`\n\n\(` + runLine + `\)$`)
	// sameCodeRe is what services/bossd/api/daemon/same_code.go tells an agent.
	sameCodeRe = regexp.MustCompile(`^Bossanova: (?:the session|this session and|don't stack this session on) “`)
)

// ownNotice recognizes what bossd tells an agent to have it go on.
func ownNotice(text string) (Turn, bool) {
	switch {
	case text == LimitEnded:
		return event(SourceBossanova, "Went on after the usage limit", "")
	case text == ResumeLost:
		return event(SourceBossanova, "Went on after a lost connection", "")
	case sameCodeRe.MatchString(text):
		return event(SourceBossanova, "Told about another session that changes the same code", "")
	}
	return Turn{}, false
}

// runOf is the schedule whose run text is, as its sender: a person wrote the
// prompt once, and did not say it now. The line comes last only behind a
// command, so a message that ends by quoting a run stays the person's.
func runOf(text string) *Sender {
	m := runRe.FindStringSubmatch(text)
	if command := UnquoteLeadingPath(text); m == nil && (strings.HasPrefix(command, "/") || strings.HasPrefix(command, "$")) {
		m = commandRunRe.FindStringSubmatch(text)
	}
	if m == nil {
		return nil
	}
	return &Sender{IsScript: true, Name: strings.TrimSpace(m[1])}
}
