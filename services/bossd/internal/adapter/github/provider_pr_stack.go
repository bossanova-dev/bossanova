package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/recurser/bossalib/kit/vcs"
)

const (
	// stackAPIVersion is the first REST version that serves stacks and the
	// background merge.
	stackAPIVersion = "X-GitHub-Api-Version: 2026-03-10"
	// asyncMergePoll and asyncMergeWait bound the wait for a background merge.
	// GitHub finishes one in a few seconds; its result stays readable for a day.
	asyncMergePoll = time.Second
	asyncMergeWait = 3 * time.Minute
)

// prStack is one GitHub stack, its pull requests ordered bottom to top.
type prStack struct {
	Number       int `json:"number"`
	PullRequests []struct {
		Number int    `json:"number"`
		State  string `json:"state"`
	} `json:"pull_requests"`
}

// asyncMergeResult is the state of a background merge.
type asyncMergeResult struct {
	Status  string `json:"status"`
	Details struct {
		Message         string `json:"message"`
		UUID            string `json:"uuid"`
		ExpectedHeadSHA string `json:"expected_head_sha"`
	} `json:"details"`
}

// isStackedMergeRefusal reports GitHub's refusal to merge a stacked pull
// request through the synchronous endpoint.
func isStackedMergeRefusal(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(ghResponseText(err)), "merging stacked prs via this endpoint is not supported")
}

// mergeStackedPR merges a pull request of a GitHub stack. GitHub merges
// everything open below it along with it, so this refuses one that has any the
// caller did not name, or that moved since the caller checked it.
func (p *Provider) mergeStackedPR(ctx context.Context, repoPath string, prID int, method, pin string, named []vcs.PinnedPR) error {
	below, err := p.openPRsBelow(ctx, repoPath, prID)
	if err != nil {
		return err
	}
	for _, n := range below {
		at := slices.IndexFunc(named, func(pr vcs.PinnedPR) bool { return pr.Number == n })
		if at < 0 {
			return &vcs.StackedBelowError{PR: prID, Below: below}
		}
		live, err := p.readRESTPullRequest(ctx, repoPath, n)
		if err != nil {
			return fmt.Errorf("read PR #%d below: %w", n, err)
		}
		if !strings.EqualFold(live.Head.SHA, named[at].ExpectedHeadSHA) {
			return fmt.Errorf("%w: PR #%d below is at %s", vcs.ErrHeadMismatch, n, live.Head.SHA)
		}
	}
	path := fmt.Sprintf("repos/%s/pulls/%d/merge-async", repoFlag(repoPath), prID)
	args := []string{"api", "-X", "PUT", path, "-H", stackAPIVersion, "-f", "merge_method=" + method, "-f", "merge_action=direct_merge"}
	if pin != "" {
		args = append(args, "-f", "sha="+pin)
	}
	out, err := p.runGHWithTransientRetry(ctx, "merge stacked PR", args...)
	result, parseErr := parseAsyncMerge(out, err)
	if parseErr != nil {
		return parseErr
	}
	// A request already pending answers for its own head, which may not be the
	// one the caller checked.
	if pin != "" && result.Details.ExpectedHeadSHA != "" && !strings.EqualFold(result.Details.ExpectedHeadSHA, pin) {
		return fmt.Errorf("%w: a merge of head %s is already pending", vcs.ErrHeadMismatch, result.Details.ExpectedHeadSHA)
	}
	uuid := result.Details.UUID
	for waited := time.Duration(0); result.Status == "pending"; waited += asyncMergePoll {
		if uuid == "" {
			return errors.New("GitHub accepted the merge without an id to follow it by")
		}
		if waited >= asyncMergeWait {
			return fmt.Errorf("GitHub had not finished the merge after %s", asyncMergeWait)
		}
		p.sleepFn(asyncMergePoll)
		if err := ctx.Err(); err != nil {
			return err
		}
		out, err := p.runGHWithTransientRetry(ctx, "read stacked merge", "api", path+"/"+url.PathEscape(uuid), "-H", stackAPIVersion)
		if err != nil {
			return err
		}
		if result, err = parseAsyncMerge(out, nil); err != nil {
			return err
		}
	}
	if result.Status != "merged" {
		return fmt.Errorf("GitHub reported the merge as %s: %s", result.Status, result.Details.Message)
	}
	return nil
}

