package home

import (
	"cmp"
	"maps"

	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/sessiontree"
)

// entries are the board's rows: the ones laid out, or what laying out would
// draw.
func (h Model) entries() []boardEntry {
	if h.hasTableLayout() {
		return h.layout.entries
	}
	return h.arrange(h.BoardSessions())
}

// entryLead counts the lines above an entry's own row: a blank spacer and the
// title when it opens a group, and the group's rollup.
func entryLead(e boardEntry) int {
	n := 0
	if e.section != "" {
		n = sectionHeaderRows
	}
	if e.sectionRollup != "" {
		n++
	}
	return n
}

// entryTrail counts the lines under an entry's own row.
func (h Model) entryTrail(e boardEntry) int {
	n := 0
	if e.sess != nil {
		n = h.SubRowCount(e.sess)
	}
	for _, line := range []string{e.crumb, e.rollup, e.note} {
		if line != "" {
			n++
		}
	}
	return n
}

// selectedEntryIndex is the entry the cursor is on, or in the lines under.
func (h Model) selectedEntryIndex(entries []boardEntry) (int, bool) {
	cursor := h.Table.Cursor()
	if h.hasTableLayout() && cursor >= 0 && cursor < len(h.layout.rowEntry) {
		if i := h.layout.rowEntry[cursor]; i >= 0 {
			return i, true
		}
	}
	return h.entryIndexAt(entries, cursor)
}

func (h Model) entryIndexAt(entries []boardEntry, cursor int) (int, bool) {
	row := 0
	for i, e := range entries {
		row += entryLead(e)
		next := row + 1 + h.entryTrail(e)
		if cursor >= row && cursor < next {
			return i, true
		}
		row = next
	}
	return 0, false
}

func (h Model) selectedEntry() (boardEntry, bool) {
	if len(h.Sessions) == 0 {
		return boardEntry{}, false
	}
	entries := h.entries()
	i, ok := h.selectedEntryIndex(entries)
	if !ok {
		return boardEntry{}, false
	}
	return entries[i], true
}

// SelectedSession is the session under the cursor, nil on a parent row that has
// no session of its own.
func (h Model) SelectedSession() *pb.Session {
	e, _ := h.selectedEntry()
	return e.sess
}

// SelectedParent identifies the parent row under the cursor that has no session
// of its own, so a rebuilt Home can return to it.
func (h Model) SelectedParent() string {
	if e, ok := h.selectedEntry(); ok && e.sess == nil && e.family != nil {
		return e.family.Key
	}
	return ""
}

func (h Model) sessionIndexForTableCursor(cursor int) (int, bool) {
	entries := h.entries()
	i, ok := h.entryIndexAt(entries, cursor)
	if !ok {
		return 0, false
	}
	for index, sess := range h.BoardSessions() {
		if sess == entries[i].sess {
			return index, true
		}
	}
	return 0, false
}

// primarySessionRows are the selectable rows.
func (h Model) primarySessionRows() []int {
	if h.hasTableLayout() {
		return h.layout.primaryRows
	}
	entries := h.entries()
	rows := make([]int, 0, len(entries))
	row := 0
	for _, e := range entries {
		row += entryLead(e)
		rows = append(rows, row)
		row += 1 + h.entryTrail(e)
	}
	return rows
}

func (h Model) TableDataRowCount() int {
	if h.hasTableLayout() {
		return len(h.layout.rowEntry)
	}
	rows := 0
	for _, e := range h.entries() {
		rows += entryLead(e) + 1 + h.entryTrail(e)
	}
	return rows
}

// entryRowIndex is entry i's table row.
func (h Model) entryRowIndex(i int) int {
	rows := h.primarySessionRows()
	if i < 0 || i >= len(rows) {
		return -1
	}
	return rows[i]
}

// TableCursorForSessionIndex returns the row of the i-th of BoardSessions, or
// -1 when it is out of range or not drawn.
func (h Model) TableCursorForSessionIndex(sessionIndex int) int {
	sessions := h.BoardSessions()
	if sessionIndex < 0 || sessionIndex >= len(sessions) {
		return -1
	}
	for i, e := range h.entries() {
		if e.sess == sessions[sessionIndex] {
			return h.entryRowIndex(i)
		}
	}
	return -1
}

