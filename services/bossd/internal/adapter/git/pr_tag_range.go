package git

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// tagRewriteUpstream returns the commit to rebase rev onto so that every untagged
// commit of branch can be tagged, or "" when none needs a tag, and how many
// untagged commits it leaves as they are.
//
// Commits that another remote branch also holds are not this branch's: a PR into
// an integration branch carries hundreds of them past main, and rewriting them
// would put copies of other people's work into the PR. So where there are any,
// the rewrite starts above them, and above the newest merge, which may have
// brought some in. A branch built on this one (see builtOn) says nothing about
// whose the commits are.
func tagRewriteUpstream(ctx context.Context, worktreePath, rev, branch, baseRef string) (string, int, error) {
	base, err := runGit(ctx, worktreePath, "merge-base", rev, baseRef)
	if err != nil {
		return "", 0, fmt.Errorf("merge-base %s %s: %w", rev, baseRef, err)
	}
	base = strings.TrimSpace(base)
	all, err := commitsSince(ctx, worktreePath, base+".."+rev)
	if err != nil {
		return "", 0, err
	}
	built, err := builtOn(ctx, worktreePath, rev, branch, baseRef)
	if err != nil {
		return "", 0, err
	}
	others := []string{"--not"}
	for _, ref := range built {
		others = append(others, "--exclude="+ref)
	}
	own, err := commitsSince(ctx, worktreePath, append([]string{base + ".." + rev}, append(others, "--remotes=origin")...)...)
	if err != nil {
		return "", 0, err
	}
	isAllOwn := len(own) == len(all)

	untagged, taggable := 0, 0
	for _, c := range all {
		if c.needsTag() {
			untagged++
		}
	}
	upstream := ""
	for _, c := range own {
		if !isAllOwn && len(c.parents) != 1 {
			break
		}
		if !c.needsTag() {
			continue
		}
		if isAllOwn {
			return base, 0, nil
		}
		taggable++
		upstream = c.parents[0]
	}
	return upstream, untagged - taggable, nil
}

// builtOn returns branch and the branches on origin built on it, as origin/<name>:
// those holding all of rev, and those bossd stacked on an earlier head of one of
// these, which do not hold what was committed since. A stack that starts at any
// other commit, or inside baseRef, is not one: that is how a branch below this one
// looks, and its commits are not this branch's to rewrite.
func builtOn(ctx context.Context, worktreePath, rev, branch, baseRef string) ([]string, error) {
	holding, err := runGit(ctx, worktreePath, "for-each-ref", "--contains", rev, "--format=%(refname:lstrip=2)", "refs/remotes/origin")
	if err != nil {
		return nil, fmt.Errorf("list branches built on %s: %w", rev, err)
	}
	built := append([]string{"origin/" + branch}, strings.Fields(holding)...)
	starts, err := stackStarts(ctx, worktreePath)
	if err != nil {
		return nil, err
	}
	listed, err := runGit(ctx, worktreePath, "for-each-ref", "--format=%(refname:lstrip=2)", "refs/remotes/origin")
	if err != nil {
		return nil, fmt.Errorf("list branches on origin: %w", err)
	}
	onOrigin := strings.Fields(listed)
	// built grows as it is walked, so a branch stacked on a child is found too.
	for i := 0; i < len(built); i++ {
		if !slices.Contains(onOrigin, built[i]) {
			continue
		}
		heads, err := runGit(ctx, worktreePath, "reflog", "show", "--format=%H", "refs/remotes/"+built[i])
		if err != nil {
			return nil, fmt.Errorf("read history of %s: %w", built[i], err)
		}
		held := strings.Fields(heads)
		for _, ref := range onOrigin {
			start := starts[strings.TrimPrefix(ref, "origin/")]
			if slices.Contains(built, ref) || !slices.Contains(held, start) {
				continue
			}
			own, err := runGit(ctx, worktreePath, "rev-list", "--max-count=1", baseRef+".."+start)
			if err != nil {
				return nil, fmt.Errorf("read where %s was stacked: %w", ref, err)
			}
			if strings.TrimSpace(own) != "" {
				built = append(built, ref)
			}
		}
	}
	return built, nil
}

type rangeCommit struct {
	parents []string
	subject string
}

// needsTag skips the placeholder by classification, not by exact match: older
// payloads tagged it, and those tags stack (see draftPRPlaceholderTagRE).
func (c rangeCommit) needsTag() bool {
	return c.subject != "" && !IsDraftPRPlaceholderSubject(c.subject) && !anyPRTagRE.MatchString(c.subject)
}

// commitsSince lists the commits of a git log range, newest first.
func commitsSince(ctx context.Context, worktreePath string, revs ...string) ([]rangeCommit, error) {
	out, err := runGit(ctx, worktreePath, append([]string{"log", "--topo-order", "--format=%H%x09%P%x09%s"}, revs...)...)
	if err != nil {
		return nil, fmt.Errorf("list commits since base: %w", err)
	}
	var commits []rangeCommit
	for line := range strings.Lines(out) {
		fields := strings.SplitN(strings.TrimRight(line, "\n"), "\t", 3)
		if len(fields) != 3 {
			return nil, fmt.Errorf("read commit %q", line)
		}
		commits = append(commits, rangeCommit{parents: strings.Fields(fields[1]), subject: strings.TrimSpace(fields[2])})
	}
	return commits, nil
}

// branchIsPublished reports that branch is on origin as it is here, and that a run
// would tag none of its commits, so nothing is left to do for it.
func branchIsPublished(ctx context.Context, worktreePath, branch, remoteHead, baseRef string) (bool, error) {
	ref := "refs/heads/" + branch
	head, err := runGit(ctx, worktreePath, "rev-parse", "--verify", ref)
	if err != nil {
		return false, fmt.Errorf("resolve %s: %w", ref, err)
	}
	if strings.TrimSpace(head) != remoteHead {
		return false, nil
	}
	upstream, _, err := tagRewriteUpstream(ctx, worktreePath, ref, branch, baseRef)
	return err == nil && upstream == "", err
}

// undoTagRewrite puts branch back to before after its rewrite could not be pushed,
// or the agent's next push would publish it. It moves the branch only while that
// is still at rewritten: the agent may have committed, or checked out another
// branch, during a slow push. The worktree's files are not touched, and need not
// be, because the two commits hold the same ones.
func undoTagRewrite(ctx context.Context, worktreePath, branch, before, rewritten string) error {
	before, rewritten = strings.TrimSpace(before), strings.TrimSpace(rewritten)
	if _, err := runGit(ctx, worktreePath, "diff", "--quiet", before, rewritten); err != nil {
		return fmt.Errorf("%s keeps its rewritten commits, because their files differ from the ones before: %w", branch, err)
	}
	if _, err := runGit(ctx, worktreePath, "update-ref", "refs/heads/"+branch, before, rewritten); err != nil {
		return fmt.Errorf("%s keeps its rewritten commits, because it moved on: %w", branch, err)
	}
	return nil
}
