package github

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/recurser/bossalib/kit/vcs"
)

var _ vcs.DispatchedCheckLister = (*Provider)(nil)

type prPageInfo struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}

type prConnection[T any] struct {
	PageInfo prPageInfo `json:"pageInfo"`
	Nodes    []T        `json:"nodes"`
}

func (p *Provider) readPRPages(ctx context.Context, repoPath string, prID int, label string, build func(string, int, string) ([]string, bool), consume func(json.RawMessage) (prPageInfo, error)) error {
	cursor := ""
	for page := 0; page < openPRSnapshotMaxPages; page++ {
		args, ok := build(repoPath, prID, cursor)
		if !ok {
			return fmt.Errorf("%s: invalid GitHub repo %q", label, repoPath)
		}
		out, err := p.gh(ctx, args...)
		if err != nil {
			return err
		}
		node, err := decodePRNode(out)
		if err != nil {
			return fmt.Errorf("parse %s: %w", label, err)
		}
		info, err := consume(node)
		if err != nil {
			return fmt.Errorf("parse %s: %w", label, err)
		}
		if !info.HasNextPage {
			return nil
		}
		if info.EndCursor == "" {
			return fmt.Errorf("parse %s: next page has no cursor", label)
		}
		cursor = info.EndCursor
	}
	return fmt.Errorf("%s: more than %d pages", label, openPRSnapshotMaxPages)
}

