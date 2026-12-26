// The home board's rows: which sessions stand alone, which sit under a
// parent's row and which name their parent instead. The rules are the web's
// (boardRows.ts, sessionBoard.ts): a sub-session that needs the person is
// always a row, under NEEDS YOU when the board is grouped by status, else in
// its group, whatever is folded or hidden.

package home

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/recurser/bossalib/attention"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/sessiontree"
)

// boardEntry is one selectable row and the lines that go with it.
type boardEntry struct {
	// sess is the row's session, nil on a parent row that has none of its own.
	sess *pb.Session
	// family is the family the row heads or is drawn in.
	family *sessiontree.Family
	// head marks the family's parent row, nested a sub-session under it.
	head, nested bool
	// foldable marks a row of a family with sub-sessions to fold, folded a
	// parent row that has them folded.
	foldable, folded bool
	// anchor is the session that places this row on the board, so the one
	// alt+up and alt+down move.
	anchor *pb.Session
	group  string
	// section titles the group the row opens; sectionRollup is under it.
	section, sectionRollup string
	// crumb names the parent of a sub-session drawn away from it.
	crumb string
	// rollup is under a parent row, note under its last sub-session.
	rollup, note string
}

// boardKey identifies a row across rebuilds.
type boardKey struct{ session, family, group string }

func (e boardEntry) key() boardKey {
	k := boardKey{session: e.sess.GetId(), group: e.group}
	if e.family != nil {
		k.family = e.family.Key
	}
	return k
}

const (
	groupNeeds    = "needs"
	groupProgress = "progress"
)

// boardBlock is rows that stay together: a session, or a parent row and the
// sub-sessions under it. It sits where its first member was read.
type boardBlock struct {
	entries []boardEntry
	pos, at int
}

// familyBlock is what one family draws outside NEEDS YOU.
type familyBlock struct {
	family *sessiontree.Family
	header *pb.Session
	kids   []*pb.Session
	// pulled counts the sub-sessions drawn under NEEDS YOU instead.
	pulled, at int
}

// asking is a parent session that itself needs the person.
type asking struct {
	family *sessiontree.Family
	sess   *pb.Session
	at     int
}

type boardBuilder struct {
	h        Model
	mode     string
	grouping string
	families sessiontree.Families
	// order is each session's place in the board's order.
	order  map[*pb.Session]int
	total  int
	groups map[string][]boardBlock
	blocks []*familyBlock
	byKey  map[*sessiontree.Family]*familyBlock
	asked  []asking
	// repositories names each repository group.
	repositories map[string]string
}

// arrange turns the visible sessions, in board order, into the board's rows.
// Families are gathered from every session, so a rollup counts what a search
// leaves out.
func (h Model) arrange(visible []*pb.Session) []boardEntry {
	b := &boardBuilder{
		h:        h,
		mode:     h.Settings.SubSessionsMode(),
		grouping: h.Settings.HomeGrouping(),
		families: sessiontree.Gather(h.Sessions),
		order:    make(map[*pb.Session]int, len(h.Sessions)),
		total:    len(h.Sessions),
		groups:   make(map[string][]boardBlock),
		byKey:    make(map[*sessiontree.Family]*familyBlock),

		repositories: make(map[string]string),
	}
	for i, sess := range h.Sessions {
		b.order[sess] = i
	}
	if b.grouping == config.GroupByParent {
		return b.byParent(visible)
	}
	for _, sess := range visible {
		b.place(sess)
	}
	b.placeAsking()
	b.placeFamilies()
	return b.titled()
}

func (b *boardBuilder) groupOf(sess *pb.Session) string {
	switch b.grouping {
	case config.GroupByStatus:
		if attention.NeedsYou(sess.GetAttention().GetKind()) {
			return groupNeeds
		}
		return groupProgress
	case config.GroupByMachine:
		return sess.GetDaemonId()
	case config.GroupByRepository:
		return b.repositoryKey(sess)
	default:
		return ""
	}
}

// repositoryKey tells two repositories with one name apart by their origin, as
// the web's repository filter does, and remembers the name to title the group.
func (b *boardBuilder) repositoryKey(sess *pb.Session) string {
	name := sess.GetRepoDisplayName()
	key := cmp.Or(strings.ToLower(vcs.NormalizeRepoURL(sess.GetRepoOriginUrl())), name)
	b.repositories[key] = name
	return key
}

