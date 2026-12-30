package main

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
	"google.golang.org/protobuf/types/known/timestamppb"

	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/outsidepr"
	"github.com/recurser/bossd/internal/taskorchestrator"
	"github.com/recurser/bossd/internal/verifyjob"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
)

// wireOutsidePRs looks after pull requests that were opened without Bossanova.
func (w *daemonWiring) wireOutsidePRs() {
	w.outsidePRs = outsidepr.New(outsidepr.Config{
		Repos: w.repos, Sessions: w.sessions, PullRequests: w.ghProvider, Remembered: w.prsElsewhere,
		Elsewhere: w.prsOnOtherComputers,
		Checks: func(sessionID string) (outsidepr.Checks, bool) {
			entry := w.displayTracker.Get(sessionID)
			// A restored one is from before the daemon started.
			if entry == nil || entry.Restored {
				return outsidepr.Checks{}, false
			}
			return outsidepr.Checks{HeadSHA: entry.HeadSHA, Status: entry.Status}, true
		},
		IsWorking: w.srv.IsSessionBusy,
		HasReviewSchedule: func(ctx context.Context, repoID string) (bool, error) {
			jobs, err := w.cronJobs.ListByRepo(ctx, repoID)
			return verifyjob.Enabled(jobs), err
		},
		FindBuilder: w.findPRBuilder,
		SetBuilder: func(ctx context.Context, sessionID, builder string) error {
			_, err := w.sessions.Update(ctx, sessionID, domain.UpdateSessionParams{BuilderAgentSessionID: &builder})
			return err
		},
		IsBuilding: w.srv.IsPRBuilding,
		Republish: func(ctx context.Context, sessionID string) {
			if w.streamBus != nil {
				publishHydratedSessionDelta(ctx, sessionID, w.streamHydrator, w.streamBus, log.Logger)
			}
		},
		Adopt:  w.adoptOutsidePR,
		Review: w.reviewOutsidePR,
		Logger: log.Logger.With().Str("component", "outside-prs").Logger(),
	})
	w.srv.SetOutsidePRs(w.outsidePRs)
	w.hostService.SetRepairHold(w.outsidePRs.MayFix)
}

func (w *daemonWiring) adoptOutsidePR(ctx context.Context, repo *models.Repo, pr vcs.PRSummary, builder string, isReviewOnly bool) error {
	url := vcs.ConstructPRURL(repo.OriginURL, pr.Number)
	_, err := w.sessionCreator.CreateSession(ctx, taskorchestrator.CreateSessionOpts{
		RepoID: repo.ID, Title: pr.Title, BaseBranch: pr.BaseBranch, HeadBranch: pr.HeadBranch,
		PRNumber: &pr.Number, PRURL: &url, IsOpenedOutside: true, IsVerifyOnly: isReviewOnly,
		BuilderAgentSessionID:         builder,
		PreventDuplicateActiveSession: true,
	})
	return err
}

// findPRBuilder asks each agent which of its chats named the pull request's
// address first. The chats of the pull request's own session name it too, but
// only look after it.
func (w *daemonWiring) findPRBuilder(ctx context.Context, repo *models.Repo, pr vcs.PRSummary, from, until time.Time) (string, error) {
	sessions, err := w.sessions.ListActive(ctx, "")
	if err != nil {
		return "", fmt.Errorf("list sessions: %w", err)
	}
	byID := make(map[string]*models.Session, len(sessions))
	ids := make([]string, 0, len(sessions))
	for _, sess := range sessions {
		isItsOwn := sess.IsOpenedOutside && sess.RepoID == repo.ID && sess.PRNumber != nil && *sess.PRNumber == pr.Number
		if !isItsOwn && sess.WorktreePath != "" {
			byID[sess.ID], ids = sess, append(ids, sess.ID)
		}
	}
	chats, err := w.agentChats.ListBySessions(ctx, ids)
	if err != nil {
		return "", fmt.Errorf("list chats: %w", err)
	}
	found, first := "", time.Time{}
	for sessionID, ofSession := range chats {
		for _, chat := range ofSession {
			client, ok := w.agentClients.Lookup(cmp.Or(chat.AgentName, "claude"))
			if !ok || chat.CreatedAt.After(until) {
				continue
			}
			id := chat.AgentSessionID
			if own := chat.ProviderSessionID; own != nil && *own != "" {
				id = *own
			}
			resp, err := client.TranscriptExists(ctx, &pb.TranscriptExistsRequest{
				WorkDir: byID[sessionID].WorktreePath, AgentSessionId: id,
				Mention: vcs.ConstructPRURL(repo.OriginURL, pr.Number), MentionSinceAt: timestamppb.New(from), MentionUntilAt: timestamppb.New(until),
			})
			if err != nil {
				return "", fmt.Errorf("search a chat: %w", err)
			}
			if at := resp.GetMentionedAt(); at != nil && (found == "" || at.AsTime().Before(first)) {
				found, first = chat.AgentSessionID, at.AsTime()
			}
		}
	}
	return found, nil
}

