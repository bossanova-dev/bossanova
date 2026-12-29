package git

import (
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestTrialConflicts_Sessions_AC559602(t *testing.T) {
	repo := initTestRepo(t)
	lines := strings.Split(strings.Repeat("line\n", 20), "\n")
	edit := func(at int, text string) string {
		changed := slices.Clone(lines)
		changed[at] = text
		return strings.Join(changed, "\n")
	}
	commitFile(t, repo, "cart.ts", strings.Join(lines, "\n"))
	mustGit(t, repo, "push", "-q", "origin", "main")
	head := func(branch, file, text string) string {
		mustGit(t, repo, "checkout", "-q", "-b", branch, "origin/main")
		commitFile(t, repo, file, text)
		return mustGit(t, repo, "rev-parse", "HEAD")
	}
	coupon := head("coupon", "cart.ts", edit(3, "one coupon"))
	delivery := head("delivery", "cart.ts", edit(3, "free delivery"))
	footer := head("footer", "cart.ts", edit(15, "footer"))
	other := head("other", "other.ts", "x\n")
	m := NewManager(zerolog.Nop())

	got, err := m.TrialConflicts(t.Context(), repo, "main", []string{coupon, delivery, footer, other})
	if err != nil {
		t.Fatal(err)
	}
	// The same file is no conflict by itself: only the same lines are.
	if want := [][2]string{{coupon, delivery}}; !slices.Equal(got, want) {
		t.Fatalf("conflicts = %v; want %v", got, want)
	}
	if status := mustGit(t, repo, "status", "--porcelain"); status != "" {
		t.Errorf("the trial changed the checkout: %s", status)
	}

	mustGit(t, repo, "checkout", "-q", "main")
	commitFile(t, repo, "main.txt", "main\n")
	mustGit(t, repo, "push", "-q", "origin", "main")
	mustGit(t, repo, "checkout", "-q", "footer")
	mustGit(t, repo, "rebase", "-q", "origin/main")
	moved := mustGit(t, repo, "rev-parse", "HEAD")
	if !m.IsSameChange(t.Context(), repo, "main", footer, moved) {
		t.Error("a rebased change reads as another one")
	}
	if m.IsSameChange(t.Context(), repo, "main", footer, coupon) {
		t.Error("two changes read as one")
	}
}
