package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/recurser/bossalib/kit/vcs"
)

// MyLogin is the login the person's own gh is signed in with on the
// repository's host. It is read once per daemon run: a person who signs in as
// somebody else restarts nothing, but the pull requests picked up until the
// next start are those of the first login.
func (p *Provider) MyLogin(ctx context.Context, repoPath string) (string, error) {
	_, _, host, ok := vcs.GitHubRepoParts(repoPath)
	if !ok {
		return "", fmt.Errorf("read your GitHub login: invalid GitHub repo %q", repoPath)
	}
	if known, ok := p.logins.Load(host); ok {
		if login, ok := known.(string); ok {
			return login, nil
		}
	}
	args := []string{"api", "user"}
	if host != "" {
		args = append(args, "--hostname", host)
	}
	out, err := p.gh(withRoute(ctx, "MyLogin", ""), args...)
	if err != nil {
		return "", fmt.Errorf("read your GitHub login: %w", err)
	}
	var user struct {
		Login string `json:"login"`
	}
	if err := json.Unmarshal([]byte(out), &user); err != nil {
		return "", fmt.Errorf("read your GitHub login: %w", err)
	}
	if user.Login == "" {
		return "", errors.New("read your GitHub login: GitHub named nobody")
	}
	p.logins.Store(host, user.Login)
	return user.Login, nil
}
