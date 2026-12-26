package session

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/table"
	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/internal/domain/display"
	"github.com/recurser/bossalib/contract/daemon/trackerref"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

// sessionSetParentCmd builds `boss session set-parent`, the write an epic run
// makes for a session it adopts rather than creates.
func (g *Group) sessionSetParentCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set-parent <session-id> <epic-ticket-id>",
		Short: "Record the epic an epic run adopted a session into",
		Long: "Nest a session under an epic ticket. An epic run records this for a session it adopts " +
			"instead of creating; sessions it creates carry it already. Nesting from an orchestrator, a " +
			"parent ticket or a stacked PR needs no command. Local daemon only.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.runSessionSetParent(cmd, args[0], args[1])
		},
	}
}

func (g *Group) runSessionSetParent(cmd *cobra.Command, sessionID, ticketID string) error {
	id, ok := trackerref.ParseID(strings.TrimSpace(ticketID))
	if !ok {
		return fmt.Errorf("%q is not a tracker issue id (e.g. ABC-123 or GH-12)", ticketID)
	}
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	ctx := context.Background()
	sessionID, err = cliutil.ResolveSessionID(c, ctx, sessionID)
	if err != nil {
		return err
	}
	sess, err := c.UpdateSession(ctx, &pb.UpdateSessionRequest{Id: sessionID, EpicTrackerId: &id})
	if err != nil {
		return fmt.Errorf("set parent: %w", err)
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Session %s recorded under %s.\n", sess.GetId(), id)
	return err
}

// parentLabel names what a session nests under: its parent ticket, else its
// parent session, else "" for a top-level session.
func parentLabel(sess *pb.Session) string {
	if ticket := sess.GetParentTrackerId(); ticket != "" {
		return ticket
	}
	return sess.GetParentSessionId()
}

// withParentColumn appends a PARENT column when any listed session is nested.
func withParentColumn(cols []table.Column, rows []table.Row, sessions []*pb.Session) ([]table.Column, []table.Row) {
	parents := make([]string, len(sessions))
	nested := false
	for i, sess := range sessions {
		parents[i] = parentLabel(sess)
		nested = nested || parents[i] != ""
	}
	if !nested {
		return cols, rows
	}
	cols = append(cols, table.Column{Title: "PARENT", Width: display.MaxColWidth("PARENT", parents, 0)})
	for i := range rows {
		rows[i] = append(rows[i], parents[i])
	}
	return cols, rows
}

// sessionShowParentLabel is `boss show`'s Parent line: the ticket, the session,
// or both.
func sessionShowParentLabel(sess *pb.Session) string {
	ticket, parent := sess.GetParentTrackerId(), sess.GetParentSessionId()
	switch {
	case ticket != "" && parent != "":
		return fmt.Sprintf("%s (session %s)", ticket, parent)
	case ticket != "":
		return ticket + " (no session)"
	case parent != "":
		return "session " + parent
	}
	return ""
}
