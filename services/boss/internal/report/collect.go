// Package report assembles the context payload that the TUI submits with a
// bug report. It snapshots session state, identity, and log tails so that a
// human triaging the report has enough to reproduce without a back-and-forth.
package report

import (
	"context"
	"errors"
	"maps"
	"os"
	"runtime"

	"github.com/recurser/boss/internal/domain/rpc"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/buildinfo"
	bossalog "github.com/recurser/bossalib/kit/log"
)

// logTailLines is how many lines of each log file get attached to a report.
// 200 keeps payloads small (< ~50 KB combined even with long lines) while
// still showing the full crash/shutdown sequence that usually fits in the
// last few dozen lines.
const logTailLines = 200

type SessionLister interface {
	ListSessions(context.Context, *pb.ListSessionsRequest, rpc.SessionReadOptions) ([]*pb.Session, error)
}

// CollectSections snapshots the optional context before the user reviews it.
func CollectSections(ctx context.Context, c SessionLister, current *pb.Session, daemonStatuses map[string]string) []Section {
	identity := &pb.ReportContext{
		BossVersion: buildinfo.Version, BossCommit: buildinfo.Commit,
		Os: runtime.GOOS, Arch: runtime.GOARCH, Terminal: os.Getenv("TERM"),
	}
	sections := []Section{newSection(sectionTitles[0], identity, nil)}
	sections[0].Included = true
	var currentErr, statusesErr error
	if current == nil {
		currentErr = errors.New("no current session")
	}
	if len(daemonStatuses) == 0 {
		statusesErr = errors.New("no daemon status snapshot")
	}
	sections = append(sections, newSection(sectionTitles[1], &pb.ReportContext{CurrentSession: current}, currentErr))
	summaries := &pb.ReportContext{}
	var sessions []*pb.Session
	var err error
	if c == nil {
		err = errors.New("daemon unavailable")
	} else {
		sessions, err = c.ListSessions(ctx, &pb.ListSessionsRequest{IncludeArchived: false}, rpc.SessionReadOptions{})
	}
	summaries.Sessions = make([]*pb.SessionSummary, 0, len(sessions))
	for _, s := range sessions {
		summaries.Sessions = append(summaries.Sessions, &pb.SessionSummary{
			Id: s.Id, RepoId: s.RepoId, Title: s.Title, State: s.State,
			PrNumber: s.PrNumber, PrUrl: s.PrUrl, UpdatedAt: s.UpdatedAt,
		})
	}
	sections = append(sections, newSection(sectionTitles[2], summaries, err),
		newSection(sectionTitles[3], &pb.ReportContext{DaemonStatuses: maps.Clone(daemonStatuses)}, statusesErr))
	bossLog, bossErr := tailLog("boss")
	bossdLog, bossdErr := tailLog("bossd")
	return append(sections,
		newSection(sectionTitles[4], &pb.ReportContext{BossLogTail: bossLog}, bossErr),
		newSection(sectionTitles[5], &pb.ReportContext{BossdLogTail: bossdLog}, bossdErr),
		newSection(sectionTitles[6], nil, errors.New("recent agent turns are not collected")),
	)
}

func tailLog(service string) (string, error) {
	path := bossalog.Path(service)
	if path == "" {
		return "", errors.New("log path unavailable")
	}
	return bossalog.Tail(path, logTailLines)
}
