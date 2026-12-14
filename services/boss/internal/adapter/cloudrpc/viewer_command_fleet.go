package cloudrpc

import (
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

const (
	maxViewerCommandSignatures         = 32
	viewerCommandTooManyTargetsMessage = "too many machines to sign for in one request"
)

type viewerSignaturePair struct {
	target viewerCommandTarget
	cmd    *pb.OrchestratorCommand
}

func errTooManyViewerTargets() error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New(viewerCommandTooManyTargetsMessage))
}

func (s *sealedInterceptor) resolveViewerPairs(ctx context.Context, decision viewerCommandDecision, msg proto.Message, cmd *pb.OrchestratorCommand) []viewerSignaturePair {
	switch req := msg.(type) {
	case *pb.ProxyListCronJobsRequest, *pb.ProxyGetCronJobRequest:
		return s.fleetPairs(ctx, cmd)
	case *pb.ProxyListNotesRequest:
		if req.RepoId == nil {
			return s.fleetPairs(ctx, cmd)
		}
		return pairsFor(s.resolveRepoHolders(ctx, strings.TrimSpace(*req.RepoId)), cmd)
	case *pb.ProxyGetNoteRequest:
		return pairsFor(s.resolveRepoHolders(ctx, req.GetRepoId()), cmd)
	case *pb.ProxyCreateNoteRequest:
		return pairsFor(s.resolveRepoHolders(ctx, req.GetRepoId()), cmd)
	case *pb.ProxyUpdateNoteRequest:
		return pairsFor(s.resolveRepoHolders(ctx, req.GetRepoId()), cmd)
	case *pb.ProxyDeleteNoteRequest:
		return pairsFor(s.resolveRepoHolders(ctx, req.GetRepoId()), cmd)
	case *pb.ProxyListGitHubCallbacksRequest:
		if req.TargetChatId == nil || req.GetTargetChatId() == "" {
			return s.fleetPairs(ctx, cmd)
		}
	case *pb.ProxyUpdateCronJobRequest:
		return s.cronUpdatePairs(ctx, decision, req, cmd)
	case *pb.ProxyRunCronJobNowRequest, *pb.ProxyDeleteCronJobRequest:
		return s.cronControlPairs(ctx, decision, msg, cmd)
	}
	if decision.target == nil {
		return nil
	}
	target, ok := decision.target(ctx, s, msg)
	if !ok || target.daemonID == "" {
		return nil
	}
	return []viewerSignaturePair{{target: target, cmd: cmd}}
}

func pairsFor(targets []viewerCommandTarget, cmd *pb.OrchestratorCommand) []viewerSignaturePair {
	pairs := make([]viewerSignaturePair, 0, len(targets))
	for _, target := range targets {
		pairs = append(pairs, viewerSignaturePair{target: target, cmd: cmd})
	}
	return pairs
}

func (s *sealedInterceptor) fleetPairs(ctx context.Context, cmd *pb.OrchestratorCommand) []viewerSignaturePair {
	daemons, ok := s.onlineOwnDaemons(ctx)
	if !ok {
		return nil
	}
	return pairsFor(daemons, cmd)
}

// cronControlPairs also signs list_cron_jobs for the target: bosso probes the
// named daemon with it before an organization-bound token may mutate the job.
func (s *sealedInterceptor) cronControlPairs(ctx context.Context, decision viewerCommandDecision, msg proto.Message, cmd *pb.OrchestratorCommand) []viewerSignaturePair {
	if decision.target == nil {
		return nil
	}
	target, ok := decision.target(ctx, s, msg)
	if !ok || target.daemonID == "" {
		return nil
	}
	return []viewerSignaturePair{{target: target, cmd: cmd}, {target: target, cmd: listCronJobsCommand()}}
}

func (s *sealedInterceptor) cronUpdatePairs(ctx context.Context, decision viewerCommandDecision, req *pb.ProxyUpdateCronJobRequest, cmd *pb.OrchestratorCommand) []viewerSignaturePair {
	if decision.target == nil {
		return nil
	}
	target, ok := decision.target(ctx, s, req)
	if !ok || target.daemonID == "" {
		return nil
	}
	pairs := []viewerSignaturePair{{target: target, cmd: cmd}}
	if req.GetDaemonId() != "" {
		return append(pairs, viewerSignaturePair{target: target, cmd: listCronJobsCommand()})
	}
	daemons, ok := s.onlineOwnDaemons(ctx)
	if !ok {
		return pairs
	}
	return append(pairs, pairsFor(daemons, getCronJobCommand(req.GetId()))...)
}

func (s *sealedInterceptor) onlineOwnDaemons(ctx context.Context) ([]viewerCommandTarget, bool) {
	client := s.sessions.Load()
	if client == nil {
		return nil, false
	}
	resp, err := (*client).ListDaemons(ctx, connect.NewRequest(&pb.ListDaemonsRequest{}))
	if err != nil || resp == nil {
		noteViewerLookupError(ctx, err)
		return nil, false
	}
	s.recordOwnDaemonsResponse(resp.Msg)
	seen := make(map[string]struct{})
	var out []viewerCommandTarget
	for _, d := range resp.Msg.GetDaemons() {
		id := d.GetDaemonId()
		if id == "" || !d.GetOnline() {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, viewerCommandTarget{daemonID: id, hostname: d.GetHostname()})
	}
	slices.SortFunc(out, func(a, b viewerCommandTarget) int { return strings.Compare(a.daemonID, b.daemonID) })
	return out, true
}

func (s *sealedInterceptor) resolveRepoHolders(ctx context.Context, repoID string) []viewerCommandTarget {
	holders, ok := s.ownRepoHolders(ctx, repoID, func(n int) bool { return n > 0 })
	if !ok {
		return nil
	}
	out := make([]viewerCommandTarget, 0, len(holders))
	for _, id := range holders {
		out = append(out, s.targetForDaemon(id))
	}
	return out
}