func (w *daemonWiring) reviewOutsidePR(ctx context.Context, sess *models.Session, headSHA string) error {
	record := func(sha string) error {
		_, err := w.sessions.Update(ctx, sess.ID, domain.UpdateSessionParams{ReviewedHeadSHA: &sha})
		return err
	}
	// Before the start: a review that runs without being noted would run again.
	if err := record(headSHA); err != nil {
		return fmt.Errorf("note the review: %w", err)
	}
	if _, err := w.hostService.StartChatRun(ctx, &pb.StartChatRunHostRequest{
		SessionId: sess.ID, Command: fmt.Sprintf("boss-verify %d", *sess.PRNumber),
		Title: fmt.Sprintf("Verify #%d", *sess.PRNumber), Role: pb.ChatRole_CHAT_ROLE_VERIFY,
	}); err != nil {
		if undo := record(sess.ReviewedHeadSHA); undo != nil {
			log.Warn().Err(undo).Str("session", sess.ID).Msg("could not forget a review that did not start")
		}
		return err
	}
	return nil
}

// prsOnOtherComputers asks the cloud, which knows of the ones that are online.
// Without the cloud there is nothing to ask.
func (w *daemonWiring) prsOnOtherComputers(ctx context.Context) (outsidepr.Elsewhere, error) {
	out := outsidepr.Elsewhere{PRs: map[string][]int{}, Led: map[string]bool{}}
	if w.cloud == nil || w.cloud.userToken() == "" {
		return out, nil
	}
	me := w.persistedDaemonID
	sessions, err := w.cloud.client.ProxyListSessions(ctx, asUser(&pb.ProxyListSessionsRequest{}, w.cloud.userToken()))
	if err != nil {
		return out, fmt.Errorf("list the sessions of the other computers: %w", err)
	}
	for _, sess := range sessions.Msg.GetSessions() {
		if sess.PrNumber != nil && sess.GetDaemonId() != me {
			origin := vcs.NormalizeRepoURL(sess.GetRepoOriginUrl())
			out.PRs[origin] = append(out.PRs[origin], int(sess.GetPrNumber()))
		}
	}
	repos, err := w.cloud.client.ProxyListReposAggregated(ctx, asUser(&pb.ProxyListReposAggregatedRequest{}, w.cloud.userToken()))
	if err != nil {
		return out, fmt.Errorf("list the repositories of the other computers: %w", err)
	}
	for _, repo := range repos.Msg.GetRepos() {
		for _, other := range repo.GetDaemons() {
			// Of the ones that pick everything up, the first by name does.
			if other.GetLookAfterPrs().GetChoice() == pb.LookAfterChoice_LOOK_AFTER_CHOICE_ALL && other.GetDaemonId() < me {
				out.Led[vcs.NormalizeRepoURL(repo.GetOriginUrl())] = true
			}
		}
	}
	return out, nil
}

var _ server.OutsidePRs = (*outsidepr.Keeper)(nil)