func decodePRNode(out string) (json.RawMessage, error) {
	var page struct {
		Data struct {
			Repository *struct {
				PullRequest json.RawMessage `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		return nil, err
	}
	if len(page.Errors) > 0 {
		return nil, fmt.Errorf("graphql: %s", page.Errors[0].Message)
	}
	if page.Data.Repository == nil || len(page.Data.Repository.PullRequest) == 0 || string(page.Data.Repository.PullRequest) == "null" {
		return nil, fmt.Errorf("no pull request node")
	}
	return page.Data.Repository.PullRequest, nil
}

func (p *Provider) readPRStatus(ctx context.Context, repoPath string, prID int) (prStatusFields, error) {
	var raw prStatusFields
	first := true
	err := p.readPRPages(ctx, repoPath, prID, "PR status", vcs.GitHubPRStatusArgs, func(node json.RawMessage) (prPageInfo, error) {
		var pr struct {
			prStatusFields
			ReviewPage prConnection[prReview] `json:"reviews"`
		}
		if err := json.Unmarshal(node, &pr); err != nil {
			return prPageInfo{}, err
		}
		if first {
			raw = pr.prStatusFields
			raw.Reviews = make([]prReview, 0)
			first = false
		}
		raw.Reviews = append(raw.Reviews, pr.ReviewPage.Nodes...)
		return pr.ReviewPage.PageInfo, nil
	})
	if err != nil {
		return prStatusFields{}, err
	}
	return raw, nil
}

func (p *Provider) fetchCheckSet(ctx context.Context, repoPath string, prID int) (vcs.CheckSet, error) {
	var contexts []rollupContext
	err := p.readPRPages(ctx, repoPath, prID, "check results", vcs.GitHubPRChecksArgs, func(node json.RawMessage) (prPageInfo, error) {
		var pr struct {
			Commits struct {
				Nodes []struct {
					Commit struct {
						StatusCheckRollup *struct {
							Contexts prConnection[rollupContext] `json:"contexts"`
						} `json:"statusCheckRollup"`
					} `json:"commit"`
				} `json:"nodes"`
			} `json:"commits"`
		}
		if err := json.Unmarshal(node, &pr); err != nil {
			return prPageInfo{}, err
		}
		for _, n := range pr.Commits.Nodes {
			if rollup := n.Commit.StatusCheckRollup; rollup != nil {
				contexts = append(contexts, rollup.Contexts.Nodes...)
				return rollup.Contexts.PageInfo, nil
			}
		}
		return prPageInfo{}, nil
	})
	if err != nil {
		if quota, ok := refusedQuota(err); ok && quota == quotaGraphQL {
			set, restErr := p.fetchCheckSetREST(ctx, repoPath, prID)
			if restErr == nil {
				return set, nil
			}
			err = fmt.Errorf("GraphQL read refused (%v); REST fallback: %w", err, restErr)
		}
		return vcs.CheckSet{}, fmt.Errorf("get check results: %w", err)
	}
	return p.buildCheckSet(checkRows(contexts)), nil
}

// GetPRMergeCommit returns the recorded merge SHA, or vcs.ErrPRNotMerged.
func (p *Provider) GetPRMergeCommit(ctx context.Context, repoPath string, prID int) (string, error) {
	ctx = withRoute(ctx, "GetPRMergeCommit", vcs.GitHubNWO(repoPath))
	args, ok := vcs.GitHubPRMergeCommitArgs(repoPath, prID)
	if !ok {
		return "", fmt.Errorf("get PR merge commit: invalid GitHub repo %q", repoPath)
	}
	out, err := p.gh(ctx, args...)
	if err != nil {
		return "", fmt.Errorf("get PR merge commit: %w", err)
	}
	node, err := decodePRNode(out)
	if err != nil {
		return "", fmt.Errorf("parse PR merge commit: %w", err)
	}
	var pr struct {
		State       string `json:"state"`
		MergeCommit *struct {
			OID string `json:"oid"`
		} `json:"mergeCommit"`
	}
	if err := json.Unmarshal(node, &pr); err != nil {
		return "", fmt.Errorf("parse PR merge commit: %w", err)
	}
	if strings.ToUpper(pr.State) != "MERGED" {
		return "", fmt.Errorf("%w: state=%s", vcs.ErrPRNotMerged, pr.State)
	}
	if pr.MergeCommit == nil || pr.MergeCommit.OID == "" {
		return "", fmt.Errorf("%w: no merge commit recorded", vcs.ErrPRNotMerged)
	}
	return pr.MergeCommit.OID, nil
}

const dispatchWorkflowEvent = "workflow_dispatch"

type commitCheckRun struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	StartedAt  string `json:"startedAt"`
}

type commitCheckSuite struct {
	CreatedAt time.Time `json:"createdAt"`
	Commit    struct {
		OID string `json:"oid"`
	} `json:"commit"`
	WorkflowRun *rollupWorkflowRun `json:"workflowRun"`
	CheckRuns   *struct {
		TotalCount *int              `json:"totalCount"`
		Nodes      []*commitCheckRun `json:"nodes"`
	} `json:"checkRuns"`
}

func (p *Provider) ListDispatchedChecks(ctx context.Context, repoPath, headSHA string) ([]vcs.CheckResult, error) {
	ctx = withRoute(ctx, "ListDispatchedChecks", vcs.GitHubNWO(repoPath))
	if headSHA == "" {
		return nil, fmt.Errorf("list dispatched checks: empty head SHA")
	}
	args, ok := vcs.GitHubCommitCheckSuitesArgs(repoPath, headSHA)
	if !ok {
		return nil, fmt.Errorf("list dispatched checks: invalid GitHub repo %q", repoPath)
	}
	key := headReadKey(readKindDispatchedChecks, repoPath, headSHA)
	return cachedRead(ctx, p.cache, key, noFingerprint, slices.Clone[[]vcs.CheckResult],
		func(ctx context.Context) ([]vcs.CheckResult, error) {
			return p.fetchDispatchedChecks(ctx, args, headSHA)
		})
}

func (p *Provider) fetchDispatchedChecks(ctx context.Context, args []string, headSHA string) ([]vcs.CheckResult, error) {
	out, err := p.gh(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("list dispatched checks: %w", err)
	}
	contexts, err := decodeDispatchedCheckContexts(out, headSHA)
	if err != nil {
		return nil, fmt.Errorf("parse dispatched checks: %w", err)
	}
	return p.buildCheckSet(checkRows(contexts)).Checks, nil
}

func decodeDispatchedCheckContexts(out, headSHA string) ([]rollupContext, error) {
	var resp struct {
		Data struct {
			Repository *struct {
				Object *struct {
					CheckSuites *struct {
						TotalCount *int                `json:"totalCount"`
						Nodes      []*commitCheckSuite `json:"nodes"`
					} `json:"checkSuites"`
				} `json:"object"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		return nil, err
	}
	if len(resp.Errors) > 0 {
		return nil, fmt.Errorf("graphql: %s", resp.Errors[0].Message)
	}
	if resp.Data.Repository == nil || resp.Data.Repository.Object == nil || resp.Data.Repository.Object.CheckSuites == nil {
		return nil, fmt.Errorf("missing commit checkSuites")
	}
	suites := resp.Data.Repository.Object.CheckSuites
	if suites.TotalCount == nil || suites.Nodes == nil || *suites.TotalCount < 0 {
		return nil, fmt.Errorf("malformed checkSuites connection")
	}
	if *suites.TotalCount > len(suites.Nodes) {
		return nil, fmt.Errorf("truncated checkSuites: got %d of %d", len(suites.Nodes), *suites.TotalCount)
	}
	var contexts []rollupContext
	for _, suite := range suites.Nodes {
		if suite == nil || suite.WorkflowRun == nil {
			continue
		}
		if suite.WorkflowRun.Event != dispatchWorkflowEvent || suite.Commit.OID != headSHA {
			continue
		}
		suiteContexts, err := dispatchedSuiteContexts(suite)
		if err != nil {
			return nil, err
		}
		contexts = append(contexts, suiteContexts...)
	}
	return contexts, nil
}

func dispatchedSuiteContexts(suite *commitCheckSuite) ([]rollupContext, error) {
	runs := suite.CheckRuns
	if runs == nil || runs.TotalCount == nil || runs.Nodes == nil || *runs.TotalCount < 0 {
		return nil, fmt.Errorf("malformed checkRuns connection")
	}
	if *runs.TotalCount > len(runs.Nodes) {
		return nil, fmt.Errorf("truncated checkRuns: got %d of %d", len(runs.Nodes), *runs.TotalCount)
	}
	contexts := make([]rollupContext, 0, len(runs.Nodes))
	for _, run := range runs.Nodes {
		if run == nil {
			return nil, fmt.Errorf("null checkRun node")
		}
		var startedAt time.Time
		if run.StartedAt != "" {
			parsed, err := time.Parse(time.RFC3339Nano, run.StartedAt)
			if err != nil {
				return nil, fmt.Errorf("parse startedAt %q: %w", run.StartedAt, err)
			}
			startedAt = parsed
		}
		rc := rollupContext{
			Typename:   "CheckRun",
			Name:       run.Name,
			Status:     run.Status,
			Conclusion: run.Conclusion,
			StartedAt:  startedAt,
		}
		rc.CheckSuite.CreatedAt = suite.CreatedAt
		rc.CheckSuite.WorkflowRun = suite.WorkflowRun
		contexts = append(contexts, rc)
	}
	return contexts, nil
}