func (b *boardBuilder) add(group string, at int, entries ...boardEntry) {
	pos := b.total + at
	for i := range entries {
		entries[i].group = group
		if entries[i].sess != nil {
			pos = min(pos, b.order[entries[i].sess])
		}
	}
	b.groups[group] = append(b.groups[group], boardBlock{entries: entries, pos: pos, at: at})
}

func (b *boardBuilder) block(family *sessiontree.Family, at int) *familyBlock {
	found := b.byKey[family]
	if found == nil {
		found = &familyBlock{family: family, at: at}
		b.byKey[family] = found
		b.blocks = append(b.blocks, found)
	}
	return found
}

// place puts one session on its own row, or sets it aside for its family.
func (b *boardBuilder) place(sess *pb.Session) {
	at := b.order[sess]
	parent, headed := b.families.ParentOf(sess.GetId()), b.families.HeadedBy(sess.GetId())
	nests := b.mode != config.SubSessionsFlat
	byStatus := b.grouping == config.GroupByStatus
	row := boardEntry{sess: sess, anchor: sess}
	if parent != nil {
		row.family, row.crumb = parent, parent.Name
	}
	switch {
	case parent != nil && nests && byStatus && sessiontree.NeedsPerson(sess):
		b.add(groupNeeds, at, row)
		b.block(parent, at).pulled++
	case parent != nil && nests:
		block := b.block(parent, at)
		block.kids = append(block.kids, sess)
	case headed == nil || !nests:
		b.add(b.groupOf(sess), at, row)
	case byStatus && b.groupOf(sess) == groupNeeds:
		b.asked = append(b.asked, asking{family: headed, sess: sess, at: at})
	default:
		b.block(headed, at).header = sess
	}
}

// placeAsking draws each parent that needs the person under NEEDS YOU. With
// nothing left to nest, that row carries the rollup; else its sub-sessions keep
// a parent row of their own further down.
func (b *boardBuilder) placeAsking() {
	for _, ask := range b.asked {
		found := b.byKey[ask.family]
		if found != nil && len(found.kids) > 0 {
			b.add(groupNeeds, ask.at, boardEntry{sess: ask.sess, anchor: ask.sess})
			continue
		}
		block := b.block(ask.family, ask.at)
		block.header = ask.sess
		b.addFamily(groupNeeds, *block)
		block.family = nil
	}
}

func (b *boardBuilder) placeFamilies() {
	for _, block := range b.blocks {
		switch {
		case block.family == nil:
		case b.grouping == config.GroupByStatus:
			b.addFamily(groupProgress, *block)
		default:
			b.spread(*block)
		}
	}
}

// spread draws a parent row once in each group its members are in, with that
// group's sub-sessions.
func (b *boardBuilder) spread(block familyBlock) {
	members := block.kids
	if block.header != nil {
		members = append([]*pb.Session{block.header}, block.kids...)
	}
	seen := make(map[string]bool)
	for _, member := range members {
		group := b.groupOf(member)
		if seen[group] {
			continue
		}
		seen[group] = true
		part := block
		part.header, part.kids = nil, nil
		if block.header != nil && b.groupOf(block.header) == group {
			part.header = block.header
		}
		for _, kid := range block.kids {
			if b.groupOf(kid) == group {
				part.kids = append(part.kids, kid)
			}
		}
		b.addFamily(group, part)
	}
}

func needingPerson(sessions []*pb.Session) []*pb.Session {
	return slices.DeleteFunc(slices.Clone(sessions), func(s *pb.Session) bool { return !sessiontree.NeedsPerson(s) })
}

// earliest is the member the board read first.
func (b *boardBuilder) earliest(members ...*pb.Session) *pb.Session {
	var found *pb.Session
	for _, sess := range members {
		if sess != nil && (found == nil || b.order[sess] < b.order[found]) {
			found = sess
		}
	}
	return found
}

// addFamily draws a parent row and the sub-sessions under it.
func (b *boardBuilder) addFamily(group string, block familyBlock) {
	family := block.family
	drawn := block.kids
	if b.mode == config.SubSessionsHidden {
		drawn = needingPerson(drawn)
	}
	canFold := b.mode == config.SubSessionsNested && len(drawn) > 0
	open := !b.h.FoldedParents[family.Key]
	if canFold && !open {
		drawn = needingPerson(drawn)
	}
	anchor := b.earliest(append([]*pb.Session{block.header}, block.kids...)...)
	head := boardEntry{
		sess: block.header, family: family, head: true, anchor: anchor,
		foldable: canFold, folded: canFold && !open,
		rollup: family.Caption(block.header),
	}
	entries := append(make([]boardEntry, 0, 1+len(drawn)), head)
	for _, kid := range drawn {
		row := boardEntry{sess: kid, family: family, nested: true, foldable: canFold, anchor: kid}
		if sessiontree.NeedsPerson(kid) {
			row.crumb = family.Name
		}
		entries = append(entries, row)
	}
	if open {
		entries[len(entries)-1].note = familyNote(block.pulled, family.Archived)
	}
	b.add(group, block.at, entries...)
	// A folded or hidden sub-session still places its family.
	if anchor != nil {
		last := len(b.groups[group]) - 1
		b.groups[group][last].pos = b.order[anchor]
	}
}

