package tui

import (
	"context"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// approvalWaitClient reads the local daemon's own request to join the device
// roster.
type approvalWaitClient interface {
	ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error)
}

// approvalWaitResult is one roster read made on the device-join poll tick.
type approvalWaitResult struct {
	wait *pb.DeviceApprovalWait
	err  error
}

var styleApprovalNotice = ui.StyleStatusWarning.Padding(0, 2)

func fetchApprovalWait(ctx context.Context, client approvalWaitClient) *approvalWaitResult {
	if client == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, deviceJoinPollTimeout)
	defer cancel()
	res, err := client.ListRosterDevices(ctx)
	return &approvalWaitResult{wait: res.GetApprovalWait(), err: err}
}

// applyApprovalWait keeps the last known notice across a failed read, so a
// daemon restart does not make the notice flicker.
func (a App) applyApprovalWait(r *approvalWaitResult) App {
	switch {
	case r == nil:
	case rpcerr.KindOf(r.err) == rpcerr.Unimplemented:
		a.approvalWaitPollStopped = true
		a.approvalWait = ""
	case r.err != nil:
	default:
		a.approvalWait = terminalLine(r.wait.GetMessage())
	}
	return a
}

// approvalNoticeView renders the daemon's approval wait followed by a blank
// separator line, or "" when there is nothing to show. The device-join prompt
// and attach own the whole screen, so the notice stays off both.
func (a App) approvalNoticeView() string {
	if a.approvalWait == "" || a.activeView == ui.ViewAttach || a.activeView == ui.ViewDeviceJoinPrompt {
		return ""
	}
	text := a.approvalWait
	if avail := a.width - styleApprovalNotice.GetHorizontalFrameSize(); avail > 0 {
		text = ansi.Truncate(text, avail, "…")
	}
	return styleApprovalNotice.Render(text) + "\n"
}

func (a App) approvalNoticeHeight() int {
	if notice := a.approvalNoticeView(); notice != "" {
		return lipgloss.Height(notice)
	}
	return 0
}

// terminalLine reduces daemon text to one printable line: escape sequences,
// controls and bidi overrides could otherwise repaint the chrome around it.
func terminalLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, ansi.Strip(s))
	return strings.Join(strings.Fields(s), " ")
}
