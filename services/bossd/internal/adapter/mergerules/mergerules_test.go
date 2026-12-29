package mergerules

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

func TestParse(t *testing.T) {
	report, err := parse([]byte(`{"state":"ok","alwaysReview":["billing/**"],
		"rules":[{"rule":{"level":"high","paths":["docs/**"],"name":"Docs changes","since":"2026-12-02"},"merged":14,"paused":{"at":"2026-12-19T08:00:00Z","reverted":1251}}],
		"suggestion":{"name":"Changes in web","rule":{"level":"high","paths":["web/**"],"name":"Changes in web"},"pulls":[{"number":9,"title":"Tidy","url":"https://github.com/acme/storefront/pull/9","at":"2026-12-20T08:00:00Z"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	rule := report.Rules[0]
	if len(rule.ID) != 12 || !strings.HasPrefix(rule.Source, `{"level"`) {
		t.Errorf("rule = %+v", rule)
	}
	rule.ID, rule.Source = "", ""
	paused := time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)
	if want := (domain.MergeRule{Name: "Docs changes", Level: "high", Paths: []string{"docs/**"}, Since: "2026-12-02", Merged: new(14), PausedAt: &paused, RevertedPR: 1251}); !reflect.DeepEqual(rule, want) {
		t.Errorf("rule = %+v, want %+v", rule, want)
	}
	if got := report.Suggestion; got.Path != "web/**" || got.Level != "high" || len(got.Merged) != 1 || got.Merged[0].Number != 9 || report.AlwaysAsk[0] != "billing/**" {
		t.Errorf("report = %+v", report)
	}
}

func TestCommandQuotesWhatTheRepositorySays(t *testing.T) {
	reader := &Reader{Script: "/skills/verify-merge-rules.mjs"}
	command, err := reader.AlwaysAskCommand([]string{"it's; rm -rf ~"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `'--change' '{"alwaysReview":["it'\''s; rm -rf ~"]}'`; !strings.HasSuffix(command, want) {
		t.Errorf("command = %s, want it to end in %s", command, want)
	}
}
