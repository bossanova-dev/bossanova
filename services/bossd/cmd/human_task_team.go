package main

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

// cloudTeams reads a repository's organization and its members as this machine's
// owner, so it returns only what that person may see.
type cloudTeams struct {
	client    bossanovav1connect.OrchestratorServiceClient
	userToken func() string
	owner     func() deviceroster.Scope
}

// Team returns the zero Team for a repository that belongs to no organization.
func (c cloudTeams) Team(ctx context.Context, repoOriginURL string) (domain.Team, error) {
	team := domain.Team{OwnerID: c.owner().UserID}
	mapping, err := c.client.GetRepoOrganization(ctx, asUser(&pb.GetRepoOrganizationRequest{RepoOriginUrl: vcs.CanonicalRepoURL(repoOriginURL)}, c.userToken()))
	if connect.CodeOf(err) == connect.CodeNotFound {
		return team, nil
	}
	if err != nil {
		return team, fmt.Errorf("find the repository's organization: %w", err)
	}
	id := mapping.Msg.GetMapping().GetOrganizationId()
	if id == "" {
		return team, nil
	}
	organization, err := c.client.GetOrganization(ctx, asUser(&pb.GetOrganizationRequest{OrganizationId: id}, c.userToken()))
	if err != nil {
		return team, fmt.Errorf("read the organization: %w", err)
	}
	team.IsSharing = organization.Msg.GetOrganization().GetIsMemberSessionSharingEnabled()
	members, err := c.client.ListOrganizationMembers(ctx, asUser(&pb.ListOrganizationMembersRequest{OrganizationId: id}, c.userToken()))
	if err != nil {
		return team, fmt.Errorf("list the organization's members: %w", err)
	}
	for _, m := range members.Msg.GetMembers() {
		if m.GetUserId() != "" && !m.GetIsInvitePending() {
			team.Members = append(team.Members, domain.TeamMember{UserID: m.GetUserId(), Name: m.GetDisplayName(), Email: m.GetEmail()})
		}
	}
	return team, nil
}

// returnStrandedHumanTasks looks once an hour, and once the machine has had the
// time to connect after a start.
func (w *daemonWiring) returnStrandedHumanTasks() {
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-w.pollerCtx.Done():
			return
		case <-timer.C:
			w.srv.ReturnStrandedHumanTasks(w.pollerCtx)
			timer.Reset(time.Hour)
		}
	}
}

func asUser[T any](msg *T, token string) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set("Authorization", "Bearer "+token)
	return req
}
