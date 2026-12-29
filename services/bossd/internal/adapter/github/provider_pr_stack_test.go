package github

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/rs/zerolog"
)

// stackGH answers as GitHub did for a real three-part stack (#1 to #3 on main)
// with one ordinary PR, #5, based on #1's branch.
type stackGH struct {
	openBelow   bool
	head        string // every PR's live head
	put         string // body of the merge-async PUT
	putErr      error
	polls       []string
	retargetErr error
	writes      []string
}

func (g *stackGH) run(_ context.Context, args ...string) (string, error) {
	path := args[1]
	if path == "-X" {
		path = args[2] + " " + args[3]
	}
	switch {
	case strings.HasPrefix(path, "PUT ") && strings.HasSuffix(path, "/merge"):
		return "", &ghError{args: args, stderr: "gh: Merging stacked PRs via this endpoint is not supported. Use the asynchronous merge endpoint instead. (HTTP 403)", err: errors.New("exit status 1")}
	case strings.HasPrefix(path, "repos/o/r/stacks?"):
		first := "closed"
		if g.openBelow {
			first = "open"
		}
		return fmt.Sprintf(`[{"number":6,"pull_requests":[{"number":1,"state":%q},{"number":2,"state":"open"},{"number":3,"state":"open"}]}]`, first), nil
	case strings.HasPrefix(path, "PUT "):
		g.writes = append(g.writes, strings.Join(args[2:], " "))
		return g.put, g.putErr
	case strings.Contains(path, "/merge-async/"):
		next := g.polls[0]
		g.polls = g.polls[1:]
		return next, nil
	case strings.HasPrefix(path, "repos/o/r/pulls?"):
		return `[{"number":5}]`, nil
	case strings.HasPrefix(path, "PATCH "):
		g.writes = append(g.writes, strings.Join(args[2:], " "))
		return "{}", g.retargetErr
	case strings.HasPrefix(path, "DELETE "):
		g.writes = append(g.writes, path)
		return "", nil
	default:
		return `{"head":{"ref":"b","sha":"` + g.head + `","repo":{"full_name":"o/r"}},"base":{"ref":"main","repo":{"full_name":"o/r"}}}`, nil
	}
}

func (g *stackGH) merge(pin string) error {
	p := New(zerolog.Nop(), WithRunGH(g.run), WithSleepFunc(func(time.Duration) {}))
	return p.MergePR(context.Background(), "o/r", 2, vcs.MergePROpts{Strategy: "rebase", ExpectedHeadSHA: pin})
}

const (
	pendingMerge = `{"status":"pending","details":{"message":"Merge request enqueued.","uuid":"u-1"}}`
	mergedMerge  = `{"status":"merged","details":{"message":"Pull request was merged.","sha":"abc"}}`
)

// The bottom open PR of a stack merges in the background at its pinned head,
// and the PR still based on its branch moves to main before the branch goes.
func TestMergePR_Stacked_Sessions_AC558901(t *testing.T) {
	g := &stackGH{put: pendingMerge, polls: []string{pendingMerge, mergedMerge}}
	if err := g.merge(testPin); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"PUT repos/o/r/pulls/2/merge-async -H " + stackAPIVersion + " -f merge_method=rebase -f merge_action=direct_merge -f sha=" + testPin,
		"PATCH repos/o/r/pulls/5 -f base=main",
		"DELETE repos/o/r/git/refs/heads/b",
	}
	if !slices.Equal(g.writes, want) {
		t.Fatalf("writes = %q\nwant %q", g.writes, want)
	}
}

// GitHub would merge an open PR below along with this one, unchecked.
func TestMergePR_StackedAboveOpenPRIsRefused_Sessions_AC558902(t *testing.T) {
	g := &stackGH{openBelow: true, put: mergedMerge}
	err := g.merge(testPin)
	below, ok := errors.AsType[*vcs.StackedBelowError](err)
	if !ok || !slices.Equal(below.Below, []int{1}) {
		t.Fatalf("err = %v; want stacked on #1", err)
	}
	if len(g.writes) != 0 {
		t.Fatalf("wrote %q; want nothing", g.writes)
	}
}

// Named at the commit it was checked at, an open PR below merges along, and
// both branches go. Moved since, it stops the merge.
func TestMergePR_TogetherWithTheOneBelow_Sessions_AC559603(t *testing.T) {
	merge := func(g *stackGH, below string) error {
		p := New(zerolog.Nop(), WithRunGH(g.run), WithSleepFunc(func(time.Duration) {}))
		return p.MergePR(context.Background(), "o/r", 2, vcs.MergePROpts{Strategy: "rebase", ExpectedHeadSHA: testPin, Below: []vcs.PinnedPR{{Number: 1, ExpectedHeadSHA: below}}})
	}
	g := &stackGH{openBelow: true, put: mergedMerge, head: testPin}
	if err := merge(g, testPin); err != nil {
		t.Fatal(err)
	}
	var deleted int
	for _, w := range g.writes {
		if strings.HasPrefix(w, "DELETE ") {
			deleted++
		}
	}
	if !strings.Contains(g.writes[0], "pulls/2/merge-async") || deleted != 2 {
		t.Fatalf("writes = %q; want one merge of #2 and both branches deleted", g.writes)
	}
	g = &stackGH{openBelow: true, put: mergedMerge, head: testPin}
	if err := merge(g, strings.Repeat("f", 40)); !errors.Is(err, vcs.ErrHeadMismatch) || len(g.writes) != 0 {
		t.Fatalf("err = %v, writes = %q; want a head mismatch and nothing written", err, g.writes)
	}
}

