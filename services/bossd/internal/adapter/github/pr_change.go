package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/recurser/bossalib/kit/vcs"
)

// PRChanged reports whether a PR has changed on GitHub since the last call for
// it. The first call for a PR, or for a head, has nothing to compare with and
// reports a change. With headSHA set it also covers that commit's checks.
//
// An unchanged answer is a 304, which spends no quota.
func (p *Provider) PRChanged(ctx context.Context, repoPath string, prID int, headSHA string) (bool, error) {
	ctx = withRoute(ctx, "PRChanged", vcs.GitHubNWO(repoPath))
	repo := repoFlag(repoPath)
	changed, err := p.markChanged(ctx, fmt.Sprintf("repos/%s/pulls/%d", repo, prID), nil)
	if err != nil || headSHA == "" {
		return changed, err
	}
	commit := fmt.Sprintf("repos/%s/commits/%s", repo, headSHA)
	runs, err := p.markChanged(ctx, commit+"/check-runs?per_page=100", checkRunsMark)
	if err != nil {
		return changed, err
	}
	statuses, err := p.markChanged(ctx, commit+"/status?per_page=100", commitStatusMark)
	return changed || runs || statuses, err
}

// markChanged reads path conditionally and reports whether what mark makes of
// its body differs from the last read. A nil mark compares the ETag.
func (p *Provider) markChanged(ctx context.Context, path string, mark func(body string) (string, error)) (bool, error) {
	args := []string{"api", path, "-i"}
	last, seen := p.changeMarks.get(path)
	if seen {
		args = append(args, "-H", "If-None-Match: "+last.etag)
	}
	out, err := p.gh(ctx, args...)
	status, headers, body := parseIncludedResponse(includedOutput(out, err))
	if status == http.StatusNotModified && seen {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	etag := headers.Get("ETag")
	if etag == "" {
		return false, errors.New("GitHub answered without an ETag")
	}
	now := etag
	if mark != nil {
		if now, err = mark(body); err != nil {
			return false, fmt.Errorf("read %s: %w", path, err)
		}
	}
	p.changeMarks.put(path, etag, now)
	return !seen || now != last.body, nil
}

// checkRunsMark is which checks failed and whether any is still running. Each
// job of a CI run changes the list several times over, and only these two
// change what a session shows.
func checkRunsMark(body string) (string, error) {
	var raw struct {
		CheckRuns []restCheckRun `json:"check_runs"`
	}
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		return "", err
	}
	var failed []string
	isRunning := false
	for _, r := range raw.CheckRuns {
		switch {
		case r.Status != "completed":
			isRunning = true
		case r.Conclusion != "success" && r.Conclusion != "neutral" && r.Conclusion != "skipped":
			failed = append(failed, r.Name)
		}
	}
	slices.Sort(failed)
	return fmt.Sprintf("running=%t any=%t failed=%q", isRunning, len(raw.CheckRuns) > 0, failed), nil
}

func commitStatusMark(body string) (string, error) {
	var raw struct {
		Statuses []restCommitStatus `json:"statuses"`
	}
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		return "", err
	}
	states := make([]string, 0, len(raw.Statuses))
	for _, s := range raw.Statuses {
		states = append(states, s.Context+"="+s.State)
	}
	slices.Sort(states)
	return strings.Join(states, "\n"), nil
}
