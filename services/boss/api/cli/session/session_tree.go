// `boss ls --tree`: sub-sessions listed under their parent.

package session

import (
	"context"

	"charm.land/bubbles/v2/table"
	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/internal/domain/display"
	"github.com/recurser/boss/internal/domain/rpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/sessiontree"
)

const (
	// The table columns the tree rewrites, as runLS declares them.
	lsIDColumn, lsTitleColumn, lsStateColumn, lsPRColumn = 0, 1, 2, 4

	lsTitleMax = 30
)

// treeSource is the list a tree's rollups count: the listed sessions, or with a
// filter on, a second read without it.
func treeSource(ctx context.Context, c Client, allDaemons bool, req *pb.ListSessionsRequest, listed []*pb.Session) ([]*pb.Session, error) {
	if req.RepoId == nil && len(req.GetStates()) == 0 && len(req.GetLabelIds()) == 0 {
		return listed, nil
	}
	unfiltered := &pb.ListSessionsRequest{}
	if allDaemons {
		sessions, _, err := c.ListSessionsWithReadFailures(ctx, unfiltered, rpc.SessionReadOptions{})
		return sessions, err
	}
	return c.ListSessions(ctx, unfiltered, rpc.SessionReadOptions{})
}

type treeRow struct {
	// sess is nil on a parent row that has no listed session.
	sess   *pb.Session
	family *sessiontree.Family
	nested bool
}

type sessionTree []treeRow

// newSessionTree orders the listed sessions so that each parent row is followed
// by its sub-sessions. A family sits where its first listed member did.
func newSessionTree(all, listed []*pb.Session) sessionTree {
	families := sessiontree.Gather(all)
	byID := make(map[string]*pb.Session, len(listed))
	for _, sess := range listed {
		byID[sess.GetId()] = sess
	}
	var tree sessionTree
	drawn := make(map[*sessiontree.Family]bool)
	for _, sess := range listed {
		family := families.ParentOf(sess.GetId())
		if family == nil {
			family = families.HeadedBy(sess.GetId())
		}
		switch {
		case family == nil:
			tree = append(tree, treeRow{sess: sess})
		case !drawn[family]:
			drawn[family] = true
			tree = append(tree, treeRow{sess: byID[family.Parent.GetId()], family: family})
			for _, child := range family.Children {
				if found := byID[child.GetId()]; found != nil {
					tree = append(tree, treeRow{sess: found, nested: true})
				}
			}
		}
	}
	return tree
}

// sessions is one session per table row, an empty one where a parent row has
// none.
func (t sessionTree) sessions() []*pb.Session {
	out := make([]*pb.Session, len(t))
	for i, row := range t {
		if out[i] = row.sess; out[i] == nil {
			out[i] = &pb.Session{}
		}
	}
	return out
}

// decorate indents the sub-sessions, names the parent rows that have no session
// and appends a ROLLUP column when any row is a parent.
func (t sessionTree) decorate(cols []table.Column, rows []table.Row) ([]table.Column, []table.Row) {
	titles := make([]string, len(rows))
	rollups := make([]string, len(rows))
	parents := false
	for i, row := range t {
		switch {
		case row.sess == nil:
			rows[i][lsIDColumn], rows[i][lsStateColumn], rows[i][lsPRColumn] = "-", "", "-"
			rows[i][lsTitleColumn] = cliutil.TruncateString(row.family.Name, lsTitleMax)
		case row.nested:
			rows[i][lsTitleColumn] = "└ " + cliutil.TruncateString(row.sess.GetTitle(), lsTitleMax-2)
		}
		titles[i] = rows[i][lsTitleColumn]
		if row.family != nil {
			parents = true
			rollups[i] = row.family.Caption(nil)
		}
	}
	cols[lsTitleColumn].Width = display.MaxColWidth("TITLE", titles, lsTitleMax)
	if !parents {
		return cols, rows
	}
	cols = append(cols, table.Column{Title: "ROLLUP", Width: display.MaxColWidth("ROLLUP", rollups, 0)})
	for i := range rows {
		rows[i] = append(rows[i], rollups[i])
	}
	return cols, rows
}
