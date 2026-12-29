package mergeorder

import (
	"fmt"
	"strings"
	"testing"
)

func show(groups []Group) string {
	names := map[Kind]string{Independent: "free", Stack: "stack", Overlapping: "overlap"}
	var out []string
	for _, g := range groups {
		s := names[g.Kind] + ":"
		for _, item := range g.Items {
			s += fmt.Sprint(" ", item.Number)
			if item.Needs != 0 {
				s += fmt.Sprint("^", item.Needs)
			}
			if len(item.RebaseAfter) > 0 {
				s += fmt.Sprint(item.RebaseAfter)
			}
		}
		out = append(out, s)
	}
	return strings.Join(out, " | ")
}

func TestPlan_Sessions_AC559601(t *testing.T) {
	prs := func(numbers ...int) (out []PR) {
		for _, n := range numbers {
			out = append(out, PR{Number: n})
		}
		return out
	}
	for name, tc := range map[string]struct {
		prs       []PR
		conflicts [][2]int
		want      string
	}{
		"the approved example": {
			prs:       append(prs(674, 671, 668, 660, 652, 669), PR{Number: 661, Needs: 660}),
			conflicts: [][2]int{{669, 652}},
			want:      "free: 668 671 674 | stack: 660 661^660 | overlap: 652 669[652]",
		},
		// Merging 1 first would rebase the other three.
		"one that conflicts with several goes last": {
			prs:       prs(1, 2, 3, 4),
			conflicts: [][2]int{{1, 2}, {1, 3}, {1, 4}},
			want:      "overlap: 2 3 4 1[2 3 4]",
		},
		"a stack is dearer to rebase than one change": {
			prs:       append(prs(1, 2), PR{Number: 3, Needs: 2}, PR{Number: 4, Needs: 2}),
			conflicts: [][2]int{{1, 3}},
			want:      "overlap: 2 3^2 4^2 1[3]",
		},
		"a part whose lower part is not ready waits": {
			prs:  append(prs(1), PR{Number: 3, Needs: 2}),
			want: "free: 1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := show(Plan(tc.prs, tc.conflicts)); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}