// familyNote says why a parent draws fewer rows than its rollup counts.
func familyNote(pulled, archived int) string {
	var parts []string
	if pulled > 0 {
		parts = append(parts, fmt.Sprintf("%d in NEEDS YOU", pulled))
	}
	if archived > 0 {
		parts = append(parts, fmt.Sprintf("%d merged and archived", archived))
	}
	return strings.Join(parts, " · ")
}

func (b *boardBuilder) groupTitle(group string) string {
	switch b.grouping {
	case config.GroupByStatus:
		if group == groupNeeds {
			return "NEEDS YOU"
		}
		return "IN PROGRESS"
	case config.GroupByMachine:
		return b.h.machineLabel(group)
	case config.GroupByRepository:
		return cmp.Or(b.repositories[group], "No repository")
	default:
		return ""
	}
}

// titled concatenates the groups in order. A title only separates two groups,
// so a board with one group shows none.
func (b *boardBuilder) titled() []boardEntry {
	keys := make([]string, 0, len(b.groups))
	for key := range b.groups {
		keys = append(keys, key)
	}
	// NEEDS YOU sorts ahead of IN PROGRESS, other groups by title.
	slices.SortFunc(keys, func(x, y string) int {
		if b.grouping == config.GroupByStatus {
			return cmp.Compare(x, y)
		}
		return cmp.Or(cmp.Compare(b.groupTitle(x), b.groupTitle(y)), cmp.Compare(x, y))
	})
	var out []boardEntry
	for _, key := range keys {
		blocks := b.groups[key]
		slices.SortStableFunc(blocks, func(x, y boardBlock) int {
			return cmp.Or(cmp.Compare(x.pos, y.pos), cmp.Compare(x.at, y.at))
		})
		start := len(out)
		for _, block := range blocks {
			out = append(out, block.entries...)
		}
		if len(keys) > 1 {
			out[start].section = b.groupTitle(key)
		}
	}
	return out
}

// byParent draws one group per parent, its own session first and every other
// member a row, then the sessions with no parent.
func (b *boardBuilder) byParent(visible []*pb.Session) []boardEntry {
	members := make(map[*sessiontree.Family][]*pb.Session)
	for _, sess := range visible {
		family := cmp.Or(b.families.ParentOf(sess.GetId()), b.families.HeadedBy(sess.GetId()))
		members[family] = append(members[family], sess)
	}
	families := slices.Clone(b.families.All)
	slices.SortStableFunc(families, func(x, y *sessiontree.Family) int {
		return cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	var out []boardEntry
	for _, family := range families {
		if len(members[family]) > 0 {
			out = append(out, b.parentGroup(family, members[family])...)
		}
	}
	grouped := len(out) > 0
	start := len(out)
	for _, sess := range members[nil] {
		out = append(out, boardEntry{sess: sess, anchor: sess})
	}
	if grouped && len(out) > start {
		out[start].section = "No parent"
	}
	return out
}

func (b *boardBuilder) parentGroup(family *sessiontree.Family, sessions []*pb.Session) []boardEntry {
	heads := func(s *pb.Session) int {
		if b.families.HeadedBy(s.GetId()) != nil {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(sessions, func(x, y *pb.Session) int { return cmp.Compare(heads(x), heads(y)) })
	var out []boardEntry
	for _, sess := range sessions {
		if b.mode == config.SubSessionsHidden && sess != family.Parent && !sessiontree.NeedsPerson(sess) {
			continue
		}
		out = append(out, boardEntry{sess: sess, family: family, anchor: sess, group: family.Key})
	}
	if len(out) == 0 {
		out = []boardEntry{{family: family, head: true, group: family.Key}}
	}
	out[0].section = family.Name
	out[0].sectionRollup = family.Caption(family.Parent)
	return out
}
