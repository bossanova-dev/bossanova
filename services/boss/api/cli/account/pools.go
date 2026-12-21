package account

import (
	"fmt"
	"io"
	"strconv"
	"time"

	"charm.land/bubbles/v2/table"

	"github.com/recurser/boss/internal/domain/display"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
)

// writeAccountPools prints the pools section of `boss account ls`: one row per
// third-party pool with its endpoint, key count, ready keys and rolled-up
// health. It prints nothing when no third-party account is listed.
func writeAccountPools(w io.Writer, accounts []*pb.AgentAccount) {
	pools := models.SummarizeAgentAccountPools(accounts, time.Now())
	if len(pools) == 0 {
		return
	}
	names := make([]string, len(pools))
	endpoints := make([]string, len(pools))
	keys := make([]string, len(pools))
	ready := make([]string, len(pools))
	healths := make([]string, len(pools))
	for i, p := range pools {
		names[i] = p.Name
		endpoints[i] = p.BaseURL
		keys[i] = strconv.Itoa(p.Keys)
		ready[i] = strconv.Itoa(p.Ready)
		healths[i] = p.Health
	}
	cols := []table.Column{
		{Title: "POOL", Width: display.MaxColWidth("POOL", names, 32)},
		{Title: "ENDPOINT", Width: display.MaxColWidth("ENDPOINT", endpoints, 48)},
		{Title: "KEYS", Width: display.MaxColWidth("KEYS", keys, 0)},
		{Title: "READY", Width: display.MaxColWidth("READY", ready, 0)},
		{Title: "HEALTH", Width: display.MaxColWidth("HEALTH", healths, 0)},
	}
	rows := make([]table.Row, len(pools))
	for i := range pools {
		rows[i] = table.Row{names[i], endpoints[i], keys[i], ready[i], healths[i]}
	}
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, display.RenderCLITable(cols, rows))
}
