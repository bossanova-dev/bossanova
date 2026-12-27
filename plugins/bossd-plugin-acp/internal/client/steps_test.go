package client

import "testing"

func TestAStepNamesTheCommandWithoutItsShell(t *testing.T) {
	for in, want := range map[string]string{
		`/usr/bin/bash -lc 'echo $((6*7))'`:              `echo $((6*7))`,
		`/usr/bin/bash -lc "git commit -m 'Add a note'"`: `git commit -m 'Add a note'`,
		`git status`: `git status`,
	} {
		if got := withoutShell(in); got != want {
			t.Errorf("withoutShell(%q) = %q; want %q", in, got, want)
		}
	}
}
