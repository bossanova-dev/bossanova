package github

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/recurser/bossalib/kit/vcs"
)

// rawIssueComment is the subset of a REST issue comment the marker read needs.
type rawIssueComment struct {
	ID   int64  `json:"id"`
	Body string `json:"body"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
	AuthorAssociation string    `json:"author_association"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// writtenAt is when the comment's body was last written: its update time, or
// its creation time when it was never edited.
func (c rawIssueComment) writtenAt() time.Time {
	if c.UpdatedAt.After(c.CreatedAt) {
		return c.UpdatedAt
	}
	return c.CreatedAt
}

// FindPRCommentsWithMarker implements vcs.Provider. It reads every page of the
// PR's conversation (issue) comments — GitHub returns them oldest first with
// no server-side ordering option on this endpoint — and returns the marked
// ones most recently written first. An evidence comment is edited in place on
// every verify run, so the update time, not the creation time, is when its
// current body was recorded.
func (p *Provider) FindPRCommentsWithMarker(ctx context.Context, repoPath string, prID int, marker string) ([]vcs.PRComment, error) {
	ctx = withRoute(ctx, "FindPRCommentsWithMarker", vcs.GitHubNWO(repoPath))
	if strings.TrimSpace(marker) == "" {
		return nil, errors.New("find PR comments: marker is empty")
	}
	comments, err := p.listIssueComments(ctx, repoPath, prID)
	if err != nil {
		return nil, err
	}
	var marked []vcs.PRComment
	for _, c := range comments {
		if !strings.Contains(c.Body, marker) {
			continue
		}
		marked = append(marked, vcs.PRComment{
			Body:              c.Body,
			AuthorLogin:       c.User.Login,
			AuthorAssociation: c.AuthorAssociation,
			WrittenAt:         c.writtenAt(),
			CreatedAt:         c.CreatedAt,
			ID:                c.ID,
		})
	}
	vcs.SortPRCommentsNewestFirst(marked)
	return marked, nil
}

func (p *Provider) listIssueComments(ctx context.Context, repoPath string, prID int) ([]rawIssueComment, error) {
	out, err := p.ghConditionalSinglePage(ctx, fmt.Sprintf("repos/%s/issues/%d/comments?per_page=100", repoFlag(repoPath), prID))
	if err != nil {
		return nil, fmt.Errorf("list PR comments: %w", err)
	}
	return decodePaginatedPages[rawIssueComment](out, "PR comments")
}

// commitName is a commit written in full, as a review names what it read.
var commitName = regexp.MustCompile(`\b[0-9a-f]{40}\b`)

// IsReviewed implements vcs.ReviewedReader. GitHub lets nobody review their own
// PR, so an agent on the author's account writes its review as a comment: one
// that names a commit counts too. A bot's does not: a secret or coverage scanner
// names commits as well, and a bot that reviews can leave a review.
func (p *Provider) IsReviewed(ctx context.Context, repoPath string, prID int) (bool, error) {
	ctx = withRoute(ctx, "IsReviewed", vcs.GitHubNWO(repoPath))
	reviews, err := p.listRawReviews(ctx, repoPath, prID)
	if err != nil {
		return false, err
	}
	for _, r := range reviews {
		if r.State != "PENDING" && vcs.IsTrustedReviewAuthor(r.User.Login, r.AuthorAssociation) {
			return true, nil
		}
	}
	comments, err := p.listIssueComments(ctx, repoPath, prID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(comments, func(c rawIssueComment) bool {
		return vcs.IsTrustedAuthorAssociation(c.AuthorAssociation) && !vcs.IsReviewBotLogin(c.User.Login) && commitName.MatchString(c.Body)
	}), nil
}
