// Package sessiontree says which sessions belong together: a parent, a session
// or a ticket, and the sub-sessions under it. Each daemon names a
// sub-session's parent among its own sessions (parent_session_id) or as a
// ticket (parent_tracker_id), so only a client sees every sub-session of a
// ticket whose work spans machines, and the rollup is counted here. The one
// number a client cannot see, the merged sub-sessions a daemon has archived,
// the daemon sends (parent_archived_merged_count).
//
// The web's sessionNesting.ts holds the same rules; change the two together.
package sessiontree

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/recurser/bossalib/attention"
	"github.com/recurser/bossalib/displaystatus"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
)

// Rollup counts a parent's sub-sessions, the archived merged ones included.
type Rollup struct {
	Total    int
	Merged   int
	NeedsYou int
	Working  int
}

// String reads "4 of 6 merged · 1 needs you · 1 working", leaving out what is
// zero.
func (r Rollup) String() string {
	var parts []string
	if r.Total > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d merged", r.Merged, r.Total))
	}
	if r.NeedsYou == 1 {
		parts = append(parts, "1 needs you")
	} else if r.NeedsYou > 1 {
		parts = append(parts, fmt.Sprintf("%d need you", r.NeedsYou))
	}
	if r.Working > 0 {
		parts = append(parts, fmt.Sprintf("%d working", r.Working))
	}
	return strings.Join(parts, " · ")
}

// Family is one parent and its sub-sessions.
type Family struct {
	// Key identifies the family across reads.
	Key string
	// Name is the parent session's title, else the parent ticket.
	Name string
	// Ticket is the parent ticket, "" when the parent is not a ticket.
	Ticket string
	// Parent is the parent session, nil when the list holds none.
	Parent *pb.Session
	// Children are the sub-sessions the list holds.
	Children []*pb.Session
	// Archived counts the merged sub-sessions that are archived, so not listed.
	Archived int
	Rollup   Rollup
}

// Caption is the line a parent row carries, "ABC-210 · 4 of 6 merged · 1
// working": the rollup, led by the ticket unless the name is the ticket or
// header, the parent's own row, already shows it.
func (f *Family) Caption(header *pb.Session) string {
	rollup := f.Rollup.String()
	if f.Ticket == "" || f.Ticket == f.Name || header.GetTrackerId() == f.Ticket {
		return rollup
	}
	if rollup == "" {
		return f.Ticket
	}
	return f.Ticket + " · " + rollup
}

// Families is every family in one list of sessions.
type Families struct {
	All      []*Family
	parentOf map[string]*Family
	headedBy map[string]*Family
}

// ParentOf is the family the session is a sub-session of, or nil.
func (f Families) ParentOf(sessionID string) *Family { return f.parentOf[sessionID] }

// HeadedBy is the family the session is the parent of, or nil.
func (f Families) HeadedBy(sessionID string) *Family { return f.headedBy[sessionID] }

// NeedsPerson reports whether a session asks something of the person; a
// snoozed one does not.
func NeedsPerson(sess *pb.Session) bool {
	return sess.GetCallerSnooze() == nil && attention.NeedsYou(sess.GetAttention().GetKind())
}

// IsMerged reports whether a session's work has merged.
func IsMerged(sess *pb.Session) bool {
	return sess.GetState() == pb.SessionState_SESSION_STATE_MERGED || sess.GetDisplayLabel() == displaystatus.MergedLabel
}

// Name is a session's title without its tracker token, else its branch or id.
func Name(sess *pb.Session) string {
	title := cmp.Or(sess.GetTitle(), sess.GetBranchName(), sess.GetId())
	if ticket := sess.GetTrackerId(); ticket != "" {
		title = strings.Replace(title, "["+ticket+"]", "", 1)
	}
	return strings.Join(strings.Fields(title), " ")
}

// gathered is a family before it is counted.
type gathered struct {
	key      string
	ticket   string
	parent   *pb.Session
	children []*pb.Session
}

type gatherer struct {
	byID map[string]*pb.Session
	// families is in the order their first member was read.
	families []*gathered
	// headed is the family each parent session heads, by its id.
	headed map[string]*gathered
}

// isChild reports whether sess sits under a parent. Nesting is one level deep,
// so such a session heads nothing.
func (g *gatherer) isChild(sess *pb.Session) bool {
	return sess.GetParentTrackerId() != "" || g.byID[sess.GetParentSessionId()] != nil
}

