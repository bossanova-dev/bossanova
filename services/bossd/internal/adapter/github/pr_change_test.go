package github

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// fakeAPI answers conditional reads from the body set for each path.
type fakeAPI map[string]string

func (f fakeAPI) run(_ context.Context, args ...string) (string, error) {
	path, _, _ := strings.Cut(args[1], "?")
	body := f[path]
	if strings.Contains(strings.Join(args, " "), `If-None-Match: "`+body+`"`) {
		return "", &ghError{stdout: "HTTP/2.0 304 Not Modified\n\n", err: errors.New("exit status 1")}
	}
	return "HTTP/2.0 200 OK\nETag: \"" + body + "\"\n\n" + body, nil
}

func TestPRChanged_GithubUsage_AC558301(t *testing.T) {
	const pull, runs, statuses = "repos/o/r/pulls/7", "repos/o/r/commits/abc/check-runs", "repos/o/r/commits/abc/status"
	api := fakeAPI{pull: `{"updated_at":1}`, runs: `{"check_runs":[{"name":"a","status":"queued"},{"name":"b","status":"queued"}]}`, statuses: `{"statuses":[]}`}
	p := New(zerolog.Nop(), WithRunGH(api.run))
	for _, step := range []struct {
		name, path, body string
		want             bool
	}{
		{"the first read has nothing to compare with", pull, api[pull], true},
		{"nothing changed", pull, api[pull], false},
		{"a comment", pull, `{"updated_at":2}`, true},
		{"one check passed, one still runs", runs, `{"check_runs":[{"name":"a","status":"completed","conclusion":"success"},{"name":"b","status":"in_progress"}]}`, false},
		{"a check failed", runs, `{"check_runs":[{"name":"a","status":"completed","conclusion":"success"},{"name":"b","status":"completed","conclusion":"failure"}]}`, true},
		{"a commit status", statuses, `{"statuses":[{"context":"ci","state":"success"}]}`, true},
	} {
		api[step.path] = step.body
		got, err := p.PRChanged(context.Background(), "https://github.com/o/r", 7, "abc")
		if err != nil || got != step.want {
			t.Fatalf("%s: changed = %v, %v; want %v", step.name, got, err, step.want)
		}
	}
}
