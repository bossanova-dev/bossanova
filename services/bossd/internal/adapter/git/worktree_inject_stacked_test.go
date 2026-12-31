package git

import (
	"context"
	"os"
	"path/filepath"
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

// integrationBranch builds a branch started from an integration branch that
// carries one untagged commit of somebody else, as origin/next does here.
func integrationBranch(t *testing.T, branch string, own ...string) (repoDir, nextTip string) {
	t.Helper()
	repoDir = initTestRepo(t)
	gitOutput(t, repoDir, "checkout", "-b", "next")
	for _, s := range []string{"feat(api): [#7] add route", "fix(api): [ABC-1] mend route", "docs: [#8] describe route"} {
		gitOutput(t, repoDir, "commit", "--allow-empty", "-m", s)
	}
	gitOutput(t, repoDir, "push", "-u", "origin", "HEAD:refs/heads/next")
	nextTip = gitOutput(t, repoDir, "rev-parse", "HEAD")
	gitOutput(t, repoDir, "checkout", "-b", branch)
	for _, s := range own {
		gitOutput(t, repoDir, "commit", "--allow-empty", "-m", s)
	}
	gitOutput(t, repoDir, "push", "-u", "origin", "HEAD:refs/heads/"+branch)
	return repoDir, nextTip
}

// so-apps#2990 on 31 Dec 2026: a PR into next-j was measured from main, and 230
// commits of other PRs were rewritten into the agent's branch.
func TestInjectPRNumbers_LeavesCommitsOfAnotherBranch_Sessions_AC569301(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(zerolog.Nop())

	t.Run("nothing of its own to tag", func(t *testing.T) {
		repoDir, _ := integrationBranch(t, "part-1", "feat: [#42] add part")
		before := gitOutput(t, repoDir, "rev-parse", "HEAD")
		if err := mgr.InjectPRNumbers(ctx, repoDir, "part-1", 42, "refs/remotes/origin/main"); err != nil {
			t.Fatalf("InjectPRNumbers: %v", err)
		}
		if got := gitOutput(t, repoDir, "rev-parse", "HEAD"); got != before {
			t.Errorf("HEAD = %s, want %s untouched", got, before)
		}
	})

	t.Run("tags its own only", func(t *testing.T) {
		repoDir, nextTip := integrationBranch(t, "part-2", "feat: add part", "fix: [#42] mend part")
		if err := mgr.InjectPRNumbers(ctx, repoDir, "part-2", 42, "refs/remotes/origin/main"); err != nil {
			t.Fatalf("InjectPRNumbers: %v", err)
		}
		got := gitOutput(t, repoDir, "log", "--reverse", "--format=%s", nextTip+"..HEAD")
		if want := "feat: [#42] add part\nfix: [#42] mend part"; got != want {
			t.Errorf("subjects = %q, want %q", got, want)
		}
		if gitOutput(t, repoDir, "rev-parse", "HEAD") != gitOutput(t, repoDir, "rev-parse", "origin/part-2") {
			t.Error("the tagged commits were not pushed")
		}
	})

	t.Run("after merging the other branch in", func(t *testing.T) {
		repoDir, nextTip := integrationBranch(t, "part-3", "feat: [#42] add part")
		gitOutput(t, repoDir, "checkout", "next")
		gitOutput(t, repoDir, "commit", "--allow-empty", "-m", "fix(api): [ABC-2] mend it again")
		gitOutput(t, repoDir, "push", "origin", "next")
		newTip := gitOutput(t, repoDir, "rev-parse", "HEAD")
		gitOutput(t, repoDir, "checkout", "part-3")
		gitOutput(t, repoDir, "merge", "--no-ff", "-m", "Merge next", "next")
		merge := gitOutput(t, repoDir, "rev-parse", "HEAD")
		gitOutput(t, repoDir, "commit", "--allow-empty", "-m", "test: cover part")
		if err := mgr.InjectPRNumbers(ctx, repoDir, "part-3", 42, "refs/remotes/origin/main"); err != nil {
			t.Fatalf("InjectPRNumbers: %v", err)
		}
		if got := gitOutput(t, repoDir, "rev-parse", "HEAD^"); got != merge {
			t.Errorf("the merge was rewritten: %s, want %s (next %s, %s)", got, merge, nextTip, newTip)
		}
		if got := gitOutput(t, repoDir, "log", "-1", "--format=%s"); got != "test: [#42] cover part" {
			t.Errorf("subject = %q", got)
		}
	})
}

// A stacked or split session's branch holds all of its parent's, so it must not
// make the parent's commits look like somebody else's.
func TestInjectPRNumbers_TagsAParentWithASessionBuiltOnIt_Sessions_AC569301(t *testing.T) {
	repoDir := injectTestBranch(t, "parent", "feat: add part", "fix: mend part")
	gitOutput(t, repoDir, "checkout", "-b", "child")
	gitOutput(t, repoDir, "commit", "--allow-empty", "-m", "feat: add the next part")
	gitOutput(t, repoDir, "push", "-u", "origin", "HEAD:refs/heads/child")
	gitOutput(t, repoDir, "checkout", "parent")

	if err := NewManager(zerolog.Nop()).InjectPRNumbers(context.Background(), repoDir, "parent", 42, "refs/remotes/origin/main"); err != nil {
		t.Fatalf("InjectPRNumbers: %v", err)
	}
	got := gitOutput(t, repoDir, "log", "--reverse", "--format=%s", "origin/main..origin/parent")
	if want := "feat: [#42] add part\nfix: [#42] mend part"; got != want {
		t.Errorf("subjects = %q, want %q", got, want)
	}
}

// The parent goes on after the sessions above it were stacked, so none of them
// holds its latest commit, and each still holds its earlier ones.
func TestInjectPRNumbers_TagsAParentThatWentOnAfterItWasStackedOn_Sessions_AC569301(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(zerolog.Nop())
	repoDir := injectTestBranch(t, "part-1")
	commitFile(t, repoDir, "one", "one")
	gitOutput(t, repoDir, "push", "origin", "part-1")
	below := "part-1"
	for _, next := range []string{"part-2", "part-3"} {
		if _, err := mgr.SplitBranch(ctx, repoDir, below, "main", next); err != nil {
			t.Fatalf("SplitBranch %s: %v", next, err)
		}
		commitFile(t, repoDir, next, next)
		gitOutput(t, repoDir, "push", "origin", next)
		below = next
	}
	gitOutput(t, repoDir, "checkout", "part-1")
	commitFile(t, repoDir, "two", "two")

	if err := mgr.InjectPRNumbers(ctx, repoDir, "part-1", 42, "refs/remotes/origin/main"); err != nil {
		t.Fatalf("InjectPRNumbers: %v", err)
	}
	got := gitOutput(t, repoDir, "log", "--reverse", "--format=%s", "origin/main..origin/part-1")
	if want := "one [#42]\ntwo [#42]"; got != want {
		t.Errorf("subjects = %q, want %q", got, want)
	}
}

// The branch below a stacked one is stacked too, on work this branch holds but
// never ended at: its commits are still its own.
func TestInjectPRNumbers_LeavesAStackedBranchBelow_Sessions_AC569301(t *testing.T) {
	repoDir := injectTestBranch(t, "bottom", "feat: add bottom")
	gitOutput(t, repoDir, "checkout", "-b", "middle")
	gitOutput(t, repoDir, "update-ref", stackRefPrefix+"middle", "bottom")
	gitOutput(t, repoDir, "commit", "--allow-empty", "-m", "feat: add middle")
	gitOutput(t, repoDir, "push", "-u", "origin", "middle")
	middle := gitOutput(t, repoDir, "rev-parse", "HEAD")
	gitOutput(t, repoDir, "checkout", "-b", "top")
	gitOutput(t, repoDir, "update-ref", stackRefPrefix+"top", "middle")
	gitOutput(t, repoDir, "commit", "--allow-empty", "-m", "feat: add top")
	gitOutput(t, repoDir, "push", "-u", "origin", "top")

	if err := NewManager(zerolog.Nop()).InjectPRNumbers(context.Background(), repoDir, "top", 42, "refs/remotes/origin/main"); err != nil {
		t.Fatalf("InjectPRNumbers: %v", err)
	}
	if got := gitOutput(t, repoDir, "rev-parse", "HEAD^"); got != middle {
		t.Errorf("the branches below were rewritten: %s, want %s", got, middle)
	}
	if got := gitOutput(t, repoDir, "log", "-1", "--format=%s"); got != "feat: [#42] add top" {
		t.Errorf("subject = %q", got)
	}
}

// Every session moved back onto the base has a stack that starts there, and a
// branch may have been pushed at that commit before it took another's work.
func TestInjectPRNumbers_LeavesABranchStackedOnTheBase_Sessions_AC569301(t *testing.T) {
	repoDir := injectTestBranch(t, "theirs", "feat: add theirs")
	gitOutput(t, repoDir, "update-ref", stackRefPrefix+"theirs", "main")
	theirs := gitOutput(t, repoDir, "rev-parse", "HEAD")
	gitOutput(t, repoDir, "checkout", "-b", "mine", "main")
	gitOutput(t, repoDir, "push", "-u", "origin", "mine")
	gitOutput(t, repoDir, "merge", "--ff-only", "theirs")
	gitOutput(t, repoDir, "commit", "--allow-empty", "-m", "feat: add mine")
	gitOutput(t, repoDir, "push", "origin", "mine")

	if err := NewManager(zerolog.Nop()).InjectPRNumbers(context.Background(), repoDir, "mine", 42, "refs/remotes/origin/main"); err != nil {
		t.Fatalf("InjectPRNumbers: %v", err)
	}
	if got := gitOutput(t, repoDir, "rev-parse", "HEAD^"); got != theirs {
		t.Errorf("the other branch's commit was rewritten: %s, want %s", got, theirs)
	}
}

func TestInjectPRNumbers_FailedPushPutsTheBranchBack_Sessions_AC569301(t *testing.T) {
	repoDir := injectTestBranch(t, "refused", "feat: add part")
	before := gitOutput(t, repoDir, "rev-parse", "HEAD")
	gitOutput(t, repoDir, "remote", "set-url", "--push", "origin", repoDir+"-missing")

	err := NewManager(zerolog.Nop()).InjectPRNumbers(context.Background(), repoDir, "refused", 42, "refs/remotes/origin/main")
	if err == nil || !strings.Contains(err.Error(), "force-push rewritten commits") {
		t.Fatalf("err = %v, want the failed push", err)
	}
	if got := gitOutput(t, repoDir, "rev-parse", "HEAD"); got != before {
		t.Errorf("HEAD = %s, want %s: the agent's next push would publish the rewrite", got, before)
	}
}

// The agent goes on while a slow push fails.
func TestUndoTagRewrite_LeavesWhatTheAgentDidSince_Sessions_AC569301(t *testing.T) {
	repoDir := injectTestBranch(t, "part", "feat: add part")
	before := gitOutput(t, repoDir, "rev-parse", "HEAD")
	gitOutput(t, repoDir, "commit", "--amend", "--allow-empty", "-m", "feat: [#42] add part")
	rewritten := gitOutput(t, repoDir, "rev-parse", "HEAD")

	gitOutput(t, repoDir, "checkout", "-b", "child")
	gitOutput(t, repoDir, "commit", "--allow-empty", "-m", "feat: add the next part")
	child := gitOutput(t, repoDir, "rev-parse", "HEAD")
	if err := undoTagRewrite(t.Context(), repoDir, "part", before, rewritten); err != nil {
		t.Fatal(err)
	}
	if got := gitOutput(t, repoDir, "rev-parse", "part", "child"); got != before+"\n"+child {
		t.Errorf("part and child = %q, want part put back and child as it was", got)
	}

	gitOutput(t, repoDir, "branch", "-f", "part", "child")
	if err := undoTagRewrite(t.Context(), repoDir, "part", before, rewritten); err == nil {
		t.Error("part has a new commit, want it kept and an error")
	}
	if got := gitOutput(t, repoDir, "rev-parse", "part"); got != child {
		t.Errorf("part = %s, want %s", got, child)
	}
}

func TestInjectPRNumbers_WorktreeMovedOnToTheNextBranch_Sessions_AC569302(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(zerolog.Nop())
	repoDir := injectTestBranch(t, "part-1", "feat: [#42] add part")
	gitOutput(t, repoDir, "checkout", "-b", "part-2")
	gitOutput(t, repoDir, "commit", "--allow-empty", "-m", "feat: add the next part")
	head := gitOutput(t, repoDir, "rev-parse", "HEAD")

	if err := mgr.InjectPRNumbers(ctx, repoDir, "part-1", 42, "refs/remotes/origin/main"); err != nil {
		t.Fatalf("part-1 is on origin with its tags, so nothing is wrong: %v", err)
	}
	if got := gitOutput(t, repoDir, "rev-parse", "HEAD"); got != head {
		t.Errorf("part-2 changed: %s, want %s", got, head)
	}

	gitOutput(t, repoDir, "branch", "-f", "part-1", "part-2")
	if err := mgr.InjectPRNumbers(ctx, repoDir, "part-1", 42, "refs/remotes/origin/main"); err == nil {
		t.Error("part-1 has a commit that is not on origin, want an error")
	}
}

func TestHasDiffAgainstBase_WorktreeMovedOnToAnotherBranch_Sessions_AC569302(t *testing.T) {
	repoDir := injectTestBranch(t, "part-1")
	if err := os.WriteFile(filepath.Join(repoDir, "part.txt"), []byte("part\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, repoDir, "add", "part.txt")
	gitOutput(t, repoDir, "commit", "-m", "feat: [#42] add part")
	gitOutput(t, repoDir, "checkout", "-b", "empty", "origin/main")

	mgr := NewManager(zerolog.Nop())
	if hasDiff, err := mgr.HasDiffAgainstBase(context.Background(), repoDir, "part-1", "refs/remotes/origin/main"); err != nil || !hasDiff {
		t.Errorf("part-1 = %v, %v, want a diff", hasDiff, err)
	}
	if hasDiff, err := mgr.HasDiffAgainstBase(context.Background(), repoDir, "", "refs/remotes/origin/main"); err != nil || hasDiff {
		t.Errorf("HEAD = %v, %v, want no diff", hasDiff, err)
	}
}