// parseAsyncMerge reads a background merge's state from a response. GitHub
// answers 409 with the pending request when one exists, which is a result, and
// 400 with a failed one, whose reason only the body carries.
func parseAsyncMerge(out string, err error) (asyncMergeResult, error) {
	body := out
	var ge *ghError
	if errors.As(err, &ge) {
		body = ge.stdout
	}
	var result asyncMergeResult
	parseErr := json.Unmarshal([]byte(body), &result)
	switch {
	case parseErr == nil && result.Status == "failed":
		return result, errors.New(result.Details.Message)
	case parseErr == nil && result.Status != "":
		return result, nil
	case err != nil:
		return result, err
	default:
		return result, fmt.Errorf("parse stacked merge: unexpected response %q", body)
	}
}

// openPRsBelow returns the open pull requests under prID in its stack, bottom
// first.
func (p *Provider) openPRsBelow(ctx context.Context, repoPath string, prID int) ([]int, error) {
	stack, err := p.stackOf(ctx, repoPath, prID)
	if err != nil {
		return nil, err
	}
	if stack == nil {
		return nil, fmt.Errorf("%w: no stack lists PR #%d", vcs.ErrStacksUnsupported, prID)
	}
	open := stack.open()
	return open[:slices.Index(append(open, prID), prID)], nil
}

// open returns the stack's open pull requests, bottom first.
func (s *prStack) open() []int {
	var open []int
	for _, pr := range s.PullRequests {
		if pr.State == "open" {
			open = append(open, pr.Number)
		}
	}
	return open
}

// stackOf returns the stack holding prID, or nil when it is in none. A
// repository without stacks answers 404, read as vcs.ErrStacksUnsupported.
func (p *Provider) stackOf(ctx context.Context, repoPath string, prID int) (*prStack, error) {
	out, err := p.gh(ctx, "api", fmt.Sprintf("repos/%s/stacks?pull_request=%d", repoFlag(repoPath), prID), "-H", stackAPIVersion)
	if err != nil {
		if strings.Contains(ghResponseText(err), "HTTP 404") {
			return nil, vcs.ErrStacksUnsupported
		}
		return nil, fmt.Errorf("read stack: %w", err)
	}
	var stacks []prStack
	if err := json.Unmarshal([]byte(out), &stacks); err != nil {
		return nil, fmt.Errorf("parse stack: %w", err)
	}
	for i := range stacks {
		for _, pr := range stacks[i].PullRequests {
			if pr.Number == prID {
				return &stacks[i], nil
			}
		}
	}
	return nil, nil
}

// SetPRBase implements vcs.PRStacker. GitHub refuses to change the base of a
// stacked pull request and can only dissolve a whole stack, so the parts below
// prID and those from prID up are linked again as two stacks.
func (p *Provider) SetPRBase(ctx context.Context, repoPath string, prID int, base string) error {
	ctx = withRoute(ctx, "SetPRBase", vcs.GitHubNWO(repoPath))
	defer p.InvalidatePR(repoPath, prID)
	stack, err := p.stackOf(ctx, repoPath, prID)
	if err != nil && !errors.Is(err, vcs.ErrStacksUnsupported) {
		return err
	}
	var open []int
	if stack != nil {
		open = stack.open()
		if err := p.dissolveStack(ctx, repoPath, stack.Number); err != nil {
			return err
		}
	}
	_, setErr := p.gh(ctx, "api", "-X", "PATCH", fmt.Sprintf("repos/%s/pulls/%d", repoFlag(repoPath), prID), "-f", "base="+base)
	if setErr != nil {
		setErr = fmt.Errorf("move PR #%d to %s: %w", prID, base, setErr)
	}
	at := slices.Index(open, prID)
	if at < 0 {
		return setErr
	}
	if setErr != nil {
		// The bases are as they were, so the stack can be too.
		return errors.Join(setErr, p.createStack(ctx, repoPath, open))
	}
	return errors.Join(p.createStack(ctx, repoPath, open[:at]), p.createStack(ctx, repoPath, open[at:]))
}

