package main

import (
	"context"
	"fmt"

	"github.com/rs/zerolog"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// hostClient defines the methods server uses from the host service client.
// Both hostServiceClient and eagerHostServiceClient implement this interface.
type hostClient interface {
	ListOpenPRs(ctx context.Context, repoOriginURL string) ([]*bossanovav1.PRSummary, error)
}

// issueFetcher fetches Linear issues for a query. *linearClient implements it;
// the seam lets ListAvailableIssues be unit-tested without hitting the real
// Linear API (whose endpoint is otherwise baked in at non-e2e build time).
type issueFetcher interface {
	FetchIssues(ctx context.Context, titleQuery string) ([]linearIssue, error)
}

var _ issueFetcher = (*linearClient)(nil)

// server implements the TaskSourceService gRPC server for the Linear
// plugin. It uses a hostClient to call back into the daemon for
// PR data, then matches Linear issues to existing PRs.
type server struct {
	bossanovav1.UnimplementedTaskSourceServiceServer
	host   hostClient
	logger zerolog.Logger
	// newFetcher builds an issueFetcher for the per-request API key and
	// endpoint (empty for the default). It defaults to a real Linear client;
	// tests override it to inject canned issues.
	newFetcher func(apiKey, endpoint string) issueFetcher
}

func newServer(host hostClient, logger zerolog.Logger) *server {
	return &server{
		host:   host,
		logger: logger,
		newFetcher: func(apiKey, endpoint string) issueFetcher {
			return newLinearClient(apiKey, endpoint)
		},
	}
}

func (s *server) GetInfo(_ context.Context, _ *bossanovav1.TaskSourceServiceGetInfoRequest) (*bossanovav1.TaskSourceServiceGetInfoResponse, error) {
	return &bossanovav1.TaskSourceServiceGetInfoResponse{
		Info: &bossanovav1.PluginInfo{
			Name:          "linear",
			Version:       "0.1.0",
			Capabilities:  []string{"task_source"},
			UserInitiated: true,
		},
	}, nil
}

// PollTasks returns empty for Linear plugin. Linear issues are fetched
// on-demand via ListAvailableIssues, not polled automatically.
func (s *server) PollTasks(_ context.Context, _ *bossanovav1.PollTasksRequest) (*bossanovav1.PollTasksResponse, error) {
	s.logger.Debug().Msg("PollTasks called (Linear plugin is user-initiated, not polled)")
	return &bossanovav1.PollTasksResponse{}, nil
}

func (s *server) UpdateTaskStatus(_ context.Context, req *bossanovav1.UpdateTaskStatusRequest) (*bossanovav1.UpdateTaskStatusResponse, error) {
	s.logger.Info().
		Str("external_id", req.GetExternalId()).
		Str("status", req.GetStatus().String()).
		Str("details", req.GetDetails()).
		Msg("task status updated")
	return &bossanovav1.UpdateTaskStatusResponse{}, nil
}

// configKeyPRMatching is the ListAvailableIssues config key a caller sets to
// prMatchingSkip when it does not need the PR annotation: the plugin then
// makes no open-PR listing at all and returns the issues without PR fields, so
// a slow or failing GitHub listing can neither delay nor fail the call. Any
// other value (or none) keeps the strict default. The daemon's tracker
// resolver sets it (linearConfigPRMatching in services/bossd/internal/server);
// this plugin cannot import that package, so the wire value is defined on both
// sides.
const (
	configKeyPRMatching = "pr_matching"
	prMatchingSkip      = "skip"
)

const configKeyAPIEndpoint = "linear_api_endpoint"

// ListAvailableIssues fetches Linear issues and matches them to existing PRs.
func (s *server) ListAvailableIssues(ctx context.Context, req *bossanovav1.ListAvailableIssuesRequest) (*bossanovav1.ListAvailableIssuesResponse, error) {
	repoURL := req.GetRepoOriginUrl()
	if repoURL == "" {
		return nil, fmt.Errorf("repo_origin_url is required")
	}

	config := req.GetConfig()
	apiKey := config["linear_api_key"]

	if apiKey == "" {
		return nil, fmt.Errorf("linear_api_key is required in config")
	}

	// Create Linear client and fetch issues. When query is set, it's pushed down
	// to the GraphQL filter so search reaches the full backlog instead of only
	// the first page that Linear returns by default.
	issues, err := s.newFetcher(apiKey, config[configKeyAPIEndpoint]).FetchIssues(ctx, req.GetQuery())
	if err != nil {
		return nil, fmt.Errorf("fetch Linear issues: %w", err)
	}

	// Fetch open PRs for matching. A failure fails the call by default: the
	// New Session picker reads a zero PR number as "no PR, start a fresh
	// branch", so an unknown PR state must not look like "no PR". A caller
	// that only needs issue ids and URLs (the daemon's tracker resolver) opts
	// out of the listing entirely and gets the issues without PR fields.
	var prs []*bossanovav1.PRSummary
	if config[configKeyPRMatching] != prMatchingSkip {
		prs, err = s.host.ListOpenPRs(ctx, repoURL)
		if err != nil {
			return nil, fmt.Errorf("list open PRs: %w", err)
		}
	}

	// Convert Linear issues to TrackerIssue protos, matching to PRs
	trackerIssues := make([]*bossanovav1.TrackerIssue, 0, len(issues))
	for _, issue := range issues {
		prNumber, branch := matchPR(issue, prs)
		trackerIssues = append(trackerIssues, &bossanovav1.TrackerIssue{
			ExternalId:     issue.Identifier,
			Title:          issue.Title,
			Description:    issue.Description,
			BranchName:     issue.BranchName,
			Url:            issue.URL,
			State:          issue.State,
			PrNumber:       prNumber,
			ExistingBranch: branch,

			ParentExternalId: issue.ParentIdentifier,
		})
	}

	s.logger.Info().
		Int("issue_count", len(trackerIssues)).
		Msg("fetched Linear issues")

	return &bossanovav1.ListAvailableIssuesResponse{Issues: trackerIssues}, nil
}
