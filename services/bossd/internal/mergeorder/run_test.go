package mergeorder

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// fakeRepo has every pull request ready until readyAt says otherwise.
type fakeRepo struct {
	merges   []string
	stuck    map[int]Skip
	readyAt  map[int]time.Time
	refused  int // GitHub or a gate refuses this one
	noStacks bool
	onMerge  func(number int)
}

func (f *fakeRepo) Look(_ context.Context, number int, asked string) Look {
	if why := f.stuck[number]; why != NotSkipped {
		return Look{Skip: why}
	}
	if time.Now().Before(f.readyAt[number]) {
		return Look{}
	}
	return Look{Head: asked}
}

func (f *fakeRepo) Merge(_ context.Context, parts []Pin) (int, error) {
	if f.noStacks && len(parts) > 1 {
		return 0, errors.New("no stacks here")
	}
	if at := slices.IndexFunc(parts, func(p Pin) bool { return p.Number == f.refused }); at >= 0 {
		if parts = parts[:at]; at == 0 {
			return 0, errors.New("refused")
		}
	}
	var names string
	for _, p := range parts {
		names += fmt.Sprint("#", p.Number)
	}
	f.merges = append(f.merges, names)
	if f.onMerge != nil {
		f.onMerge(parts[len(parts)-1].Number)
	}
	return len(parts), nil
}

func TestRun_Sessions_AC559604(t *testing.T) {
	order := Plan([]PR{{Number: 1}, {Number: 2}, {Number: 3, Needs: 2}, {Number: 4, Needs: 3}, {Number: 5}, {Number: 6}}, [][2]int{{5, 6}})
	for name, tc := range map[string]struct {
		repo    fakeRepo
		merges  []string
		skipped map[int]Skip
	}{
		"a stack merges in one go": {
			merges: []string{"#1", "#2#3#4", "#5", "#6"},
		},
		"without stacks the parts merge one at a time": {
			repo:   fakeRepo{noStacks: true},
			merges: []string{"#1", "#5", "#2", "#6", "#3", "#4"},
		},
		"a failed one is skipped with what needs it, and the rest go on": {
			repo:    fakeRepo{stuck: map[int]Skip{3: SkipFailed}},
			merges:  []string{"#1", "#2", "#5", "#6"},
			skipped: map[int]Skip{3: SkipFailed, 4: SkipNeedsSkipped},
		},
		"the parts below a refused one still merge together": {
			repo:    fakeRepo{refused: 4},
			merges:  []string{"#1", "#2#3", "#5", "#6"},
			skipped: map[int]Skip{4: SkipRefused},
		},
		"one that never gets ready times out": {
			repo:    fakeRepo{readyAt: map[int]time.Time{5: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)}},
			merges:  []string{"#1", "#2#3#4", "#6"},
			skipped: map[int]Skip{5: SkipTimedOut},
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := New(&tc.repo, order, map[int]string{1: "a", 2: "b", 3: "c", 4: "d", 5: "e", 6: "f"})
				run.Do(t.Context())
				if !slices.Equal(tc.repo.merges, tc.merges) {
					t.Errorf("merged %v; want %v", tc.repo.merges, tc.merges)
				}
				for n := 1; n <= 6; n++ {
					want := Progress{State: Merged}
					if why := tc.skipped[n]; why != NotSkipped {
						want = Progress{State: Skipped, Skip: why}
					}
					if got := run.Progress(n); got != want {
						t.Errorf("#%d = %+v; want %+v", n, got, want)
					}
				}
			})
		})
	}
}

// A conflict the merge ahead caused is waited for, and Stop ends the rest.
func TestRunWaitsForARebaseAndStops_Sessions_AC559605(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &fakeRepo{readyAt: map[int]time.Time{}}
		order := Plan([]PR{{Number: 1}, {Number: 2}, {Number: 3}}, [][2]int{{1, 2}, {1, 3}, {2, 3}})
		run := New(repo, order, map[int]string{1: "a", 2: "b", 3: "c"})
		repo.onMerge = func(n int) {
			if repo.readyAt[n+1] = time.Now().Add(30 * time.Minute); n == 2 {
				run.Stop()
			}
		}
		started := time.Now()
		run.Do(t.Context())
		if want := []string{"#1", "#2"}; !slices.Equal(repo.merges, want) {
			t.Errorf("merged %v; want %v", repo.merges, want)
		}
		// timing-bound: the synctest bubble's own clock, which a loaded host does not move
		if took := time.Since(started); took < 30*time.Minute || took > 31*time.Minute {
			t.Errorf("took %s; want about 30 minutes", took)
		}
		if got := run.Progress(3); got.Skip != SkipStopped {
			t.Errorf("#3 = %+v; want stopped", got)
		}
	})
}
