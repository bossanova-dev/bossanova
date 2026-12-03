package bugreport

import (
	"context"
	"errors"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/internal/adapter/cloudrpc"
	"github.com/recurser/boss/internal/auth"
	"github.com/recurser/boss/internal/report"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/rs/zerolog/log"
)

func (m Model) submit() tea.Cmd {
	parent, comment, authMgr := m.ctx, m.fd.comment, m.authMgr
	selected := report.BuildContext(m.sections)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, bugReportSubmitTimeout)
		defer cancel()
		result := SubmitMsg{Err: errors.New("bug report submit panicked")}
		<-safego.Go(log.Logger, func() {
			result = runBugReportSubmit(ctx, authMgr, selected, comment)
		})
		return result
	}
}

func runBugReportSubmit(ctx context.Context, authMgr *auth.Manager, selected *pb.ReportContext, comment string) SubmitMsg {
	reportClient, err := cloudrpc.NewReportClient(ctx, authMgr)
	if err != nil {
		return SubmitMsg{Err: err}
	}
	resp, err := cloudrpc.ReportBug(ctx, reportClient, &pb.ReportBugRequest{Comment: comment, Context: selected})
	if err != nil {
		return SubmitMsg{Err: err}
	}
	return SubmitMsg{ReportID: resp.GetReportId()}
}
