package tmux

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const openCodeReadyMarker = "┃"

var (
	errMenuUnchecked    = errors.New("the pane could not be checked for a menu")
	errComposerNotClear = errors.New("the pane does not show an empty composer")
)

// CheckFreeComposer answers nil only when one capture of the pane shows no menu
// and an empty composer. It is the check for a send nobody is watching, so a
// pane it cannot read is refused: a direct send's checks read that as free
// (refuseOccupiedComposer, waitForReadyMarker).
func (c *Client) CheckFreeComposer(ctx context.Context, sessionName, readyMarker string, detector ModalDetector) error {
	styled, err := c.captureVisibleStyled(ctx, sessionName)
	if err != nil {
		return err
	}
	if detector == nil {
		return errMenuUnchecked
	}
	pane := plainText(styled)
	probeCtx, cancel := context.WithTimeout(ctx, modalProbeTimeout)
	defer cancel()
	isMenu, err := detector(probeCtx, []byte(pane))
	if err != nil {
		return fmt.Errorf("%w: %w", errMenuUnchecked, err)
	}
	if isMenu {
		return blockedByModalErr(sessionName, pane)
	}
	switch readFreeComposer(styled, readyMarker) {
	case composerBlank, composerPlaceholder:
		return nil
	case composerTyped:
		return composerOccupiedErr(sessionName)
	case composerUndrawn, composerUnstyled:
	}
	return fmt.Errorf("tmux session %q: %w", sessionName, errComposerNotClear)
}

// readFreeComposer reads one agent's composer so that blank and placeholder
// mean it is certainly empty. Whatever leaves room for doubt reads undrawn.
func readFreeComposer(styled, readyMarker string) composerReading {
	switch readyMarker {
	case openCodeReadyMarker:
		return readOpenCodeComposer(styled)
	case codexReadyMarker:
		// An empty Codex composer always draws a placeholder, and its end cannot
		// be seen, so a blank one may be a draft that opens with empty lines.
		if reading := readComposer(styled); reading != composerBlank && isAgentComposerDrawn(styled, readyMarker) {
			return reading
		}
		return composerUndrawn
	default:
		return readRuledComposer(styled, readyMarker)
	}
}

func isAgentComposerDrawn(styled, readyMarker string) bool {
	rows := strings.Split(plainText(styled), "\n")
	marker := composerMarkerIdx(rows)
	return marker != -1 && strings.HasPrefix(strings.TrimSpace(rows[marker]), readyMarker)
}

// readRuledComposer reads the box Claude and Antigravity draw. readComposer
// stops at the first blank row, below which a draft can go on; here every row
// down to the box's lower rule counts.
func readRuledComposer(styled, readyMarker string) composerReading {
	if isClaudeComposer(readyMarker) {
		readyMarker = sendPlanReadyMarker
	}
	if !isAgentComposerDrawn(styled, readyMarker) {
		return composerUndrawn
	}
	reading := readComposer(styled)
	if reading != composerBlank && reading != composerPlaceholder {
		return reading
	}
	rows := styledRows(styled)
	plain := make([]string, len(rows))
	for i, cells := range rows {
		plain[i] = cellText(cells)
	}
	first := composerMarkerIdx(plain)
	isDimSeen, cursorCells := false, 0
	for i := first; i < len(rows); i++ {
		if isHorizontalRule(strings.TrimSpace(plain[i])) {
			// The cursor on a draft's only letter has no dim text beside it, as
			// the cursor on a placeholder's first letter does.
			if cursorCells > 1 || (cursorCells == 1 && !isDimSeen) {
				return composerTyped
			}
			return reading
		}
		cells := rows[i]
		if i == first {
			cells = afterIDESelectionPill(afterMarkerGlyph(cells))
		}
		for _, cell := range cells {
			switch {
			case unicode.IsSpace(cell.r):
			case cell.dim:
				isDimSeen = true
			case cell.inverse:
				cursorCells++
			default:
				return composerTyped
			}
		}
	}
	return composerUndrawn
}

// openCodePlaceholder opens the text OpenCode shows in an empty composer, up
// to the ellipsis, which its versions spell differently.
const openCodePlaceholder = "Ask anything"

// readOpenCodeComposer reads OpenCode's composer by its shape, because its
// placeholder is a colour rather than dim. The box is the run of "┃" rows that
// ends at a "╹▀▀▀" row: padding, the text, padding, and a status row. Only the
// columns above that last row count, since a sidebar can stand beside the box.
func readOpenCodeComposer(styled string) composerReading {
	rows := strings.Split(plainText(styled), "\n")
	bottom, left, width := -1, 0, 0
	for i := len(rows) - 1; i >= 0 && bottom == -1; i-- {
		before, edge, isFound := strings.Cut(rows[i], "╹▀")
		if !isFound {
			continue
		}
		bottom, left = i, utf8.RuneCountInString(before)
		for _, r := range "▀" + edge {
			if r != '▀' {
				break
			}
			width++
		}
	}
	var box []string
	for i := bottom - 1; i >= 0; i-- {
		row := []rune(rows[i])
		if len(row) <= left || string(row[left]) != openCodeReadyMarker {
			break
		}
		row = row[left+1:]
		box = append(box, strings.TrimSpace(string(row[:min(len(row), width)])))
	}
	// box runs upwards: status row, padding, text, padding.
	if len(box) < 4 || box[0] == "" || box[1] != "" || box[len(box)-1] != "" {
		return composerUndrawn
	}
	reading := composerBlank
	for _, text := range box[2 : len(box)-1] {
		switch {
		case text == "":
		case reading == composerBlank && strings.HasPrefix(text, openCodePlaceholder):
			reading = composerPlaceholder
		default:
			return composerTyped
		}
	}
	return reading
}
