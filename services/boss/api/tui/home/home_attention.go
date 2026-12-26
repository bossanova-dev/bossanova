package home

import (
	"slices"
	"strings"
	"unicode/utf8"

	"charm.land/bubbles/v2/table"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/bossalib/attention"
	"github.com/recurser/bossalib/displaystatus"
	"github.com/recurser/bossalib/kit/config"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// attentionBoard preserves the daemon's manual order within In progress. A
// session whose PR merged or closed stays there, struck through, until it is
// archived: hiding it lost sessions whose chat was still in use after the PR
// closed.
func attentionBoard(sessions []*pb.Session) []*pb.Session {
	out := make([]*pb.Session, 0, len(sessions))
	for _, s := range sessions {
		if s.GetArchivedAt() == nil {
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b *pb.Session) int {
		aa, ba := a.GetAttention(), b.GetAttention()
		an, bn := attention.NeedsYou(aa.GetKind()), attention.NeedsYou(ba.GetKind())
		if an != bn {
			if an {
				return -1
			}
			return 1
		}
		if !an {
			return 0
		}
		af, bf := aa.GetKind() == pb.AttentionKind_ATTENTION_KIND_FIX, ba.GetKind() == pb.AttentionKind_ATTENTION_KIND_FIX
		if af != bf {
			if af {
				return -1
			}
			return 1
		}
		return aa.GetSince().AsTime().Compare(ba.GetSince().AsTime())
	})
	return out
}

// Legacy-only boards retain their layout against an older daemon.
func (h Model) hasAttentionBoard() bool {
	for _, s := range h.Sessions {
		if s.GetAttention() != nil {
			return true
		}
	}
	return false
}

// showsSections reports whether the board titles its groups. A title only
// separates two groups, so a board with one group shows none, except when the
// group is a parent, whose title carries its rollup.
func (h Model) showsSections() bool {
	return slices.ContainsFunc(h.entries(), func(e boardEntry) bool { return e.section != "" })
}

// sectionHeaderRows is how many non-selectable rows open a group: a blank
// spacer, then the title. Every cursor and height helper counts it through
// entryLead, so the spacer can never strand the cursor.
const sectionHeaderRows = 2

// overlayBase is the first of the private-use runes that stand, one per line,
// for a line boardView draws across the columns. bubbles truncates every cell
// to its column, so the table holds the one-cell rune and boardView draws the
// text from that column to the table's right edge. Plane 16 keeps clear of the
// icons fonts put in the basic plane's private-use area.
const overlayBase = '\U0010F000'

// overlayMarker finds the marker on a rendered line and the line it stands for.
// Only blank space comes before a marker, so the same rune in a title is text.
func overlayMarker(plain string, overlays []overlayLine) (at int, line overlayLine, ok bool) {
	text := strings.TrimLeft(plain, " ")
	marker, _ := utf8.DecodeRuneInString(text)
	index := int(marker - overlayBase)
	if index < 0 || index >= len(overlays) {
		return 0, overlayLine{}, false
	}
	return len(plain) - len(text), overlays[index], true
}

// overlayLine is a line drawn across the columns: a group title as a rule, else
// muted text.
type overlayLine struct {
	text  string
	title bool
}

func (h *Model) overlayRow(line overlayLine) table.Row {
	cell := string(overlayBase + rune(len(h.layout.overlays)))
	h.layout.overlays = append(h.layout.overlays, line)
	return h.layout.project(table.Row{"", "", cell, "", ""})
}

// sectionRow is the row that opens a group with title.
func (h *Model) sectionRow(title string) table.Row {
	if h.Settings.HomeGrouping() != config.GroupByStatus {
		return h.overlayRow(overlayLine{text: title, title: true})
	}
	return h.layout.project(table.Row{"", "", ui.StyleEmphasis.Render(title), "", ""})
}

// boardView is the table with each group's title row redrawn as a rule from
// the REPO column's left edge to the table's right edge, the title centred in
// it, and each overlay line drawn from the NAME column to that edge.
func (h Model) boardView() string {
	view := h.Table.View()
	var overlays []overlayLine
	if h.layout != nil {
		overlays = h.layout.overlays
	}
	if len(overlays) == 0 && !h.showsSections() {
		return view
	}
	shift := 0
	for _, c := range h.Table.Columns() {
		if c.Title == "REPO" {
			shift = c.Width + ui.TableColumnGap
		}
	}
	lines := strings.Split(view, "\n")
	for i, line := range lines {
		plain := ansi.Strip(line)
		if at, overlay, ok := overlayMarker(plain, overlays); ok {
			lines[i] = drawOverlay(overlay, plain, at, shift)
			continue
		}
		for _, title := range []string{"NEEDS YOU", "IN PROGRESS"} {
			if !strings.Contains(line, ui.StyleEmphasis.Render(title)) {
				continue
			}
			left := max(0, strings.Index(plain, title)-shift)
			lines[i] = plain[:left] + sectionRule(title, ansi.StringWidth(plain)-left)
		}
	}
	return strings.Join(lines, "\n")
}

// drawOverlay replaces the marker at byte at, and all after it, with line.
// Everything before a marker is blank.
func drawOverlay(line overlayLine, plain string, at, shift int) string {
	width := ansi.StringWidth(plain)
	if line.title {
		left := max(0, at-shift)
		return plain[:left] + sectionRule(line.text, width-left)
	}
	text := ansi.Truncate(line.text, max(0, width-at), "…")
	pad := strings.Repeat(" ", max(0, width-at-ansi.StringWidth(text)))
	return plain[:at] + ui.StyleStatusMuted.Render(text) + pad
}

// sectionRule centres title in a muted light rule width cells wide. Without
// room for a rule on both sides it shows the title alone, cut to width.
func sectionRule(title string, width int) string {
	side := width - lipgloss.Width(title) - 2
	if side < 2 {
		return ui.StyleEmphasis.Render(ansi.Truncate(title, max(0, width), "…"))
	}
	return ui.StyleStatusMuted.Render(strings.Repeat("─", side/2)) + " " + ui.StyleEmphasis.Render(title) + " " + ui.StyleStatusMuted.Render(strings.Repeat("─", side-side/2))
}

// renderAttentionStatus styles a row's attention cell. working says an agent
// chat of the row's session is working now (the session's served display
// label). A daemon that serves the row's status phrase gets that phrase
// (ui.RenderStatusPhrase), its leading mark spun while working. Against an
// older daemon the cell keeps its kind's words. An
// outcome the row names (fix, ready) keeps its words and colour, but the
// spinner takes the place of its leading glyph: the PR may be ready, but the
// agent is still at it. A verified merge keeps its check mark, because the PR
// is mergeable whatever the agent is doing. A question or sign-off stays as it
// is, because the agent is waiting on the operator.
func (h Model) renderAttentionStatus(sess *pb.Session, working bool) string {
	a := sess.GetAttention()
	if cell, ok := ui.RenderStatusPhrase(a, h.Spinner, working); ok {
		return cell
	}
	lead := func(resting string) string {
		if working {
			return h.Spinner.View()
		}
		return resting
	}
	switch a.GetKind() {
	case pb.AttentionKind_ATTENTION_KIND_FIX:
		return ui.StyleStatusDanger.Render(lead("") + "fix")
	case pb.AttentionKind_ATTENTION_KIND_QUESTION:
		return ui.StyleStatusWarning.Render("? question")
	case pb.AttentionKind_ATTENTION_KIND_REVIEW:
		return ui.StyleStatusWarning.Render("waiting for you")
	case pb.AttentionKind_ATTENTION_KIND_MERGE:
		if a.GetIsUnverified() {
			return ui.StyleStatusSuccess.Render(lead("✓ ") + "ready")
		}
		return ui.StyleStatusSuccess.Render("✓ merge")
	default:
		return h.renderProgressStatus(a.GetProgressLabel())
	}
}

// renderProgressStatus styles an older daemon's in-progress label as
// ui.ProgressStatusStyle styles its state.
func (h Model) renderProgressStatus(label string) string {
	style, spin := ui.ProgressStatusStyle(label)
	if spin {
		label = h.Spinner.View() + label
	}
	return style.Render(ansi.Truncate(label, homeStatusWidth, "…"))
}

// showsAttentionStatus reports whether a row's STATUS cell reads its attention
// rather than its display status. A FIX whose own state is a failure reads that
// failure instead (displaystatus.FixShowsLabel), unless the daemon serves the
// row's status phrase, which names the fix in the board's one grammar.
func showsAttentionStatus(sess *pb.Session) bool {
	a := sess.GetAttention()
	if a == nil || a.GetKind() == pb.AttentionKind_ATTENTION_KIND_DONE {
		return false
	}
	if a.GetKind() != pb.AttentionKind_ATTENTION_KIND_FIX || !displaystatus.FixShowsLabel(sess) {
		return true
	}
	return a.GetStatusPhrase() != ""
}

// homeStatusColumnWidth is the STATUS column's text width for a board: the
// phrase budget when any row carries a served status phrase, so no phrase is
// ever cut, or homeStatusWidth for a board from a daemon that serves none, so
// it keeps its layout.
func homeStatusColumnWidth(sessions []*pb.Session) int {
	for _, sess := range sessions {
		if sess.GetAttention().GetStatusPhrase() != "" {
			return homePhraseStatusWidth
		}
	}
	return homeStatusWidth
}
