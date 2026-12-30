package main

import (
	"bytes"
	"os"
	"path/filepath"
)

// The stub asks the operator a question when its worktree carries a
// .stub-question file. The interactive pane prints the file behind a fixed
// prefix and then stays open, and HasQuestionPrompt recognises that prefix in
// the captured pane, so bossd's tmux poller reports the chat as QUESTION
// through the same pane-grammar path a real runner takes. A worktree without
// the file gets the plain `true` pane, which exits at once.
//
// A .stub-pane file keeps a pane open without asking anything, for tests and
// measurements that need live chats. The pane draws an empty composer and reads
// whatever is sent to it, so the daemon can deliver a plan to it. "working"
// also appends a line every second, so the pane changes as a busy agent's does;
// anything else stays quiet, as an idle one's does.
const (
	questionFileName = ".stub-question"
	// questionPrefix has no trailing space: tmux strips trailing blanks from a
	// captured line, so an empty question would otherwise never match.
	questionPrefix = "stub asks:"
	paneFileName   = ".stub-pane"
)

// questionScript prints the question file (its path is $1) behind the prefix
// and keeps the pane open for a day; archiving or stopping the chat kills the
// pane before then.
const questionScript = "printf '" + questionPrefix + " '; cat \"$1\"; echo; exec sleep 86400"

// paneScript reads the pane file (its path is $1) once, at launch, so the marker
// can be rewritten for the next chat in the same worktree.
const paneScript = `if [ -t 0 ]; then stty -echo; fi
if [ "$(cat "$1")" = working ]; then
  (n=0; while :; do n=$((n+1)); printf 'stub working %d\n❯ \n' "$n"; sleep 1; done) &
else
  printf 'stub idle\n❯ '
fi
while IFS= read -r line; do printf '\n❯ '; done
kill $! 2>/dev/null`

func interactiveArgv(worktreePath string) []string {
	if argv := interactiveFixtureArgv(); argv != nil {
		return argv
	}
	if worktreePath == "" {
		return []string{"true"}
	}
	for _, marker := range []struct{ name, script string }{
		{questionFileName, questionScript},
		{paneFileName, paneScript},
	} {
		path := filepath.Join(worktreePath, marker.name)
		if _, err := os.Stat(path); err == nil {
			return []string{"sh", "-c", marker.script, "sh", path}
		}
	}
	return []string{"true"}
}

func hasQuestion(pane []byte) bool {
	for _, line := range bytes.Split(pane, []byte("\n")) {
		if bytes.HasPrefix(line, []byte(questionPrefix)) {
			return true
		}
	}
	return false
}