// tableCursorForSessionID returns the table cursor row for the session with the
// given id, or (-1, false) when no drawn row matches (including the empty id).
func (h Model) TableCursorForSessionID(id string) (int, bool) {
	if id == "" {
		return -1, false
	}
	if h.hasTableLayout() {
		row, ok := h.layout.sessionRows[id]
		if !ok {
			return -1, false
		}
		return row, true
	}
	for i, e := range h.entries() {
		if e.sess.GetId() == id {
			return h.entryRowIndex(i), true
		}
	}
	return -1, false
}

// rowForKey finds the row a key names: its session, else its parent row, in the
// same group when the parent is drawn in more than one.
func (h Model) rowForKey(k boardKey) (int, bool) {
	if row, ok := h.TableCursorForSessionID(k.session); ok {
		return row, true
	}
	if k.family == "" {
		return -1, false
	}
	found := -1
	for i, e := range h.entries() {
		if !e.head || e.family.Key != k.family {
			continue
		}
		if found < 0 || e.group == k.group {
			found = i
		}
	}
	if found < 0 {
		return -1, false
	}
	return h.entryRowIndex(found), true
}

// reveal unfolds the parent holding a session the operator is being returned to.
func (h *Model) reveal(sessionID string) {
	family := sessiontree.Gather(h.Sessions).ParentOf(sessionID)
	if family == nil || !h.FoldedParents[family.Key] {
		return
	}
	h.FoldedParents = maps.Clone(h.FoldedParents)
	delete(h.FoldedParents, family.Key)
	h.BuildTableRows()
}

// setFolded folds or unfolds the parent of the selected row, leaving the cursor
// on the parent row.
func (h Model) setFolded(folded bool) Model {
	e, ok := h.selectedEntry()
	if !ok || !e.foldable || h.FoldedParents[e.family.Key] == folded {
		return h
	}
	// Copy before writing: the map is shared with the models this one was
	// copied from.
	next := maps.Clone(h.FoldedParents)
	if next == nil {
		next = make(map[string]bool)
	}
	if folded {
		next[e.family.Key] = true
	} else {
		delete(next, e.family.Key)
	}
	h.FoldedParents = next
	h.BuildTableRows()
	if row, ok := h.rowForKey(boardKey{family: e.family.Key, group: e.group}); ok {
		h.moveCursor(row)
	}
	h.Table.SetHeight(h.TableHeight())
	return h
}

func (h *Model) normalizeTableCursor(previousCursor int) {
	if h.hasTableLayout() {
		h.moveCursor(h.layout.normalizedCursor(h.Table.Cursor(), previousCursor))
		return
	}
	if rows := h.primarySessionRows(); len(rows) > 0 {
		h.moveCursor(nearestRow(rows, h.Table.Cursor(), previousCursor))
	}
}

// nearestRow is the selectable row at cursor, else the next one in the
// direction of travel, else the one above.
func nearestRow(rows []int, cursor, previous int) int {
	above := rows[0]
	for _, row := range rows {
		switch {
		case row <= cursor:
			above = row
		case cursor > previous:
			return row
		}
		if row == cursor {
			return row
		}
	}
	return above
}

// rowPrefix marks a parent row that folds and indents a sub-session under it.
func rowPrefix(e boardEntry) string {
	switch {
	case e.nested:
		return "  └ "
	case e.head && e.folded:
		return "▸ "
	case e.head && e.foldable:
		return "▾ "
	}
	return ""
}

// crumbIndent lines a crumb up under its row's title.
func crumbIndent(e boardEntry) string {
	if e.nested {
		return "    "
	}
	return "  "
}

// measuredName is an entry's row as measured for the NAME column. A decorated
// row counts its tracker id, so the mark or indent never cuts its title short.
func (h Model) measuredName(e boardEntry) string {
	if e.sess == nil {
		return rowPrefix(e) + e.family.Name
	}
	if prefix := rowPrefix(e); prefix != "" {
		return prefix + ui.SessionListTitle(e.sess, h.layout.trackerIDWidth)
	}
	return cmp.Or(e.sess.GetTitle(), e.sess.GetBranchName())
}
