// The kind and reason a Needs you row shows.

package home

import (
	"charm.land/bubbles/v2/table"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/display"
	"github.com/recurser/bossalib/attention"
	"github.com/recurser/bossalib/displaystatus"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// The REASON column's text bounds.
const (
	homeReasonMinWidth = 16
	homeReasonMaxWidth = 80
)

// askMarks are each kind's own shape and colour beside its word, so the four
// read apart without either alone.
var askMarks = map[pb.AttentionKind]struct {
	mark  string
	style lipgloss.Style
}{
	pb.AttentionKind_ATTENTION_KIND_QUESTION: {"? ", ui.StyleStatusInfo},
	pb.AttentionKind_ATTENTION_KIND_FIX:      {attention.ProblemMark, ui.StyleStatusDanger},
	pb.AttentionKind_ATTENTION_KIND_REVIEW:   {"✎ ", ui.StyleStatusReview},
	pb.AttentionKind_ATTENTION_KIND_MERGE:    {"✓ ", ui.StyleStatusSuccess},
}

// renderAskKind is the STATUS cell of a row that needs a person: the kind's
// mark and word. An unverified merge asks in warning, not success. While an
// agent chat of the session is working, a fix or an unverified merge swaps its
// mark for the spinner: the agent is still at it. ok is false for a kind that
// asks nothing.
func (h Model) renderAskKind(a *pb.SessionAttention, working bool) (string, bool) {
	m, ok := askMarks[a.GetKind()]
	if !ok {
		return "", false
	}
	unverified := a.GetKind() == pb.AttentionKind_ATTENTION_KIND_MERGE && a.GetIsUnverified()
	if unverified {
		m.mark, m.style = "? ", ui.StyleStatusWarning
	}
	if working && (unverified || a.GetKind() == pb.AttentionKind_ATTENTION_KIND_FIX) {
		m.mark = h.Spinner.View()
	}
	return m.style.Render(m.mark + attention.AskLabel(a.GetKind())), true
}

// rowReason is sess's REASON cell: what its ask is about. A fix from a daemon
// that says nothing reads the state that needs fixing, where the row has one. A
// row already merging, archiving or finished asks nothing.
func (h Model) rowReason(sess *pb.Session) string {
	if h.IsArchiving(sess.GetId()) || h.isMerging(sess.GetId()) || displaystatus.IsStateEndingLabel(sess.GetDisplayLabel()) {
		return ""
	}
	reason := attention.AskReason(sess.GetAttention())
	if reason == "" && sess.GetAttention().GetKind() == pb.AttentionKind_ATTENTION_KIND_FIX && displaystatus.FixShowsLabel(sess) {
		return sess.GetDisplayLabel()
	}
	return reason
}

// reasonColumnWidth is the width the REASON column wants, or 0 for a board
// with nothing to explain.
func (h Model) reasonColumnWidth(sessions []*pb.Session) int {
	reasons := make([]string, len(sessions))
	asking := false
	for i, sess := range sessions {
		reasons[i] = h.rowReason(sess)
		asking = asking || reasons[i] != ""
	}
	if !asking {
		return 0
	}
	return display.MaxColWidth("REASON", reasons, homeReasonMaxWidth) + ui.TableColumnSep
}

// fitNameAndReason shares the board's width between the NAME and REASON
// columns, returning NAME's width and REASON's, which is 0 for a board with
// nothing to explain. Such a board also narrows its STATUS column.
func (h *Model) fitNameAndReason(sessions []*pb.Session, nameWidth int, grouped bool, repos, prLabels []string) (name, reason int) {
	reason = h.reasonColumnWidth(sessions)
	if reason > 0 {
		h.layout.statusWidth = askBoardStatusWidth(sessions, h.layout.statusWidth)
	}
	if !grouped || h.tableAvailWidth() <= 0 {
		return nameWidth, reason
	}
	repoWidth := display.MaxColWidth("REPO", repos, 20) + ui.TableColumnSep
	other := 1 + repoWidth + (display.MaxColWidth("PR", prLabels, 8) + ui.TableColumnSep) + (h.layout.statusWidth + ui.TableColumnSep) + 5
	space := h.tableAvailWidth() - other
	if reason == 0 {
		return min(nameWidth, max(homeNameMinWidth(h.Width), space)), 0
	}
	nameWidth = min(nameWidth, h.shownNameWidth(sessions, h.layout.trackerIDWidth))
	return askColumnWidths(space, repoWidth, nameWidth, homeNameMinWidth(h.Width), reason)
}

// padRow gives row an empty cell for every column past the ones it names.
func padRow(row table.Row, columns int) table.Row {
	for len(row) < columns {
		row = append(row, "")
	}
	return row
}

// shownNameWidth is the NAME column's width for the text its cells draw: the
// shortened titles with their labels, and the rows under them. A board with a REASON
// column sizes NAME to it, so the reason gets what a full title would waste.
func (h Model) shownNameWidth(sessions []*pb.Session, idWidth int) int {
	width := len("IN PROGRESS")
	for _, sess := range sessions {
		name := ui.SessionListTitle(sess, idWidth)
		if labels := renderSessionLabelsInline(sess.GetLabels()); labels != "" {
			name += "  " + labels
		}
		width = max(width, ansi.StringWidth(name))
		if h.hasEndpointRow(sess) {
			width = max(width, ansi.StringWidth(ui.SessionEndpointLabels(sess)))
		}
		if sess.GetAttention() != nil {
			continue
		}
		// A row with no attention draws its hints under its title.
		for _, hint := range append(ui.SessionWarningHintTexts(sess), ui.WaitingHintLine(h.sessionWaitingReason(sess), ui.WaitingBadgeSuperseded(sess))) {
			width = max(width, ansi.StringWidth(hint))
		}
	}
	return width + ui.TableColumnSep
}

// askColumnWidths shares space between the title and the reason: the title
// keeps its text while the reason has a third of the room. A title the reason
// would cut makes REPO give way instead, by leaving no room for it.
func askColumnWidths(space, repo, nameWant, nameMin, reasonWant int) (name, reason int) {
	share := func(space int) (int, int) {
		floor := min(reasonWant, max(homeReasonMinWidth, space/3))
		name := min(nameWant, max(nameMin, space-floor))
		return name, min(reasonWant, max(homeReasonMinWidth, space-name-ui.TableColumnGap))
	}
	if name, reason := share(space); name == nameWant {
		return name, reason
	}
	return share(space + repo)
}

// askBoardStatusWidth narrows STATUS to the longest text it shows on a board
// with a REASON column, so the reason gets the room. budget is the width the
// board would have without one, and stays the ceiling.
func askBoardStatusWidth(sessions []*pb.Session, budget int) int {
	mark := ansi.StringWidth(ui.NewStatusSpinner().View())
	// An archive or merge in flight draws over any row.
	width := mark + len("archiving")
	for _, sess := range sessions {
		a := sess.GetAttention()
		if a == nil {
			// Its cell may be a daemon phase, which the usual width holds.
			width = max(width, homeStatusWidth)
		}
		text := attention.AskLabel(a.GetKind())
		if text == "" {
			text = a.GetStatusPhrase()
		}
		if text == "" {
			text = sess.GetDisplayLabel()
		}
		width = max(width, mark+ansi.StringWidth(text))
	}
	return min(width, budget)
}

// reasonColumn is the REASON column, dropped after PR and REPO.
func reasonColumn(width int) ui.ResponsiveColumn {
	return ui.ResponsiveColumn{Col: table.Column{Title: "REASON", Width: width}, Priority: 2, MinWidth: homeReasonMinWidth}
}
