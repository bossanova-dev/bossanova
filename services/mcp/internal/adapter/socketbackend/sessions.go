package socketbackend

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/bossmcp"
	"github.com/recurser/bossalib/kit/daemoncaps"
)

// --- Sessions ---

// CreateSession opens the daemon's setup stream and drains it to the terminal
// SessionCreated event, returning the final Session together with whether the
// daemon attached to an existing session (captured from the same frame). A
// trial create probes first, so an older daemon cannot drop policy_ref and
// launch a session that verifies under the base policy.
func (b *Backend) CreateSession(ctx context.Context, req *pb.CreateSessionRequest) (*bossmcp.CreateSessionResult, error) {
	if req.GetPolicyRef() != "" {
		if err := daemoncaps.Require(ctx, b.rpc, daemoncaps.CreateSessionPolicyRef); err != nil {
			return nil, err
		}
	}
	if req.Pool != nil || req.SubagentPool != nil {
		if err := daemoncaps.Require(ctx, b.rpc, daemoncaps.SessionPools); err != nil {
			return nil, err
		}
	}
	stream, err := b.rpc.CreateSession(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.Close() }()

	var result bossmcp.CreateSessionResult
	for stream.Receive() {
		if created := stream.Msg().GetSessionCreated(); created != nil {
			result.Session = created.GetSession()
			result.AttachedExisting = created.GetAttachedExisting()
		}
	}
	if err := stream.Err(); err != nil {
		return nil, err
	}
	return &result, nil
}

