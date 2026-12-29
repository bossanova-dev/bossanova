// Package mergeorder decides in which order a repository's finished pull
// requests should merge, so that as few of them as possible have to be rebased.
package mergeorder

import (
	"cmp"
	"slices"
)

// Kind says why the pull requests of a Group are together.
type Kind int

const (
	// Independent pull requests conflict with nothing else that is ready.
	Independent Kind = iota
	// Stack is one stack that conflicts with nothing else that is ready.
	Stack
	// Overlapping pull requests conflict with each other.
	Overlapping
)

// PR is a pull request that is ready to merge.
type PR struct {
	Number int
	// Needs is the ready pull request this one is stacked on, or 0.
	Needs int
}

// Item is a PR at its place in the order.
type Item struct {
	PR
	// RebaseAfter are the ones earlier in the order it conflicts with.
	RebaseAfter []int
}

// Group is a run of the order. Nothing in one group affects another.
type Group struct {
	Kind  Kind
	Items []Item
}

// maxSteps bounds the search for the best order of one overlapping group. It
// is exact far beyond the number of pull requests anyone keeps ready at once,
// and takes the best order found so far after that.
const maxSteps = 200_000

// unit is what merges as a whole: one PR, or a stack from its bottom up.
type unit struct {
	prs       []PR
	conflicts map[int]bool // by index into the units
}

// Plan orders prs. conflicts lists the pairs of numbers that cannot both merge
// as they are. Of the pull requests that conflict with each other, the largest
// set that does not merges first, because every other one is rebased whatever
// the order; a stack counts for as many rebases as it has parts.
func Plan(prs []PR, conflicts [][2]int) []Group {
	units := unitsOf(prs)
	conflicting := markConflicts(units, conflicts)
	independent := Group{Kind: Independent}
	var stacks, overlapping []Group
	seen := make([]bool, len(units))
	for i, u := range units {
		switch {
		case seen[i]:
		case len(u.conflicts) > 0:
			overlapping = append(overlapping, overlap(units, bestOrder(units, component(units, i, seen)), conflicting))
		case len(u.prs) > 1:
			g := Group{Kind: Stack}
			for _, pr := range u.prs {
				g.Items = append(g.Items, Item{PR: pr})
			}
			stacks = append(stacks, g)
		default:
			independent.Items = append(independent.Items, Item{PR: u.prs[0]})
		}
	}
	var groups []Group
	if len(independent.Items) > 0 {
		groups = append(groups, independent)
	}
	return slices.Concat(groups, stacks, overlapping)
}

// markConflicts notes on each unit which others it conflicts with, and returns
// the conflicting numbers of every PR. A conflict within a stack is its own.
func markConflicts(units []unit, conflicts [][2]int) map[int][]int {
	unitAt := make(map[int]int)
	for i, u := range units {
		for _, pr := range u.prs {
			unitAt[pr.Number] = i
		}
	}
	conflicting := make(map[int][]int)
	for _, pair := range conflicts {
		a, okA := unitAt[pair[0]]
		b, okB := unitAt[pair[1]]
		if !okA || !okB || a == b {
			continue
		}
		units[a].conflicts[b], units[b].conflicts[a] = true, true
		conflicting[pair[0]] = append(conflicting[pair[0]], pair[1])
		conflicting[pair[1]] = append(conflicting[pair[1]], pair[0])
	}
	return conflicting
}

// overlap is the group of units that conflict with each other, in order.
func overlap(units []unit, order []int, conflicting map[int][]int) Group {
	g := Group{Kind: Overlapping}
	var before []int
	for _, at := range order {
		for _, pr := range units[at].prs {
			item := Item{PR: pr}
			for _, n := range before {
				if slices.Contains(conflicting[pr.Number], n) {
					item.RebaseAfter = append(item.RebaseAfter, n)
				}
			}
			g.Items = append(g.Items, item)
		}
		for _, pr := range units[at].prs {
			before = append(before, pr.Number)
		}
	}
	return g
}

// unitsOf puts each stack together, a part always after the one it needs, and
// orders the units by their lowest part, oldest first. A PR whose Needs is not
// among prs is left out: it cannot merge yet.
func unitsOf(prs []PR) []unit {
	sorted := slices.SortedFunc(slices.Values(prs), func(a, b PR) int { return cmp.Compare(a.Number, b.Number) })
	above := make(map[int][]PR)
	for _, pr := range sorted {
		above[pr.Needs] = append(above[pr.Needs], pr)
	}
	units := make([]unit, len(above[0]))
	for i, bottom := range above[0] {
		units[i].conflicts = make(map[int]bool)
		var climb func(pr PR)
		climb = func(pr PR) {
			units[i].prs = append(units[i].prs, pr)
			for _, next := range above[pr.Number] {
				climb(next)
			}
		}
		climb(bottom)
	}
	return units
}

// component marks and returns every unit that conflicts with unit i, directly
// or through others.
func component(units []unit, i int, seen []bool) []int {
	seen[i] = true
	found := []int{i}
	for at := 0; at < len(found); at++ {
		for next := range units[found[at]].conflicts {
			if !seen[next] {
				seen[next] = true
				found = append(found, next)
			}
		}
	}
	slices.Sort(found)
	return found
}

// bestOrder puts the heaviest set of units that do not conflict with each
// other first.
func bestOrder(units []unit, members []int) []int {
	var best []int
	bestWeight, steps := 0, 0
	weigh := func(set []int) int {
		w := 0
		for _, i := range set {
			w += len(units[i].prs)
		}
		return w
	}
	var search func(chosen, open []int)
	search = func(chosen, open []int) {
		if steps++; steps > maxSteps {
			return
		}
		if w := weigh(chosen); w > bestWeight {
			best, bestWeight = slices.Clone(chosen), w
		}
		if len(open) == 0 || weigh(chosen)+weigh(open) <= bestWeight {
			return
		}
		// Taking the one with the fewest conflicts first finds a good order at
		// once, which lets the bound above cut most of the rest.
		degree := func(i int) int {
			n := 0
			for _, j := range open {
				if units[i].conflicts[j] {
					n++
				}
			}
			return n
		}
		take := slices.MinFunc(open, func(a, b int) int {
			return cmp.Or(cmp.Compare(degree(a), degree(b)), cmp.Compare(a, b))
		})
		rest := slices.DeleteFunc(slices.Clone(open), func(i int) bool { return i == take })
		search(append(slices.Clone(chosen), take), slices.DeleteFunc(slices.Clone(rest), func(i int) bool { return units[take].conflicts[i] }))
		search(chosen, rest)
	}
	search(nil, members)
	slices.Sort(best)
	for _, i := range members {
		if !slices.Contains(best, i) {
			best = append(best, i)
		}
	}
	return best
}