// JoinStack implements vcs.PRStacker.
func (p *Provider) JoinStack(ctx context.Context, repoPath string, below, prID int) error {
	ctx = withRoute(ctx, "JoinStack", vcs.GitHubNWO(repoPath))
	own, err := p.stackOf(ctx, repoPath, prID)
	if err != nil {
		return err
	}
	joining := []int{prID}
	if own != nil {
		open := own.open()
		if slices.Contains(open, below) {
			return nil
		}
		if len(open) == 0 || open[0] != prID {
			return fmt.Errorf("PR #%d is already inside another stack", prID)
		}
		joining = open
	}
	under, err := p.stackOf(ctx, repoPath, below)
	if err != nil {
		return err
	}
	if under != nil {
		if open := under.open(); len(open) == 0 || open[len(open)-1] != below {
			// A stack is one line and another pull request already continues it.
			return nil
		}
	}
	if own != nil {
		if err := p.dissolveStack(ctx, repoPath, own.Number); err != nil {
			return err
		}
	}
	if under == nil {
		return p.createStack(ctx, repoPath, append([]int{below}, joining...))
	}
	return p.sendStack(ctx, fmt.Sprintf("repos/%s/stacks/%d/add", repoFlag(repoPath), under.Number), joining)
}

// createStack links prs, bottom first. One pull request is no stack.
func (p *Provider) createStack(ctx context.Context, repoPath string, prs []int) error {
	if len(prs) < 2 {
		return nil
	}
	return p.sendStack(ctx, fmt.Sprintf("repos/%s/stacks", repoFlag(repoPath)), prs)
}

func (p *Provider) sendStack(ctx context.Context, path string, prs []int) error {
	args := make([]string, 0, 6+2*len(prs))
	args = append(args, "api", "-X", "POST", path, "-H", stackAPIVersion)
	for _, pr := range prs {
		args = append(args, "-F", "pull_requests[]="+strconv.Itoa(pr))
	}
	if _, err := p.gh(ctx, args...); err != nil {
		return fmt.Errorf("stack PRs %v: %w", prs, err)
	}
	return nil
}

func (p *Provider) dissolveStack(ctx context.Context, repoPath string, number int) error {
	if _, err := p.gh(ctx, "api", "-X", "POST", fmt.Sprintf("repos/%s/stacks/%d/unstack", repoFlag(repoPath), number), "-H", stackAPIVersion); err != nil {
		return fmt.Errorf("dissolve stack %d: %w", number, err)
	}
	return nil
}

// retargetPRsOff points every open pull request based on branch at base
// instead. GitHub closes a pull request whose base branch is deleted, so the
// branch may go only once this returns nil.
func (p *Provider) retargetPRsOff(ctx context.Context, repoPath, branch, base string) error {
	if base == "" || base == branch {
		return errors.New("no branch to move its pull requests to")
	}
	query := url.Values{"state": {"open"}, "base": {branch}, "per_page": {"100"}}
	out, err := p.gh(ctx, "api", fmt.Sprintf("repos/%s/pulls?%s", repoFlag(repoPath), query.Encode()))
	if err != nil {
		return fmt.Errorf("list pull requests based on it: %w", err)
	}
	var prs []struct {
		Number int `json:"number"`
	}
	if err := json.Unmarshal([]byte(out), &prs); err != nil {
		return fmt.Errorf("parse pull requests based on it: %w", err)
	}
	if len(prs) == 100 {
		return errors.New("too many pull requests are based on it")
	}
	for _, pr := range prs {
		if _, err := p.gh(ctx, "api", "-X", "PATCH", fmt.Sprintf("repos/%s/pulls/%d", repoFlag(repoPath), pr.Number), "-f", "base="+base); err != nil {
			return fmt.Errorf("move PR #%s to %s: %w", strconv.Itoa(pr.Number), base, err)
		}
		p.logger.Info().Int("number", pr.Number).Str("from", branch).Str("to", base).Msg("moved a PR off a merged branch")
	}
	return nil
}
