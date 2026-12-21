package upstream

import (
	"context"
	"errors"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/rs/zerolog"
)

// --- Session creator (streaming CreateSession) ---

// StreamCreateSessioner is the slice of *server.Server the creator adapter
// needs. Narrow interface keeps upstream free of an import cycle with the
// server package (same pattern as ChatWaker / SessionCommandServer). It is
// satisfied by *server.Server.StreamCreateSession.
type StreamCreateSessioner interface {
	StreamCreateSession(ctx context.Context, msg *pb.CreateSessionRequest, emit func(*pb.CreateSessionResponse) error) error
}

// SessionCreatorAdapter implements SessionCreator by driving the daemon's
// extracted StreamCreateSession core and translating each
// *pb.CreateSessionResponse into a SessionCreateChunk correlated by
// commandID. On a non-nil StreamCreateSession error it emits a terminal
// CreateError chunk. The returned channel is always closed when done.
type SessionCreatorAdapter struct {
	Server StreamCreateSessioner
	Logger zerolog.Logger
}

// Create implements SessionCreator.Create. It builds a CreateSessionRequest
// from the command, runs StreamCreateSession in a goroutine, and pumps
// translated chunks onto the returned channel.
func (a *SessionCreatorAdapter) Create(ctx context.Context, cmd *pb.CreateSessionCommand, commandID string) (<-chan *pb.SessionCreateChunk, error) {
	if a.Server == nil {
		return nil, errors.New("creator: server not wired")
	}

	req := &pb.CreateSessionRequest{
		RepoId:        cmd.GetRepoId(),
		Title:         cmd.GetTitle(),
		Plan:          cmd.GetPlan(),
		BaseBranch:    cmd.GetBaseBranch(),
		IsQuickChat:   cmd.GetIsQuickChat(),
		PrNumber:      cmd.PrNumber,
		BranchName:    cmd.BranchName,
		TrackerId:     cmd.TrackerId,
		TrackerUrl:    cmd.TrackerUrl,
		TrackerIssue:  cmd.TrackerIssue,
		TrackerSource: cmd.TrackerSource,
		AccountId:     cmd.AccountId,
		Force:         cmd.GetForce(),
		ForceBranch:   cmd.GetForceBranch(),
		// Unattended-session fields carried over the reverse stream so a hosted
		// create runs the same headless/unattended flow as a direct socket
		// create rather than starting interactive on the default model.
		Detach:           cmd.GetDetach(),
		Model:            cmd.Model,
		Effort:           cmd.Effort,
		IsTmuxUnattended: cmd.GetIsTmuxUnattended(),
		// Dropping these would silently re-enable the eager draft PR, or let
		// automatic repair push to a PR the caller only asked to verify.
		DeferPr:      cmd.GetDeferPr(),
		IsVerifyOnly: cmd.GetIsVerifyOnly(),
		// Dropping these would start the session on the default pool when the
		// caller chose another.
		Pool:         cmd.Pool,
		SubagentPool: cmd.SubagentPool,
	}
	if name := cmd.GetAgentName(); name != "" {
		req.AgentName = &name
	}

	out := make(chan *pb.SessionCreateChunk, 64)

	// safego.Go returns a done channel; intentionally not awaited here — the
	// goroutine owns the channel lifecycle and closes `out` when it finishes
	// (mirrors SessionAttacherAdapter.Attach).
	_ = safego.Go(a.Logger, func() {
		defer close(out)

		emit := func(resp *pb.CreateSessionResponse) error {
			chunk := &pb.SessionCreateChunk{CommandId: commandID}
			switch {
			case resp.GetSetupOutput() != nil:
				chunk.Body = &pb.SessionCreateChunk_SetupOutput{SetupOutput: resp.GetSetupOutput().GetText()}
			case resp.GetSessionCreated() != nil:
				chunk.Body = &pb.SessionCreateChunk_Created{Created: resp.GetSessionCreated().GetSession()}
				// Carry the dedup/attach signal upstream so the hosted create
				// path (bosso → mcp-gateway) can surface attached_existing
				// instead of hard-coding false.
				chunk.AttachedExisting = resp.GetSessionCreated().GetAttachedExisting()
			default:
				// Unknown response variant — skip rather than push an empty
				// chunk.
				return nil
			}
			select {
			case out <- chunk:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}

		if err := a.Server.StreamCreateSession(ctx, req, emit); err != nil {
			terminal := &pb.SessionCreateChunk{
				CommandId: commandID,
				Body:      &pb.SessionCreateChunk_Error{Error: &pb.CreateError{Message: err.Error()}},
			}
			select {
			case out <- terminal:
			case <-ctx.Done():
			}
		}
	})

	return out, nil
}
