package git

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// TestInjectPRNumbers_StackedBranchKeepsBorrowedTags pins the stacked-branch
// case: a branch stacked on another PR carries that PR's commits, already
// tagged for it, followed by its own tagless commits. Injection must tag only
// the tagless commits and leave the borrowed ones byte-identical (same SHA),
// never stacking a second tag in front of the first.
func TestInjectPRNumbers_StackedBranchKeepsBorrowedTags(t *testing.T) {
	ctx := context.Background()
	branch := "cron-inject-stacked"
	borrowed := []string{
		"feat(web): [#41] add widget",
		"fix: [#41] repair thing",
		"chore(ci) tweak pipeline [#41]", // non-conventional, tag appended
	}
	repoDir := injectTestBranch(t, branch, append(append([]string{}, borrowed...),
		"feat(web): extend widget",
		"test: cover widget",
	)...)
	borrowedTip := gitOutput(t, repoDir, "rev-parse", "HEAD~2")
	mgr := NewManager(zerolog.Nop())

	if err := mgr.InjectPRNumbers(ctx, repoDir, branch, 42, "refs/remotes/origin/main"); err != nil {
		t.Fatalf("InjectPRNumbers: %v", err)
	}

	if got := gitOutput(t, repoDir, "rev-parse", "HEAD~2"); got != borrowedTip {
		t.Errorf("borrowed commits were rewritten: tip before=%s after=%s", borrowedTip, got)
	}
	got := strings.Split(gitOutput(t, repoDir, "log", "--reverse", "--format=%s", "origin/main..HEAD"), "\n")
	want := append(append([]string{}, borrowed...),
		"feat(web): [#42] extend widget",
		"test: [#42] cover widget",
	)
	if !slices.Equal(got, want) {
		t.Fatalf("subjects =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// A test-local pattern, not the production one, so this assertion still
	// means something if anyPRTagPattern is ever loosened.
	prTag := regexp.MustCompile(`\[#[0-9]+\]`)
	for _, s := range got {
		if n := len(prTag.FindAllString(s, -1)); n != 1 {
			t.Errorf("subject %q carries %d PR tags, want exactly 1", s, n)
		}
	}
}

// TestInjectPRNumbers_AllTaggedForOtherPRsSkipsRebase pins the pre-scan half
// of the stacked-branch rule: when every commit already carries some PR's
// tag, injection is a true no-op — same HEAD, and no rebase entry in HEAD's
// reflog (see TestInjectPRNumbers_OnlyPlaceholderCommitSkipsRebase for why
// the reflog is the discriminator).
func TestInjectPRNumbers_AllTaggedForOtherPRsSkipsRebase(t *testing.T) {
	ctx := context.Background()
	branch := "cron-inject-all-other-tags"
	repoDir := injectTestBranch(t, branch,
		"feat(web): [#41] add widget",
		"fix: [#40] repair thing",
		"docs(web): [#42] describe widget",
	)
	mgr := NewManager(zerolog.Nop())

	headBefore := gitOutput(t, repoDir, "rev-parse", "HEAD")
	reflogBefore := gitOutput(t, repoDir, "reflog", "show", "--format=%gs", "HEAD")
	if err := mgr.InjectPRNumbers(ctx, repoDir, branch, 42, "refs/remotes/origin/main"); err != nil {
		t.Fatalf("InjectPRNumbers: %v", err)
	}

	if got := gitOutput(t, repoDir, "rev-parse", "HEAD"); got != headBefore {
		t.Errorf("HEAD changed: before=%s after=%s", headBefore, got)
	}
	if got := gitOutput(t, repoDir, "reflog", "show", "--format=%gs", "HEAD"); got != reflogBefore {
		t.Errorf("InjectPRNumbers ran a rebase on an all-tagged branch; HEAD reflog grew:\nbefore:\n%s\nafter:\n%s",
			reflogBefore, got)
	}
}
