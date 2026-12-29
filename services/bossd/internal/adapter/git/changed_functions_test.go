package git

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"

	"github.com/recurser/bossd/internal/samecode"
)

// Two pieces of work share a function when both change its lines, saved in a
// commit or not. Touching the same file elsewhere, or adding to it, is nothing.
func TestOwnWork_Sessions_AC559902(t *testing.T) {
	repo := initTestRepo(t)
	const (
		total   = "export function cartTotal(items) {\n  let t = 0\n  return t\n}\n"
		footer  = "\nexport function footer() {\n  return 1\n}\n"
		coupons = "export function cartTotal(items) {\n  let t = 0\n  return t - 5\n}\n"
		gift    = "// Gift cards.\n\nexport function cartTotal(items) {\n  let t = 9\n  return t\n}\n"
	)
	commitFile(t, repo, "cart.ts", total+footer)
	mustGit(t, repo, "push", "-q", "origin", "main")
	m := NewManager(zerolog.Nop())
	changed := func(branch string) []samecode.Function {
		t.Helper()
		got, err := m.OwnWork(t.Context(), repo, branch, "main")
		if err != nil {
			t.Fatal(err)
		}
		mustGit(t, repo, "checkout", "-q", "-f", "main")
		return got.Functions
	}
	mustGit(t, repo, "checkout", "-q", "-b", "coupons")
	commitFile(t, repo, "cart.ts", coupons+footer)
	couponWork := changed("coupons")
	if err := os.WriteFile(filepath.Join(repo, "cart.ts"), []byte(gift+footer), 0o600); err != nil {
		t.Fatal(err)
	}
	giftWork := changed("main")
	mustGit(t, repo, "checkout", "-q", "-b", "other")
	commitFile(t, repo, "cart.ts", total+"\nexport function shipping() {\n  return 2\n}\n"+footer)
	otherWork := changed("other")

	if f, ok := samecode.Shared(couponWork, giftWork); !ok || f.Name != "cartTotal" || f.File != "cart.ts" {
		t.Errorf("shared = %+v, %v; want cartTotal in cart.ts (%v, %v)", f, ok, couponWork, giftWork)
	}
	if len(otherWork) != 0 {
		t.Errorf("adding a function changes %v; want none", otherWork)
	}
}