func (b *Backend) GetSession(ctx context.Context, id string) (*pb.Session, error) {
	resp, err := b.rpc.GetSession(ctx, connect.NewRequest(&pb.GetSessionRequest{Id: id}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSession(), nil
}

// MintProofViewLink relays to bossd's MintHostedProofViewLink, which mints
// with the signed-in user's Bossanova Cloud token.
func (b *Backend) MintProofViewLink(ctx context.Context, req *pb.MintProofViewLinkRequest) (*pb.MintProofViewLinkResponse, error) {
	resp, err := b.rpc.MintHostedProofViewLink(ctx, connect.NewRequest(&pb.MintHostedProofViewLinkRequest{
		RepoOriginUrl: req.GetRepoOriginUrl(),
		PrNumber:      req.GetPrNumber(),
		HeadSha:       req.GetHeadSha(),
	}))
	if err != nil {
		return nil, err
	}
	return &pb.MintProofViewLinkResponse{ViewUrl: resp.Msg.GetViewUrl(), ExpiresAt: resp.Msg.GetExpiresAt()}, nil
}

// GetProofPageLink reads the keyed page URL bossd kept for a PR's newest
// hosted proof page. bossd answers NotFound when it published none.
func (b *Backend) GetProofPageLink(ctx context.Context, req *pb.GetProofPageLinkRequest) (*pb.GetProofPageLinkResponse, error) {
	resp, err := b.rpc.GetProofPageLink(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (b *Backend) ListSessions(ctx context.Context, req *pb.ListSessionsRequest) ([]*pb.Session, error) {
	resp, err := b.rpc.ListSessions(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSessions(), nil
}

func (b *Backend) StopSession(ctx context.Context, id string) (*pb.Session, error) {
	resp, err := b.rpc.StopSession(ctx, connect.NewRequest(&pb.StopSessionRequest{Id: id}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSession(), nil
}

func (b *Backend) PauseSession(ctx context.Context, id string) (*pb.Session, error) {
	resp, err := b.rpc.PauseSession(ctx, connect.NewRequest(&pb.PauseSessionRequest{Id: id}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSession(), nil
}

func (b *Backend) ResumeSession(ctx context.Context, id string) (*pb.Session, error) {
	resp, err := b.rpc.ResumeSession(ctx, connect.NewRequest(&pb.ResumeSessionRequest{Id: id}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSession(), nil
}

func (b *Backend) RetrySession(ctx context.Context, id string) (*pb.Session, error) {
	resp, err := b.rpc.RetrySession(ctx, connect.NewRequest(&pb.RetrySessionRequest{Id: id}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSession(), nil
}

func (b *Backend) CloseSession(ctx context.Context, id string) (*pb.Session, error) {
	resp, err := b.rpc.CloseSession(ctx, connect.NewRequest(&pb.CloseSessionRequest{Id: id}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSession(), nil
}

// MergeSession returns the daemon's detail note alongside the merged session.
// MergeSessionResponse already carries it, so the local socket path can report a
// merge-strategy substitution to an MCP caller verbatim.
// Pinned merges probe first so an older daemon cannot silently discard the pin.
func (b *Backend) MergeSession(ctx context.Context, id, matchHead string) (*pb.Session, string, error) {
	if matchHead != "" {
		if err := daemoncaps.Require(ctx, b.rpc, daemoncaps.MergeExpectedHeadSHA); err != nil {
			return nil, "", err
		}
	}
	resp, err := b.rpc.MergeSession(ctx, connect.NewRequest(&pb.MergeSessionRequest{Id: id, ExpectedHeadSha: matchHead}))
	if err != nil {
		return nil, "", err
	}
	return resp.Msg.GetSession(), resp.Msg.GetDetail(), nil
}

func (b *Backend) RemoveSession(ctx context.Context, id string, shouldDiscardFiles bool) error {
	_, err := b.rpc.RemoveSession(ctx, connect.NewRequest(&pb.RemoveSessionRequest{Id: id, ShouldDiscardFiles: shouldDiscardFiles}))
	return err
}

func (b *Backend) UpdateSession(ctx context.Context, req *pb.UpdateSessionRequest) (*pb.Session, error) {
	resp, err := b.rpc.UpdateSession(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSession(), nil
}

func (b *Backend) ListSessionLabels(ctx context.Context) ([]*pb.SessionLabel, error) {
	resp, err := b.rpc.ListSessionLabels(ctx, connect.NewRequest(&pb.ListSessionLabelsRequest{}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetLabels(), nil
}

func (b *Backend) CreateSessionLabel(ctx context.Context, req *pb.CreateSessionLabelRequest) (*pb.SessionLabel, error) {
	resp, err := b.rpc.CreateSessionLabel(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetLabel(), nil
}

func (b *Backend) UpdateSessionLabel(ctx context.Context, req *pb.UpdateSessionLabelRequest) (*pb.SessionLabel, error) {
	resp, err := b.rpc.UpdateSessionLabel(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetLabel(), nil
}

func (b *Backend) DeleteSessionLabel(ctx context.Context, id string) error {
	_, err := b.rpc.DeleteSessionLabel(ctx, connect.NewRequest(&pb.DeleteSessionLabelRequest{Id: id}))
	return err
}

func (b *Backend) SetSessionLabels(ctx context.Context, sessionID string, labelIDs []string) (*pb.Session, error) {
	resp, err := b.rpc.SetSessionLabels(ctx, connect.NewRequest(&pb.SetSessionLabelsRequest{
		SessionId: sessionID,
		LabelIds:  labelIDs,
	}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSession(), nil
}

func (b *Backend) LinkSessionPR(ctx context.Context, id, pr string) (*pb.Session, error) {
	resp, err := b.rpc.LinkSessionPR(ctx, connect.NewRequest(&pb.LinkSessionPRRequest{Id: id, Pr: pr}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSession(), nil
}

func (b *Backend) RefreshSessionPR(ctx context.Context, req *pb.RefreshSessionPRRequest) (*pb.Session, error) {
	resp, err := b.rpc.RefreshSessionPR(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSession(), nil
}

func (b *Backend) ArchiveSession(ctx context.Context, id string, shouldDiscardFiles bool) (*pb.Session, error) {
	resp, err := b.rpc.ArchiveSession(ctx, connect.NewRequest(&pb.ArchiveSessionRequest{Id: id, ShouldDiscardFiles: shouldDiscardFiles}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetSession(), nil
}

// ResurrectSession drains the daemon's server-streaming resurrect (BOS-984) and
// returns the session from its terminal frame. The MCP tool surface is
// request/response, so the setup-output progress frames have nowhere to go and
// are discarded; the streaming shape is still what lets a slow setup script
// finish at all.
func (b *Backend) ResurrectSession(ctx context.Context, id string) (*pb.Session, error) {
	stream, err := b.rpc.ResurrectSession(ctx, connect.NewRequest(&pb.ResurrectSessionRequest{Id: id}))
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.Close() }()
	var sess *pb.Session
	for stream.Receive() {
		if r := stream.Msg().GetSessionResurrected(); r != nil {
			sess = r.GetSession()
		}
	}
	if err := stream.Err(); err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, errors.New("resurrect session: stream ended without a resurrected session")
	}
	return sess, nil
}

func (b *Backend) GetSessionStatuses(ctx context.Context, sessionIDs []string) ([]*pb.SessionStatusEntry, error) {
	resp, err := b.rpc.GetSessionStatuses(ctx, connect.NewRequest(&pb.GetSessionStatusesRequest{SessionIds: sessionIDs}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetStatuses(), nil
}
