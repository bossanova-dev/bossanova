package main

import (
	"regexp"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/plugin/agenterr"
	"github.com/recurser/bossalib/contract/plugin/statusdetect"
)

// pane is a captured `grok --minimal` screen, without styling or blank lines.
//
// Minimal mode prints the conversation into the scrollback and draws one live
// region at the bottom. That is either the composer,
//
//	⠸ Responding… 3.5s                              4.1s ⇣1.34k
//	❯ typed text
//	Grok 4.6 · auto-review · 1.3k / 500k (1%) · ctrl+o transcript
//
// where an idle chat reads "minimal · /help" and a background job "○ 1 command
// still running" instead of the spinner, or something that replaced it: a
// question or permission panel under a "┃" gutter, the plan approval keys, the
// folder trust question, or the sign-in screen. Earlier user turns also start
// with "❯ " and finished tool calls with "◆ ", so only the bottom is read.
type pane struct {
	lines []string
	// panel is the gutter panel's lines, without the gutter; nil when none.
	panel []string
}

const (
	panelGutter    = "┃"
	composerMark   = "❯"
	trustQuestion  = "Do you trust the contents of this directory?"
	signInWaiting  = "Waiting for approval…"
	retryFailed    = "Retry failed: "
	liveRegionRows = 8
)

var (
	// activityRe is the running line above the composer: a braille spinner, or
	// a "◆" step that ends in a running timer.
	activityRe = regexp.MustCompile(`^(?:[\x{2800}-\x{28FF}] \S|◆ .*\s\d+(?:\.\d+)?[smh](?:\s+⇣\S+)?$)`)
	// backgroundRe counts jobs that will wake the agent when they finish.
	backgroundRe = regexp.MustCompile(`^○ .*\bstill running\b`)
	// openTextRowRe is a panel's free-text row once it has the cursor. Grok
	// draws it without the gutter when it is long or takes several choices, and
	// then wraps the words onto lines indented to match.
	openTextRowRe = regexp.MustCompile(`^\s+z [\[(].[\])] ❯`)
	wrappedTextRe = regexp.MustCompile(`^\s{8,}\S`)
	// scrollbarRe is the bar a field with more words than it can show draws.
	scrollbarRe = regexp.MustCompile(`\s+[\x{2580}-\x{259F}]$`)
)

func readPane(content []byte) pane {
	var p pane
	for line := range strings.SplitSeq(string(statusdetect.StripANSI(content)), "\n") {
		if line = strings.TrimRight(line, " \t\r"); line != "" {
			p.lines = append(p.lines, line)
		}
	}
	top := len(p.lines)
	for i := top - 1; i >= 0; i-- {
		if openTextRowRe.MatchString(p.lines[i]) {
			top = i
			break
		}
		if !wrappedTextRe.MatchString(p.lines[i]) {
			break
		}
	}
	for top > 0 && strings.HasPrefix(p.lines[top-1], panelGutter) {
		top--
	}
	for _, line := range p.lines[top:] {
		p.panel = append(p.panel, strings.TrimPrefix(line, panelGutter))
	}
	return p
}

// tail is the last n lines.
func (p pane) tail(n int) []string { return p.lines[max(len(p.lines)-n, 0):] }

// composer is the index of the composer's first line, or -1 when something
// else has the bottom of the pane. The status line is always below it.
func (p pane) composer() int {
	if p.isAsking() || p.isTrustPrompt() || p.isSignIn() {
		return -1
	}
	for i := len(p.lines) - 2; i >= 0; i-- {
		if strings.HasPrefix(p.lines[i], composerMark) {
			return i
		}
	}
	return -1
}

// isAsking reports a question, permission or plan approval waiting on the user.
func (p pane) isAsking() bool { return p.question() != nil }

func (p pane) isTrustPrompt() bool {
	return containsLine(p.tail(liveRegionRows), trustQuestion)
}

// isSignIn reports the screen a signed-out grok opens on: a link to approve in
// a browser.
func (p pane) isSignIn() bool {
	return len(p.lines) > 0 && strings.TrimSpace(p.lines[len(p.lines)-1]) == signInWaiting
}

// isWorking reports a running turn or background job. A question drawn while a
// spinner still turns is the user's to answer, so it is not work.
func (p pane) isWorking() bool {
	composer := p.composer()
	if composer < 1 {
		return false
	}
	for i := composer - 1; i >= max(composer-liveRegionRows, 0); i-- {
		line := p.lines[i]
		if activityRe.MatchString(line) || backgroundRe.MatchString(line) {
			return true
		}
		if strings.HasPrefix(line, composerMark) || strings.HasPrefix(line, "Worked for ") {
			return false
		}
	}
	return false
}

// usageLimit finds the plan or credit limit that ended the newest turn: Grok's
// own "Retry failed:" line under it, or the panel that offers to buy more.
func (p pane) usageLimit(now time.Time) (isLimited bool, resetAt *time.Time) {
	var candidates []string
	if q := p.question(); q != nil {
		if containsAny(q.GetText(), usageMarkers) {
			candidates = append(candidates, q.GetText())
		}
	} else if composer := p.composer(); composer > 0 {
		for i := composer - 1; i >= 0 && !strings.HasPrefix(p.lines[i], composerMark); i-- {
			if strings.HasPrefix(p.lines[i], retryFailed) {
				// A narrow pane wraps the message onto the lines below.
				candidates = append(candidates, strings.Join(p.lines[i:composer], " "))
			}
		}
	}
	for _, text := range candidates {
		if !isUsageLimit(text, now) {
			continue
		}
		if at, ok := agenterr.ParseResetTime(text, now); ok {
			return true, &at
		}
		return true, nil
	}
	return false, nil
}

func containsLine(lines []string, want string) bool {
	for _, line := range lines {
		if strings.Contains(line, want) {
			return true
		}
	}
	return false
}