// ticketKey keeps a tracker's keys apart per organization, and a GitHub issue
// number per repository.
func ticketKey(sess *pb.Session, ticket string) string {
	repo := ""
	if strings.HasPrefix(ticket, "GH-") {
		repo = cmp.Or(vcs.NormalizeRepoURL(sess.GetRepoOriginUrl()), sess.GetRepoOriginUrl())
	}
	return strings.Join([]string{"ticket", sess.GetOrganizationId(), repo, ticket}, ":")
}

// ticketParent is the session that heads a ticket's family: the oldest one a
// sub-session names as its parent that is not a sub-session itself.
func (g *gatherer) ticketParent(members []*pb.Session) *pb.Session {
	var parent *pb.Session
	for _, member := range members {
		named := g.byID[member.GetParentSessionId()]
		if named == nil || g.isChild(named) {
			continue
		}
		if parent == nil || named.GetCreatedAt().GetSeconds() < parent.GetCreatedAt().GetSeconds() {
			parent = named
		}
	}
	return parent
}

func (g *gatherer) gatherTickets(sessions []*pb.Session) {
	byKey := make(map[string]*gathered)
	for _, sess := range sessions {
		ticket := sess.GetParentTrackerId()
		if ticket == "" {
			continue
		}
		key := ticketKey(sess, ticket)
		family := byKey[key]
		if family == nil {
			family = &gathered{key: key, ticket: ticket}
			byKey[key] = family
			g.families = append(g.families, family)
		}
		family.children = append(family.children, sess)
	}
	for _, family := range g.families {
		if family.parent = g.ticketParent(family.children); family.parent != nil {
			g.headed[family.parent.GetId()] = family
		}
	}
}

// headedFamily is the family parent heads, made on first use.
func (g *gatherer) headedFamily(parent *pb.Session) *gathered {
	family := g.headed[parent.GetId()]
	if family == nil {
		family = &gathered{key: "session:" + parent.GetId(), parent: parent}
		g.headed[parent.GetId()] = family
		g.families = append(g.families, family)
	}
	return family
}

// archivedOf sums what each daemon has archived. A daemon counts its own
// archived sessions, and the rows of one family on it carry that count or part
// of it, so the largest stands for it.
func archivedOf(members []*pb.Session) int {
	byDaemon := make(map[string]int)
	for _, member := range members {
		daemon := member.GetDaemonId()
		byDaemon[daemon] = max(byDaemon[daemon], int(member.GetParentArchivedMergedCount()))
	}
	total := 0
	for _, count := range byDaemon {
		total += count
	}
	return total
}

func familyOf(g *gathered) *Family {
	members := g.children
	name := g.ticket
	if g.parent != nil {
		members = append([]*pb.Session{g.parent}, g.children...)
		name = Name(g.parent)
	}
	archived := archivedOf(members)
	rollup := Rollup{Total: len(g.children) + archived, Merged: archived}
	for _, child := range g.children {
		switch {
		case IsMerged(child):
			rollup.Merged++
		case NeedsPerson(child):
			rollup.NeedsYou++
		case child.GetHasActiveChat():
			rollup.Working++
		}
	}
	return &Family{
		Key:      g.key,
		Name:     name,
		Ticket:   g.ticket,
		Parent:   g.parent,
		Children: g.children,
		Archived: archived,
		Rollup:   rollup,
	}
}

// Gather groups sessions, everything the person can see, into families.
// Archived sessions are not part of the list. A parent session the list does
// not hold (archived, deleted or not visible) leaves its sub-session
// top-level.
func Gather(sessions []*pb.Session) Families {
	live := slices.DeleteFunc(slices.Clone(sessions), func(s *pb.Session) bool { return s.GetArchivedAt() != nil })
	g := &gatherer{byID: make(map[string]*pb.Session, len(live)), headed: make(map[string]*gathered)}
	for _, sess := range live {
		if id := sess.GetId(); id != "" {
			g.byID[id] = sess
		}
	}
	g.gatherTickets(live)
	for _, sess := range live {
		parent := g.byID[sess.GetParentSessionId()]
		if sess.GetParentTrackerId() == "" && parent != nil && !g.isChild(parent) {
			family := g.headedFamily(parent)
			family.children = append(family.children, sess)
		}
	}
	// A parent whose sub-sessions are all merged and archived still has a rollup.
	for _, sess := range live {
		if !g.isChild(sess) && sess.GetParentArchivedMergedCount() > 0 {
			g.headedFamily(sess)
		}
	}
	out := Families{parentOf: make(map[string]*Family), headedBy: make(map[string]*Family)}
	for _, found := range g.families {
		family := familyOf(found)
		out.All = append(out.All, family)
		for _, child := range family.Children {
			out.parentOf[child.GetId()] = family
		}
		if family.Parent != nil {
			out.headedBy[family.Parent.GetId()] = family
		}
	}
	return out
}
