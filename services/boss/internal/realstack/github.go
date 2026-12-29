package realstack

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossalib/kit/vcs"
)

// GHResponse is one explicitly supported invocation of the fake GitHub CLI.
// Any invocation absent from the fixture fails instead of returning empty success.
type GHResponse struct {
	Args     []string `json:"args"`
	Stdout   string   `json:"stdout"`
	Stderr   string   `json:"stderr,omitempty"`
	ExitCode int      `json:"exit_code"`
	Hold     string   `json:"hold,omitempty"`
}

// SetGHResponses replaces this stack's exact-argv GitHub responses.
func (s *Stack) SetGHResponses(t testing.TB, responses []GHResponse) {
	t.Helper()
	data, err := json.Marshal(struct {
		Responses []GHResponse `json:"responses"`
	}{responses})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.home, "gh.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

var holdName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// WaitHoldEntered waits for the fake GitHub invocation to publish its entered marker.
func (s *Stack) WaitHoldEntered(ctx context.Context, name string) error {
	if !holdName.MatchString(name) {
		return fmt.Errorf("invalid hold name %q", name)
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(s.home, "holds", name+".entered")); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("read hold %s: %w", name, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// ReleaseHold releases a held invocation, including one that has not entered yet.
func (s *Stack) ReleaseHold(name string) error {
	if !holdName.MatchString(name) {
		return fmt.Errorf("invalid hold name %q", name)
	}
	dir := filepath.Join(s.home, "holds")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create holds: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".release"), nil, 0o600); err != nil {
		return fmt.Errorf("release hold %s: %w", name, err)
	}
	return nil
}

// OpenPRListResponse supplies the exact bounded list query used by bossd.
// Keep this fixture query aligned with the GitHub adapter's open-list contract.
func OpenPRListResponse(repo, nodes string) GHResponse {
	const query = `query($owner: String!, $name: String!, $cursor: String) {
  repository(owner: $owner, name: $name) {
    pullRequests(states: OPEN, first: 100, after: $cursor, orderBy: {field: CREATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes {
        number title headRefName baseRefName headRefOid state isDraft isCrossRepository createdAt updatedAt author { login __typename }
        authorship: commits(first: 10) {
          totalCount
          nodes { commit { authors(first: 5) { totalCount nodes { email user { login } } } } }
        }
      }
    }
  }
}`
	nwo, host := repo, ""
	if canonical := vcs.NormalizeRepoURL(repo); canonical != "" {
		u, _ := url.Parse(canonical)
		nwo, host = vcs.RepoSlug(canonical), u.Hostname()
	}
	owner, name, _ := strings.Cut(nwo, "/")
	if nodes == "null" {
		nodes = "[]"
	}
	args := []string{"api", "graphql", "-f", "query=" + query, "-f", "owner=" + owner, "-f", "name=" + name}
	if host != "" {
		args = append(args, "--hostname", host)
	}
	return GHResponse{
		Args:   args,
		Stdout: `{"data":{"repository":{"pullRequests":{"pageInfo":{"hasNextPage":false},"nodes":` + nodes + `}}}}`,
	}
}

// PRStatusResponse supplies the per-PR status query, including scenario-local repo keys.
func PRStatusResponse(repo string, number int, pr string) GHResponse {
	owner, name, host := fixtureRepoParts(repo)
	return GHResponse{Args: vcs.GitHubPRStatusQueryArgs(owner, name, host, number, ""), Stdout: `{"data":{"repository":{"pullRequest":` + pr + `}}}`}
}

// PRChecksResponse supplies the per-PR rollup query from context-node JSON.
func PRChecksResponse(repo string, number int, contexts string) GHResponse {
	owner, name, host := fixtureRepoParts(repo)
	return GHResponse{Args: vcs.GitHubPRChecksQueryArgs(owner, name, host, number, ""), Stdout: `{"data":{"repository":{"pullRequest":{"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":false},"nodes":` + contexts + `}}}}]}}}}}`}
}

func fixtureRepoParts(repo string) (owner, name, host string) {
	owner, name, host, ok := vcs.GitHubRepoParts(repo)
	if !ok {
		owner, name, _ = strings.Cut(repo, "/")
		host = ""
	}
	return owner, name, host
}