func TestMergePR_StackedFailures(t *testing.T) {
	badRequest := func(body string) error {
		return &ghError{stdout: body, stderr: "gh: HTTP 400", err: errors.New("exit status 1")}
	}
	other := strings.Repeat("f", 40)
	for name, tc := range map[string]struct {
		gh       stackGH
		want     string
		mismatch bool
	}{
		"head moved before the request": {
			gh:       stackGH{putErr: badRequest(`{"status":"failed","details":{"message":"Pull request head branch was modified."}}`)},
			mismatch: true,
		},
		"another head's merge is pending": {
			gh:       stackGH{putErr: badRequest(`{"status":"pending","details":{"uuid":"u-2","expected_head_sha":"` + other + `"}}`)},
			mismatch: true,
		},
		"fails in the background": {
			gh:   stackGH{put: pendingMerge, polls: []string{`{"status":"failed","details":{"message":"Stack needs to be rebased"}}`}},
			want: "Stack needs to be rebased",
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.gh.merge(testPin)
			if err == nil || errors.Is(err, vcs.ErrHeadMismatch) != tc.mismatch || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v", err)
			}
			if slices.ContainsFunc(tc.gh.writes, func(w string) bool { return strings.HasPrefix(w, "DELETE") }) {
				t.Fatalf("deleted a branch that did not merge: %q", tc.gh.writes)
			}
		})
	}
}

// GitHub closes a PR whose base branch is deleted, so the branch stays when
// the PR on it could not be moved.
func TestMergePR_KeepsBranchAnotherPRNeeds_Sessions_AC558903(t *testing.T) {
	g := &stackGH{put: mergedMerge, retargetErr: errors.New("gh: HTTP 500")}
	if err := g.merge(""); err != nil {
		t.Fatal(err)
	}
	if last := g.writes[len(g.writes)-1]; !strings.HasPrefix(last, "PATCH") {
		t.Fatalf("writes = %q; want no delete", g.writes)
	}
}

// linkGH serves stacks by the pull requests they hold, bottom first, and
// records the writes.
type linkGH struct {
	stacks map[int][]int
	writes []string
}

func (g *linkGH) run(_ context.Context, args ...string) (string, error) {
	if pr, ok := strings.CutPrefix(args[1], "repos/o/r/stacks?pull_request="); ok {
		for number, prs := range g.stacks {
			if slices.ContainsFunc(prs, func(n int) bool { return fmt.Sprint(n) == pr }) {
				var parts []string
				for _, n := range prs {
					parts = append(parts, fmt.Sprintf(`{"number":%d,"state":"open"}`, n))
				}
				return fmt.Sprintf(`[{"number":%d,"pull_requests":[%s]}]`, number, strings.Join(parts, ",")), nil
			}
		}
		return "[]", nil
	}
	write := strings.TrimPrefix(strings.Join(args[2:], " "), "POST ")
	write = strings.ReplaceAll(strings.ReplaceAll(write, " -H "+stackAPIVersion, ""), " -F pull_requests[]=", " ")
	g.writes = append(g.writes, strings.TrimPrefix(write, "repos/o/r/"))
	return "{}", nil
}

func (g *linkGH) provider() *Provider { return New(zerolog.Nop(), WithRunGH(g.run)) }

// GitHub keeps one line per stack and refuses to change the base of a PR in
// one, so taking a PR out dissolves it and links both halves again.
func TestStackLinks(t *testing.T) {
	join := func(below, pr int) func(*Provider) error {
		return func(p *Provider) error { return p.JoinStack(context.Background(), "o/r", below, pr) }
	}
	for name, tc := range map[string]struct {
		stacks map[int][]int
		do     func(*Provider) error
		want   []string
	}{
		"two PRs make a stack":              {nil, join(1, 2), []string{"stacks 1 2"}},
		"a third goes on top":               {map[int][]int{9: {1, 2}}, join(2, 3), []string{"stacks/9/add 3"}},
		"one that carries others":           {map[int][]int{9: {2, 3}}, join(1, 2), []string{"stacks/9/unstack", "stacks 1 2 3"}},
		"already linked":                    {map[int][]int{9: {1, 2}}, join(1, 2), nil},
		"another PR already continues it":   {map[int][]int{9: {1, 2}}, join(1, 3), nil},
		"moved out of the middle to a base": {map[int][]int{9: {1, 2, 3, 4}}, func(p *Provider) error { return p.SetPRBase(context.Background(), "o/r", 3, "main") }, []string{"stacks/9/unstack", "PATCH repos/o/r/pulls/3 -f base=main", "stacks 1 2", "stacks 3 4"}},
	} {
		t.Run(name, func(t *testing.T) {
			g := &linkGH{stacks: tc.stacks}
			if err := tc.do(g.provider()); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(g.writes, tc.want) {
				t.Fatalf("writes = %q\nwant %q", g.writes, tc.want)
			}
		})
	}
}

func TestJoinStackUnsupported(t *testing.T) {
	p := New(zerolog.Nop(), WithRunGH(func(context.Context, ...string) (string, error) {
		return "", &ghError{stderr: "gh: Not Found (HTTP 404)", err: errors.New("exit status 1")}
	}))
	if err := p.JoinStack(context.Background(), "o/r", 1, 2); !errors.Is(err, vcs.ErrStacksUnsupported) {
		t.Fatalf("err = %v; want ErrStacksUnsupported", err)
	}
}
