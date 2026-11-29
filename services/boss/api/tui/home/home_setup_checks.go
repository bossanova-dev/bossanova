package home

import (
	"context"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const setupCheckCountRefreshInterval = 15 * time.Minute

type SetupCheckLister interface {
	ListSetupChecks(ctx context.Context, req *pb.ListSetupChecksRequest) (*pb.ListSetupChecksResponse, error)
}

type SetupCheckCountMsg struct {
	HomeGeneration uint64
	Count          int
	Err            error
}

func canListSetupChecks(c Client) bool {
	if c == nil {
		return false
	}
	_, ok := c.(SetupCheckLister)
	return ok
}

func countNewSetupChecks(checks []*pb.SetupCheck, includeMachine, includeNonMachine bool) int {
	count := 0
	for _, check := range checks {
		if !check.GetIsNew() {
			continue
		}
		if check.GetArea() == pb.SetupCheckArea_SETUP_CHECK_AREA_MACHINE {
			if includeMachine {
				count++
			}
			continue
		}
		if includeNonMachine {
			count++
		}
	}
	return count
}

func countSetupChecksAcrossRepos(ctx context.Context, c Client, lister SetupCheckLister) (int, error) {
	repos, err := c.ListRepos(ctx)
	if err != nil {
		return 0, err
	}
	if len(repos) == 0 {
		resp, err := lister.ListSetupChecks(ctx, &pb.ListSetupChecksRequest{})
		if err != nil {
			return 0, err
		}
		return countNewSetupChecks(resp.GetChecks(), true, false), nil
	}
	count := 0
	for i, repo := range repos {
		resp, err := lister.ListSetupChecks(ctx, &pb.ListSetupChecksRequest{RepoId: repo.GetId()})
		if err != nil {
			return 0, err
		}
		count += countNewSetupChecks(resp.GetChecks(), i == 0, true)
	}
	return count, nil
}

func fetchSetupCheckCount(c Client, ctx context.Context, generation uint64) tea.Cmd {
	if c == nil {
		return nil
	}
	lister, ok := c.(SetupCheckLister)
	if !ok {
		return nil
	}
	return func() tea.Msg {
		count, err := countSetupChecksAcrossRepos(ctx, c, lister)
		if err != nil {
			return SetupCheckCountMsg{HomeGeneration: generation, Err: err}
		}
		return SetupCheckCountMsg{HomeGeneration: generation, Count: count}
	}
}

func (h *Model) startSetupCheckCountFetch() tea.Cmd {
	if h.setupChecksUnsupported || h.setupChecksFetching {
		return nil
	}
	cmd := fetchSetupCheckCount(h.Client, h.Ctx, h.Generation)
	if cmd == nil {
		return nil
	}
	h.setupChecksFetching = true
	h.setupChecksFetchedAt = h.currentTime()
	return cmd
}

func (h *Model) tickSetupCheckCount() tea.Cmd {
	if h.setupChecksUnsupported || h.setupChecksFetching {
		return nil
	}
	if h.currentTime().Sub(h.setupChecksFetchedAt) < setupCheckCountRefreshInterval {
		return nil
	}
	return h.startSetupCheckCountFetch()
}

func (h Model) handleSetupCheckCount(msg SetupCheckCountMsg) Model {
	if msg.HomeGeneration != h.Generation {
		return h
	}
	h.setupChecksFetching = false
	if msg.Err != nil {
		if rpcerr.KindOf(msg.Err) == rpcerr.Unimplemented {
			h.setupChecksUnsupported = true
			h.newSetupCheckCount = 0
			h.Table.SetHeight(h.TableHeight())
		}
		return h
	}
	h.newSetupCheckCount = msg.Count
	h.Table.SetHeight(h.TableHeight())
	return h
}

func (h Model) setupCheckLine() string {
	if h.newSetupCheckCount <= 0 {
		return ""
	}
	text := fmt.Sprintf("%d new setup recommendations · boss init check", h.newSetupCheckCount)
	if h.newSetupCheckCount == 1 {
		text = "1 new setup recommendation · boss init check"
	}
	return h.statusLine(ui.ColorMuted, text)
}
