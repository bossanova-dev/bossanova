package github

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// OpenIssueURL returns the URL of an open issue, excluding pull requests.
func (p *Provider) OpenIssueURL(ctx context.Context, host, owner, repo string, number int) (string, bool, error) {
	ctx = withRoute(ctx, "OpenIssueURL", issueNWO(host, owner, repo))
	out, err := p.ghConditional(ctx, fmt.Sprintf("repos/%s/%s/issues/%d", owner, repo, number), "--hostname", host)
	if err != nil {
		if strings.Contains(ghResponseText(err), "HTTP 404") {
			return "", false, nil
		}
		return "", false, fmt.Errorf("get GitHub issue: %w", err)
	}
	var issue struct {
		HTMLURL     string          `json:"html_url"`
		State       string          `json:"state"`
		PullRequest json.RawMessage `json:"pull_request"`
	}
	if err := json.Unmarshal([]byte(out), &issue); err != nil {
		return "", false, fmt.Errorf("parse GitHub issue: %w", err)
	}
	if issue.State != "open" || len(issue.PullRequest) != 0 || issue.HTMLURL == "" {
		return "", false, nil
	}
	return issue.HTMLURL, true, nil
}

// ParentIssueNumber returns the issue that holds this one as a sub-issue. A
// parent in another repository is reported as none: a GitHub issue number names
// a ticket only within its repository.
func (p *Provider) ParentIssueNumber(ctx context.Context, host, owner, repo string, number int) (int, bool, error) {
	ctx = withRoute(ctx, "ParentIssueNumber", issueNWO(host, owner, repo))
	out, err := p.ghConditional(ctx, fmt.Sprintf("repos/%s/%s/issues/%d/parent", owner, repo, number), "--hostname", host)
	if err != nil {
		if strings.Contains(ghResponseText(err), "HTTP 404") {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("get GitHub parent issue: %w", err)
	}
	var parent struct {
		Number        int    `json:"number"`
		RepositoryURL string `json:"repository_url"`
	}
	if err := json.Unmarshal([]byte(out), &parent); err != nil {
		return 0, false, fmt.Errorf("parse GitHub parent issue: %w", err)
	}
	if parent.Number == 0 || !strings.HasSuffix(strings.ToLower(parent.RepositoryURL), strings.ToLower("/repos/"+owner+"/"+repo)) {
		return 0, false, nil
	}
	return parent.Number, true, nil
}

// issueNWO is the route key for an issue on host: owner/repo on github.com,
// "" (the user login) on any other host.
func issueNWO(host, owner, repo string) string {
	if !strings.EqualFold(host, "github.com") || owner == "" || repo == "" {
		return ""
	}
	return owner + "/" + repo
}
