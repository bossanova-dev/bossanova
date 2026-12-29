package mergerule

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// world is one computer with two repositories and a clock of its own.
type world struct {
	now     time.Time
	reports map[string]domain.MergeRulesReport
	rows    map[string]domain.MergeRuleAnswers
	reads   int
	over    bool
	prompts []string
}

func (w *world) List(context.Context) ([]*models.Repo, error) {
	return []*models.Repo{{ID: "storefront"}, {ID: "payments"}}, nil
}
func (w *world) Read(_ context.Context, repo *models.Repo, _ []string, _ []domain.PRReply) (domain.MergeRulesReport, error) {
	w.reads++
	return w.reports[repo.ID], nil
}
func (w *world) AddCommand(found domain.MergeRuleSuggestion, day string) (string, error) {
	return "add " + found.Path + " " + day, nil
}
func (w *world) RemoveCommand(rule domain.MergeRule) (string, error) { return "remove " + rule.ID, nil }
func (w *world) ResumeCommand(rule domain.MergeRule, day string) (string, error) {
	return "resume " + rule.ID + " " + day, nil
}
func (w *world) AlwaysAskCommand(paths []string) (string, error) {
	return "always " + strings.Join(paths, " "), nil
}

type repos struct{ *world }

func (repos) Get(_ context.Context, id string) (*models.Repo, error) {
	return &models.Repo{ID: id}, nil
}

type store struct{ *world }

func (s store) Get(_ context.Context, repoID string) (domain.MergeRuleAnswers, error) {
	row := s.rows[repoID]
	row.RepoID, row.Dismissed = repoID, slices.Clone(row.Dismissed)
	return row, nil
}
func (s store) Upsert(_ context.Context, row domain.MergeRuleAnswers) error {
	s.rows[row.RepoID] = row
	return nil
}
func (s store) GetLastSuggestion(context.Context) (last time.Time, _ error) {
	for _, row := range s.rows {
		if row.SuggestedAt.After(last) {
			last = row.SuggestedAt
		}
	}
	return last, nil
}
func (s store) ListReplies(context.Context, string) ([]domain.PRReply, error) { return nil, nil }

func newWorld() (*world, *Keeper) {
	suggest := func(name, path string) domain.MergeRulesReport {
		return domain.MergeRulesReport{Suggestion: &domain.MergeRuleSuggestion{Name: name, Level: "high", Path: path, Merged: []domain.MergedPR{{Number: 12}, {Number: 9}}}}
	}
	w := &world{
		now:     time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC),
		reports: map[string]domain.MergeRulesReport{"storefront": suggest("Docs changes", "docs/**"), "payments": suggest("Changes in web", "web/**")},
		rows:    map[string]domain.MergeRuleAnswers{},
	}
	return w, New(Config{
		Repos: repos{w}, Rules: w, Store: store{w},
		IsOver: func(context.Context, string) (bool, error) { return w.over, nil },
		Start: func(_ context.Context, repo *models.Repo, title, prompt string) (string, error) {
			w.prompts = append(w.prompts, repo.ID+": "+title+"\n"+prompt)
			return "session-1", nil
		},
		Now: func() time.Time { return w.now }, Logger: zerolog.Nop(),
	})
}

func suggested(k *Keeper, repoID string) string {
	view, _ := k.View(repoID)
	if view.Suggestion == nil {
		return ""
	}
	return view.Suggestion.Path
}

func TestSuggestsAtMostOneRuleAWeek_Sessions_AC562403(t *testing.T) {
	w, k := newWorld()
	k.look(t.Context())
	if got := suggested(k, "storefront") + suggested(k, "payments"); got != "docs/**" {
		t.Fatalf("first week suggests %q, want only docs/**", got)
	}
	// It stays until it is answered, and the next one comes a week later.
	w.now = w.now.Add(suggestEvery)
	k.look(t.Context())
	if a, b := suggested(k, "storefront"), suggested(k, "payments"); a != "docs/**" || b != "web/**" {
		t.Errorf("second week suggests %q and %q", a, b)
	}
}

func TestDismissedSuggestionStaysAway_Sessions_AC562407(t *testing.T) {
	w, k := newWorld()
	k.look(t.Context())
	if err := k.Change(t.Context(), "storefront", Change{Kind: Dismiss, ID: "docs/**"}); err != nil {
		t.Fatal(err)
	}
	w.now = w.now.Add(suggestEvery)
	k.look(t.Context())
	if got := suggested(k, "storefront"); got != "" || len(w.prompts) != 0 {
		t.Errorf("suggests %q after it was dismissed, started %v", got, w.prompts)
	}
}

func TestAcceptedSuggestionOpensOnePullRequest_Sessions_AC562406(t *testing.T) {
	w, k := newWorld()
	k.look(t.Context())
	accept := Change{Kind: Accept, ID: "docs/**"}
	if err := k.Change(t.Context(), "storefront", accept); err != nil {
		t.Fatal(err)
	}
	if len(w.prompts) != 1 || !strings.Contains(w.prompts[0], "storefront: Merge docs changes without asking") ||
		!strings.Contains(w.prompts[0], "\nadd docs/** 2026-12-30\n") || !strings.Contains(w.prompts[0], "(#12, #9)") {
		t.Fatalf("prompts = %q", w.prompts)
	}
	if view, _ := k.View("storefront"); view.Suggestion != nil || view.ChangeSessionID != "session-1" {
		t.Errorf("view after accepting = %+v", view)
	}
	if err := k.Change(t.Context(), "storefront", accept); !errors.Is(err, ErrChanging) {
		t.Errorf("accepting twice = %v, want %v", err, ErrChanging)
	}
	// Once it is merged the rules are read again at once.
	reads := w.reads
	w.over = true
	k.look(t.Context())
	if view, _ := k.View("storefront"); w.reads != reads+1 || view.ChangeSessionID != "" || view.Suggestion != nil {
		t.Errorf("after the merge: %d new reads, view %+v", w.reads-reads, view)
	}
}

func TestChangesARule_Sessions_AC562408(t *testing.T) {
	rule := domain.MergeRule{ID: "a1", Name: "Docs changes", Paths: []string{"docs/**"}}
	for want, change := range map[string]Change{
		"\nremove a1\n":                       {Kind: Remove, ID: "a1"},
		"\nresume a1 2026-12-30\n":            {Kind: Resume, ID: "a1"},
		"\nalways billing/** migrations/**\n": {Kind: AlwaysAsk, Paths: []string{"billing/**", "migrations/**"}},
	} {
		w, k := newWorld()
		w.reports["storefront"] = domain.MergeRulesReport{Rules: []domain.MergeRule{rule}}
		k.look(t.Context())
		if err := k.Change(t.Context(), "storefront", change); err != nil {
			t.Fatal(err)
		}
		if len(w.prompts) != 1 || !strings.Contains(w.prompts[0], want) {
			t.Errorf("prompts = %q, want one with %q", w.prompts, want)
		}
		// A rule someone took out is not suggested again.
		if got := slices.Contains(w.rows["storefront"].Dismissed, "docs/**"); got != (change.Kind == Remove) {
			t.Errorf("%q dismisses the path: %v", want, got)
		}
	}
	_, k := newWorld()
	k.look(t.Context())
	if err := k.Change(t.Context(), "storefront", Change{Kind: Remove, ID: "gone"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing a rule that is gone = %v", err)
	}
	if err := k.Change(t.Context(), "storefront", Change{Kind: AlwaysAsk, Paths: []string{"a\nrm -rf"}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a path of two lines = %v", err)
	}
}
