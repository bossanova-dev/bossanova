package setupcheck

import (
	"strings"
	"testing"
)

func TestFirstRunQuestions(t *testing.T) {
	want := map[string]bool{"repo-trusted": true, "tracker-team": true, "tracker-labels": true}
	for _, c := range Definitions() {
		if c.IsAnswerRequired != want[c.ID] {
			t.Errorf("%s requires answer = %v", c.ID, c.IsAnswerRequired)
		}
	}
	facts := Facts{RepoRegistered: true, RepoID: "repo", Repo: RepoFacts{Tracker: "linear", TrackerReadiness: "needs-team"}}
	for _, r := range Evaluate(facts) {
		if !r.IsAnswerRequired || r.Recommendation == "" {
			continue
		}
		s := strings.TrimSpace(r.Recommendation)
		if strings.Count(s, ".")+strings.Count(s, "?")+strings.Count(s, "!") != 1 || !strings.ContainsAny(s[len(s)-1:], ".?!") {
			t.Errorf("%s question must explain one sentence: %q", r.ID, s)
		}
	}
}
