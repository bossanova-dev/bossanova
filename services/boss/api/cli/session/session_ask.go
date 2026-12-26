package session

import (
	"charm.land/bubbles/v2/table"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/internal/domain/display"
	"github.com/recurser/bossalib/attention"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// lsReasonMax bounds the REASON cell.
const lsReasonMax = 80

// withAskColumns adds KIND and REASON to the `boss ls` table when a listed
// session needs a person: the same word and line the web list shows.
func withAskColumns(cols []table.Column, rows []table.Row, sessions []*pb.Session) ([]table.Column, []table.Row) {
	kinds := make([]string, len(sessions))
	reasons := make([]string, len(sessions))
	asking := false
	for i, sess := range sessions {
		kinds[i] = attention.AskLabel(sess.GetAttention().GetKind())
		if kinds[i] == "" {
			continue
		}
		asking = true
		reasons[i] = cliutil.TruncateString(attention.AskReason(sess.GetAttention()), lsReasonMax)
	}
	if !asking {
		return cols, rows
	}
	cols = append(cols,
		table.Column{Title: "KIND", Width: display.MaxColWidth("KIND", kinds, 0)},
		table.Column{Title: "REASON", Width: display.MaxColWidth("REASON", reasons, lsReasonMax)},
	)
	for i := range rows {
		rows[i] = append(rows[i], kinds[i], reasons[i])
	}
	return cols, rows
}
