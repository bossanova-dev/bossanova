package tmux

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// grokInfoRowRe matches the row Grok draws under its composer: the model, the
// permission mode, the context used and a hint, or, for a shell command, a
// label and the hint. A narrow pane cuts it from the right.
var grokInfoRowRe = regexp.MustCompile(`^\S.* · (?:.*\d[kM]? / \d|ctrl\+o transcript|/transcript)`)

// grokQueuedRe matches the info row while messages wait behind a running turn.
var grokQueuedRe = regexp.MustCompile(` · \d+ queued(?: |$)`)

// grokMenuFooter opens the last row of Grok's completion menu, which takes the
// info row's place and is drawn under a rule of its own.
const grokMenuFooter = "↑/↓ navigate"

// grokPlanFooter opens the last row of Grok's plan approval prompt.
const grokPlanFooter = "a approve · "

// grokScrollbarRe matches the bar a Grok composer draws down its right edge
// once it holds more rows than it can show, and the styling after it, which
// carries over to the next row.
var grokScrollbarRe = regexp.MustCompile(`[\x{2580}-\x{259F}]((?:\x1b\[[0-9;]*m|\s)*)$`)

// grokStyledMarker is the prompt marker for a styled capture. Grok draws typed
// text in the default colour, and a composer with no styling reads as one whose
// text might be a placeholder. Grok never has one there, because its prompt
// suggestions are switched off, so the marker carries a code that says the
// capture is styled.
const grokStyledMarker = "\x1b[39m" + sendPlanReadyMarker

// grokStatusRows bounds how far up the info row is looked for: a status line
// the user configured in Grok can sit below it.
const grokStatusRows = 8

// boxGrokComposer returns a Grok pane with its composer drawn between two
// rules, as Claude draws its own, so the same readers serve both. Grok draws
// no border: its info row comes straight after the text, where it would read
// as more of it. A pane without a Grok composer is returned as it is.
//
// The first row always gets the prompt marker: Grok swaps it for "!" while the
// user types a shell command, and a long draft scrolls it out of view.
func boxGrokComposer(pane, marker string) string {
	rows := strings.Split(pane, "\n")
	plain := strings.Split(plainText(pane), "\n")
	if len(plain) != len(rows) {
		return pane
	}
	top, bottom, isDrawn := grokComposerRows(plain)
	if !isDrawn {
		return withoutGrokEcho(pane, plain)
	}
	const rule = "────────"
	box := slices.Clone(rows[top:bottom])
	for i := range box {
		box[i] = grokScrollbarRe.ReplaceAllString(box[i], "$1")
	}
	if strings.HasPrefix(plain[top], sendPlanReadyMarker) {
		box[0] = strings.Replace(box[0], sendPlanReadyMarker, marker, 1)
	} else {
		box[0] = marker + " " + box[0]
	}
	if !isHorizontalRule(plain[bottom]) {
		box = append(box, rule)
	}
	return strings.Join(slices.Concat(rows[:top], []string{rule}, box, rows[bottom:]), "\n")
}

// withoutGrokEcho drops the prompt marker from sent messages while Grok's plan
// approval takes the composer's place. That prompt draws no marker of its own,
// so the message that led to it would read as the composer still holding it.
func withoutGrokEcho(pane string, plain []string) string {
	last := lastDrawnRow(plain)
	if last < 0 || !strings.HasPrefix(strings.TrimSpace(plain[last]), grokPlanFooter) {
		return pane
	}
	return strings.ReplaceAll(pane, sendPlanReadyMarker, " ")
}

// grokComposerRows finds the composer's rows, from top up to but not including
// bottom. Rows after the first are indented under it.
func grokComposerRows(plain []string) (top, bottom int, isDrawn bool) {
	bottom = grokComposerEnd(plain)
	for i := bottom - 1; i >= 0; i-- {
		row := plain[i]
		switch {
		case strings.HasPrefix(row, sendPlanReadyMarker), strings.HasPrefix(row, shellModePrefix):
			return i, bottom, true
		case strings.HasPrefix(row, "  "), strings.TrimSpace(row) == "":
		default:
			isScrolled := i+1 < bottom && grokScrollbarRe.MatchString(plain[i+1])
			return i + 1, bottom, isScrolled
		}
	}
	return 0, 0, false
}

// grokComposerEnd is the row just under Grok's composer, or 0 when the pane
// shows none.
func grokComposerEnd(plain []string) int {
	last := lastDrawnRow(plain)
	if last < 0 {
		return 0
	}
	if strings.HasPrefix(strings.TrimSpace(plain[last]), grokMenuFooter) {
		for i := last; i >= 0; i-- {
			if isHorizontalRule(plain[i]) {
				return i
			}
		}
		return 0
	}
	for i := last; i >= max(last-grokStatusRows, 0); i-- {
		if grokInfoRowRe.MatchString(plain[i]) {
			return i
		}
	}
	return 0
}

// lastDrawnRow is the index of the last row with anything on it, or -1.
func lastDrawnRow(plain []string) int {
	last := len(plain) - 1
	for last >= 0 && strings.TrimSpace(plain[last]) == "" {
		last--
	}
	return last
}

// grokPlaceholderOf reports whether composer text is what Grok 1.0.116 draws
// for a paste of text: its line count, or its size when it is few lines but
// over 10,000 bytes.
func grokPlaceholderOf(box, text string) bool {
	switch box = strings.TrimSpace(box); {
	case box == "[Pasted: "+strconv.Itoa(strings.Count(strings.TrimSuffix(text, "\n"), "\n")+1)+" lines]":
		return true
	case len(text) >= 1_000_000:
		return box == "[Pasted: "+strconv.FormatFloat(float64(len(text))/1_000_000, 'f', 1, 64)+" MB]"
	default:
		return box == "[Pasted: "+strconv.Itoa(len(text)/1000)+" KB]"
	}
}

// grokShowsQueue reports whether rows from the composer down say that messages
// are queued. Grok's minimal screen does not show which.
func grokShowsQueue(rows []string) bool {
	return slices.ContainsFunc(rows, func(row string) bool {
		return grokInfoRowRe.MatchString(row) && grokQueuedRe.MatchString(row)
	})
}

// captureComposer is CapturePane for reading the composer.
func (c *Client) captureComposer(ctx context.Context, sessionName string) (string, error) {
	pane, err := c.CapturePane(ctx, sessionName)
	return boxGrokComposer(pane, sendPlanReadyMarker), err
}
