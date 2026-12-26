package sessiontree

import pb "github.com/recurser/bossalib/gen/bossanova/v1"

// Summary is one family as `boss ls --tree --json` and the MCP list_sessions
// tool's tree argument report it.
type Summary struct {
	Name            string   `json:"name"`
	Ticket          string   `json:"ticket,omitempty"`
	ParentSessionID string   `json:"parent_session_id,omitempty"`
	SubSessionIDs   []string `json:"sub_session_ids"`
	Total           int      `json:"total"`
	Merged          int      `json:"merged"`
	NeedYou         int      `json:"need_you"`
	Working         int      `json:"working"`
}

// Summaries reports the families with a member in listed. all is the unfiltered
// session list, so a rollup counts what a filter left out.
func Summaries(all, listed []*pb.Session) []Summary {
	families := Gather(all)
	shown := make(map[*Family]bool)
	for _, sess := range listed {
		shown[families.ParentOf(sess.GetId())] = true
		shown[families.HeadedBy(sess.GetId())] = true
	}
	out := []Summary{}
	for _, family := range families.All {
		if !shown[family] {
			continue
		}
		ids := make([]string, 0, len(family.Children))
		for _, child := range family.Children {
			ids = append(ids, child.GetId())
		}
		out = append(out, Summary{
			Name:            family.Name,
			Ticket:          family.Ticket,
			ParentSessionID: family.Parent.GetId(),
			SubSessionIDs:   ids,
			Total:           family.Rollup.Total,
			Merged:          family.Rollup.Merged,
			NeedYou:         family.Rollup.NeedsYou,
			Working:         family.Rollup.Working,
		})
	}
	return out
}
