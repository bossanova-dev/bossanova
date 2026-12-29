package mergeorder

import (
	"context"
	"slices"
	"sync"
	"time"
)

const (
	// pollEvery is how often a run looks again at a pull request it waits for.
	pollEvery = 20 * time.Second
	// stuckFor is how long one may need a person, or be refused, before the run
	// goes on without it. A merge ahead of it shows as a conflict for a few
	// minutes before its repair starts, and must not count as stuck.
	stuckFor = 10 * time.Minute
	// waitFor is how long a run waits for one to be rebased and checked again.
	waitFor = 3 * time.Hour
)

// State is where a run is with one pull request.
type State int

const (
	Planned State = iota
	Waiting
	Merging
	Merged
	Skipped
)

// Skip says why a run left a pull request out.
type Skip int

const (
	NotSkipped Skip = iota
	SkipFailed
	SkipNeedsPerson
	SkipNeedsSkipped
	SkipClosed
	SkipTimedOut
	SkipRefused
	SkipStopped
)

// Look is what a pull request looks like now.
type Look struct {
	// Head is the commit that can merge now, or empty while it cannot.
	Head     string
	IsMerged bool
	// Skip says what keeps it from merging, or NotSkipped while it is only
	// being worked on. SkipClosed is final; anything else may still pass.
	Skip Skip
}

// Pin is a pull request at the commit to merge.
type Pin struct {
	Number int
	Head   string
}

// Repo is what a run reads and merges.
type Repo interface {
	// Look reads a pull request. asked is the commit the person was shown; a
	// later one that is another change is theirs to look at first.
	Look(ctx context.Context, number int, asked string) Look
	// Merge merges a single pull request, or parts of one stack in one go. When
	// a part above the bottom is refused, the ones below it merge without it.
	// It returns how many merged, and why the next one did not.
	Merge(ctx context.Context, parts []Pin) (int, error)
}

// Progress is a run's state for one pull request.
type Progress struct {
	State State
	Skip  Skip
}

// Run merges the pull requests of an order. One that cannot merge is skipped
// with everything stacked on it, and the rest go on.
type Run struct {
	repo   Repo
	groups []Group
	asked  map[int]string
	stop   chan struct{}
	halt   sync.Once

	mu       sync.Mutex
	progress map[int]Progress
}

// lane is a run of items that merge one after the other. Lanes do not wait for
// each other.
type lane struct {
	items []Item
	// apart is set once GitHub would not merge its parts together.
	apart bool
	// since is when the item at the front came up, and stuckAt when it was
	// first found stuck, or zero.
	front          int
	since, stuckAt time.Time
}

// New prepares a run over groups. asked holds the commit of each pull
// request the person was shown.
func New(repo Repo, groups []Group, asked map[int]string) *Run {
	return &Run{repo: repo, groups: groups, asked: asked, stop: make(chan struct{}), progress: make(map[int]Progress)}
}

// Stop ends the run after the merge it is making.
func (r *Run) Stop() { r.halt.Do(func() { close(r.stop) }) }

// Groups returns the order the run works through.
func (r *Run) Groups() []Group { return r.groups }

// Progress returns where the run is with a pull request.
func (r *Run) Progress(number int) Progress {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.progress[number]
}

func (r *Run) set(number int, state State, skip Skip) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.progress[number] = Progress{State: state, Skip: skip}
}

// Do works through the order until every pull request is merged or skipped.
func (r *Run) Do(ctx context.Context) {
	var lanes []*lane
	for _, g := range r.groups {
		if g.Kind != Independent {
			lanes = append(lanes, &lane{items: g.Items})
			continue
		}
		for _, item := range g.Items {
			lanes = append(lanes, &lane{items: []Item{item}})
		}
	}
	for {
		moved := false
		for _, l := range lanes {
			if r.isStopped(ctx) {
				r.skipRest(lanes)
				return
			}
			moved = r.advance(ctx, l) || moved
		}
		lanes = slices.DeleteFunc(lanes, func(l *lane) bool { return len(l.items) == 0 })
		if len(lanes) == 0 {
			return
		}
		if moved {
			continue
		}
		select {
		case <-ctx.Done():
		case <-r.stop:
		case <-time.After(pollEvery):
		}
	}
}

func (r *Run) isStopped(ctx context.Context) bool {
	select {
	case <-r.stop:
		return true
	default:
		return ctx.Err() != nil
	}
}

func (r *Run) skipRest(lanes []*lane) {
	for _, l := range lanes {
		for _, item := range l.items {
			r.set(item.Number, Skipped, SkipStopped)
		}
	}
}

// advance deals with the front of l and reports whether it is done with it.
func (r *Run) advance(ctx context.Context, l *lane) bool {
	if len(l.items) == 0 {
		return false
	}
	item := l.items[0]
	if l.front != item.Number {
		l.front, l.since, l.stuckAt = item.Number, time.Now(), time.Time{}
	}
	skip := func(why Skip) bool {
		r.set(item.Number, Skipped, why)
		l.items = l.items[1:]
		return true
	}
	if item.Needs != 0 && r.Progress(item.Needs).State == Skipped {
		return skip(SkipNeedsSkipped)
	}
	look := r.repo.Look(ctx, item.Number, r.asked[item.Number])
	switch {
	case look.IsMerged:
		r.set(item.Number, Merged, NotSkipped)
		l.items = l.items[1:]
		return true
	case look.Skip == SkipClosed:
		return skip(SkipClosed)
	case look.Head != "":
		parts := r.line(ctx, l, look.Head)
		for _, part := range parts {
			r.set(part.Number, Merging, NotSkipped)
		}
		merged, _ := r.repo.Merge(ctx, parts)
		for i, part := range parts {
			if i < merged {
				r.set(part.Number, Merged, NotSkipped)
			} else {
				r.set(part.Number, Planned, NotSkipped)
			}
		}
		if l.items = l.items[merged:]; merged > 0 {
			return true
		}
		if len(parts) > 1 {
			l.apart = true
			r.set(item.Number, Waiting, NotSkipped)
			return true
		}
		look.Skip = SkipRefused
	}
	r.set(item.Number, Waiting, NotSkipped)
	if look.Skip == NotSkipped {
		l.stuckAt = time.Time{}
	} else if l.stuckAt.IsZero() {
		l.stuckAt = time.Now()
	}
	switch {
	case !l.stuckAt.IsZero() && time.Since(l.stuckAt) >= stuckFor:
		return skip(look.Skip)
	case time.Since(l.since) >= waitFor:
		return skip(SkipTimedOut)
	}
	return false
}

// line returns the front of l, at head, and the parts directly on it that can
// merge now too.
func (r *Run) line(ctx context.Context, l *lane, head string) []Pin {
	parts := []Pin{{Number: l.items[0].Number, Head: head}}
	for _, item := range l.items[1:] {
		if l.apart || item.Needs != parts[len(parts)-1].Number || len(item.RebaseAfter) > 0 {
			break
		}
		look := r.repo.Look(ctx, item.Number, r.asked[item.Number])
		if look.Head == "" {
			break
		}
		parts = append(parts, Pin{Number: item.Number, Head: look.Head})
	}
	return parts
}
