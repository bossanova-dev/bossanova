package ghusage

import (
	"slices"
	"testing"
)

func TestClassifyRead(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		env          ReadEnv
		repo, reason string
	}{
		{"rest implicit", []string{"api", "repos/{owner}/{repo}/pulls"}, ReadEnv{}, "", "installation"},
		{"rest literal", []string{"api", "/repos/o/r/issues?state=open"}, ReadEnv{}, "o/r", "installation"},
		{"get fields", []string{"api", "-XGET", "-f", "per_page=100", "repos/o/r/pulls"}, ReadEnv{}, "o/r", "installation"},
		{"attached fields", []string{"api", "-X=GET", "-fper_page=100", "repos/o/r/pulls"}, ReadEnv{}, "o/r", "installation"},
		{"post fields", []string{"api", "-f", "title=x", "repos/o/r/issues"}, ReadEnv{}, "", "not_read"},
		{"input", []string{"api", "repos/o/r/issues", "--input=-", "-XGET"}, ReadEnv{}, "", "not_read"},
		{"patch", []string{"api", "repos/o/r/issues/1", "-X", "PATCH"}, ReadEnv{}, "", "not_read"},
		{"user", []string{"api", "user"}, ReadEnv{}, "", "not_single_repo"},
		{"search", []string{"api", "search/issues"}, ReadEnv{}, "", "not_single_repo"},
		{"unknown resource", []string{"api", "repos/o/r/collaborators"}, ReadEnv{}, "", "not_single_repo"},
		{"traversal", []string{"api", "repos/o/r/issues/../../hooks"}, ReadEnv{}, "", "not_single_repo"},
		{"pr", []string{"pr", "view", "12"}, ReadEnv{}, "", "installation"},
		{"url", []string{"pr", "view", "https://github.com/o/r/pull/12"}, ReadEnv{}, "o/r", "installation"},
		{"explicit", []string{"pr", "list", "-R", "o/r"}, ReadEnv{}, "o/r", "installation"},
		{"comments before repo", []string{"pr", "view", "-c", "-R", "acme/other"}, ReadEnv{}, "acme/other", "installation"},
		{"comments before URL", []string{"pr", "view", "-c", "https://github.com/acme/other/pull/1"}, ReadEnv{}, "acme/other", "installation"},
		{"all runs before repo", []string{"run", "list", "-a", "-R", "acme/other"}, ReadEnv{}, "acme/other", "installation"},
		{"all runs before URL", []string{"run", "list", "-a", "https://github.com/acme/other/pull/1"}, ReadEnv{}, "", "not_read"},
		{"run attempt value", []string{"run", "view", "-a", "2", "-R", "acme/other"}, ReadEnv{}, "acme/other", "installation"},
		{"run commit value", []string{"run", "list", "-c", "deadbeef", "-R", "acme/other"}, ReadEnv{}, "acme/other", "installation"},
		{"PR assignee value", []string{"pr", "list", "-a", "alice", "-R", "acme/other"}, ReadEnv{}, "acme/other", "installation"},
		{"draft boolean", []string{"pr", "list", "-d", "-R", "acme/other"}, ReadEnv{}, "acme/other", "installation"},
		{"checks interval value", []string{"pr", "checks", "-i", "10", "-R", "acme/other"}, ReadEnv{}, "acme/other", "installation"},
		{"diff color value", []string{"pr", "diff", "--color", "always", "-R", "acme/other"}, ReadEnv{}, "acme/other", "installation"},
		{"diff excludes value", []string{"pr", "diff", "-e", "https://example.invalid/files", "-R", "acme/other"}, ReadEnv{}, "acme/other", "installation"},
		{"run verbose boolean", []string{"run", "view", "-v", "-R", "acme/other"}, ReadEnv{}, "acme/other", "installation"},
		{"wrong command flag", []string{"run", "list", "--comments", "-R", "acme/other"}, ReadEnv{}, "", "not_read"},
		{"ambiguous boolean cluster", []string{"run", "list", "-aRacme/other"}, ReadEnv{}, "", "not_read"},
		{"conflicting PR selectors", []string{"pr", "view", "https://github.com/x/other/pull/1", "-R", "acme/app"}, ReadEnv{}, "", "not_single_repo"},
		{"comments conflicting selectors", []string{"pr", "view", "-c", "-R", "acme/app", "https://github.com/x/other/pull/1"}, ReadEnv{}, "", "not_single_repo"},
		{"cross host URL with repo", []string{"pr", "checks", "https://ghe.example/x/other/pull/1", "-R", "acme/app"}, ReadEnv{}, "", "other_host"},
		{"matching explicit URL", []string{"pr", "diff", "https://github.com/acme/app/pull/1", "-R", "github.com/ACME/app"}, ReadEnv{}, "acme/app", "installation"},
		{"env repo", []string{"pr", "diff", "12"}, ReadEnv{GHRepo: "o/r"}, "o/r", "installation"},
		{"checks", []string{"pr", "checks", "12"}, ReadEnv{}, "", "installation"},
		{"run list", []string{"run", "list"}, ReadEnv{}, "", "installation"},
		{"run workflow", []string{"run", "list", "-w", "ci.yml"}, ReadEnv{}, "", "installation"},
		{"web short", []string{"pr", "view", "-w"}, ReadEnv{}, "", "not_read"},
		{"run log", []string{"run", "view", "99", "--log"}, ReadEnv{}, "", "installation"},
		{"watch", []string{"pr", "checks", "--watch"}, ReadEnv{}, "", "not_read"},
		{"web", []string{"pr", "view", "--web"}, ReadEnv{}, "", "not_read"},
		{"merge", []string{"pr", "merge", "1"}, ReadEnv{}, "", "not_read"},
		{"comment", []string{"pr", "comment", "1"}, ReadEnv{}, "", "not_read"},
		{"edit", []string{"pr", "edit", "1"}, ReadEnv{}, "", "not_read"},
		{"ready", []string{"pr", "ready", "1"}, ReadEnv{}, "", "not_read"},
		{"rerun", []string{"run", "rerun", "1"}, ReadEnv{}, "", "not_read"},
		{"run watch", []string{"run", "watch", "1"}, ReadEnv{}, "", "not_read"},
		{"host flag", []string{"api", "repos/o/r", "--hostname", "github.com"}, ReadEnv{}, "", "other_host"},
		{"host env", []string{"pr", "list"}, ReadEnv{GHHost: "ghe.example"}, "", "other_host"},
		{"host repo", []string{"pr", "list", "-Rghe.example/o/r"}, ReadEnv{}, "", "other_host"},
		{"empty", nil, ReadEnv{}, "", "not_read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ClassifyRead(tt.args, tt.env)
			if got.Repo != tt.repo || got.Reason != tt.reason || got.Routable != (tt.reason == "installation") {
				t.Fatalf("ClassifyRead = %+v, want repo %q reason %q", got, tt.repo, tt.reason)
			}
		})
	}
}

func TestClassifyGraphQLRead(t *testing.T) {
	tests := []struct {
		name, query  string
		fields       []string
		repo, reason string
	}{
		{"literal", `{repository(owner:"o",name:"r"){name}}`, nil, "o/r", "installation"},
		{"variables", `query Q($owner:String!,$name:String!){repository(owner:$owner,name:$name){id}}`, []string{"owner=o", "name=r"}, "o/r", "installation"},
		{"placeholders", `{repository(owner:"{owner}",name:"{repo}"){id}}`, nil, "", "installation"},
		{"aliases", `{a:repository(owner:"o",name:"r"){id} b:repository(owner:"o",name:"r"){name}}`, nil, "o/r", "installation"},
		{"comments and strings", "# mutation\n{repository(owner:\"o\",name:\"r\"){issues(first:1,filterBy:{createdBy:\"mutation\"}){nodes{title}}}}", nil, "o/r", "installation"},
		{"mutation", `mutation {repository(owner:"o",name:"r"){id}}`, nil, "", "not_read"},
		{"subscription", `subscription {repository(owner:"o",name:"r"){id}}`, nil, "", "not_read"},
		{"viewer", `{viewer{login}}`, nil, "", "not_single_repo"},
		{"mixed root", `{repository(owner:"o",name:"r"){id} viewer{login}}`, nil, "", "not_single_repo"},
		{"two repos", `{a:repository(owner:"o",name:"r"){id} b:repository(owner:"o",name:"s"){id}}`, nil, "", "not_single_repo"},
		{"unbound", `{repository(owner:$owner,name:"r"){id}}`, nil, "", "not_single_repo"},
		{"fragments", `{... Repo} fragment Repo on Query {viewer{login}}`, nil, "", "not_single_repo"},
		{"malformed", `{repository(owner:"o",name:"r"){id}`, nil, "", "not_single_repo"},
		{"multiple operations", `query A{repository(owner:"o",name:"r"){id}} query B{viewer{login}}`, nil, "", "not_single_repo"},
		{"unknown field", `{repository(owner:"o",name:"r"){collaborators(first:1){nodes{login}}}}`, nil, "", "not_single_repo"},
		{"empty selection", `{repository(owner:"o",name:"r"){}}`, nil, "", "not_single_repo"},
		{"named fragment spread", `{repository(owner:"o",name:"r"){...RepoFields}}`, nil, "", "not_single_repo"},
		{"nested unknown object field", `{repository(owner:"o",name:"r"){pullRequest(number:1){deployments(first:1){nodes{id}}}}}`, nil, "", "not_single_repo"},
		{"nested repository jump", `{repository(owner:"o",name:"r"){pullRequest(number:1){repository{object(oid:"HEAD"){oid}}}}}`, nil, "", "not_single_repo"},
		{"nested owner repositories", `{repository(owner:"o",name:"r"){owner{repositories(first:1){nodes{name}}}}}`, nil, "", "not_single_repo"},
		{"nested unknown inline fragment", `{repository(owner:"o",name:"r"){pullRequest(number:1){timelineItems(last:5){nodes{... on CrossReferencedEvent{id}}}}}}`, nil, "", "not_single_repo"},
		{"nested named fragment spread", `{repository(owner:"o",name:"r"){pullRequest(number:1){...PRFields}}}`, nil, "", "not_single_repo"},
		{"nested empty selection", `{repository(owner:"o",name:"r"){pullRequest(number:1){}}}`, nil, "", "not_single_repo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := []string{"api", "graphql", "-f", "query=" + tt.query}
			for _, field := range tt.fields {
				args = append(args, "-F", field)
			}
			got := ClassifyRead(args, ReadEnv{})
			if got.Repo != tt.repo || got.Reason != tt.reason || got.Routable != (tt.reason == "installation") {
				t.Fatalf("got %+v, want repo %q reason %q", got, tt.repo, tt.reason)
			}
			if !got.Routable && len(got.Permissions) != 0 {
				t.Fatalf("non-routable route carried permissions %v", got.Permissions)
			}
		})
	}
}

func TestClassifyReadPermissions(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		perms []string
	}{
		{"pr view", []string{"pr", "view", "12"}, []string{"pull_requests"}},
		{"pr list", []string{"pr", "list", "-R", "o/r"}, []string{"pull_requests"}},
		{"pr checks", []string{"pr", "checks", "12"}, []string{"checks", "pull_requests", "statuses"}},
		{"pr diff", []string{"pr", "diff", "12"}, []string{"contents", "pull_requests"}},
		{"run list", []string{"run", "list"}, []string{"actions"}},
		{"run view", []string{"run", "view", "99", "--log"}, []string{"actions"}},
		{"rest repo", []string{"api", "repos/o/r"}, []string{"metadata"}},
		{"rest languages", []string{"api", "repos/o/r/languages"}, []string{"metadata"}},
		{"rest pulls", []string{"api", "repos/o/r/pulls"}, []string{"pull_requests"}},
		{"rest pull files", []string{"api", "repos/o/r/pulls/12/files"}, []string{"pull_requests"}},
		{"rest pull comments", []string{"api", "repos/o/r/pulls/12/comments"}, []string{"pull_requests"}},
		{"rest issues", []string{"api", "repos/o/r/issues/1"}, []string{"issues"}},
		{"rest labels", []string{"api", "repos/o/r/labels"}, []string{"issues"}},
		{"rest milestones", []string{"api", "repos/o/r/milestones"}, []string{"issues"}},
		{"rest contents", []string{"api", "repos/o/r/contents/README.md"}, []string{"contents"}},
		{"rest readme", []string{"api", "repos/o/r/readme"}, []string{"contents"}},
		{"rest git", []string{"api", "repos/o/r/git/refs/heads/main"}, []string{"contents"}},
		{"rest commits list", []string{"api", "repos/o/r/commits"}, []string{"contents"}},
		{"rest commit detail", []string{"api", "repos/o/r/commits/deadbeef"}, []string{"contents"}},
		{"rest commit check-runs", []string{"api", "repos/o/r/commits/deadbeef/check-runs"}, []string{"checks"}},
		{"rest commit check-suites", []string{"api", "repos/o/r/commits/deadbeef/check-suites"}, []string{"checks"}},
		{"rest commit status", []string{"api", "repos/o/r/commits/deadbeef/status"}, []string{"statuses"}},
		{"rest commit statuses", []string{"api", "repos/o/r/commits/deadbeef/statuses"}, []string{"statuses"}},
		{"rest commit pulls", []string{"api", "repos/o/r/commits/deadbeef/pulls"}, []string{"pull_requests"}},
		{"rest compare", []string{"api", "repos/o/r/compare/main...head"}, []string{"contents"}},
		{"rest branches", []string{"api", "repos/o/r/branches/main"}, []string{"contents"}},
		{"rest tags", []string{"api", "repos/o/r/tags"}, []string{"contents"}},
		{"rest releases", []string{"api", "repos/o/r/releases/latest"}, []string{"contents"}},
		{"rest check-runs", []string{"api", "repos/o/r/check-runs/1"}, []string{"checks"}},
		{"rest check-suites", []string{"api", "repos/o/r/check-suites/1"}, []string{"checks"}},
		{"rest statuses", []string{"api", "repos/o/r/statuses/deadbeef"}, []string{"statuses"}},
		{"rest actions", []string{"api", "repos/o/r/actions/runs"}, []string{"actions"}},
		{"graphql metadata", []string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){id name}}`}, []string{"metadata"}},
		{"graphql pullRequest", []string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){pullRequest(number:1){title}}}`}, []string{"pull_requests"}},
		{"graphql pullRequests", []string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){pullRequests(first:10){nodes{number}}}}`}, []string{"pull_requests"}},
		{"graphql issue aliased", []string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){i1:issue(number:1){title} i2:labels(first:5){nodes{name}}}}`}, []string{"issues"}},
		{"graphql object", []string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){object(oid:"deadbeef"){... on Commit{oid}}}}`}, []string{"contents"}},
		{"graphql defaultBranchRef", []string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){defaultBranchRef{name}}}`}, []string{"contents"}},
		{"graphql ref", []string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){ref(qualifiedName:"refs/heads/main"){name}}}`}, []string{"contents"}},
		{"graphql releases", []string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){releases(first:5){nodes{tagName}}}}`}, []string{"contents"}},
		{"graphql mixed contents and pr", []string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){object(oid:"abc"){oid} pullRequest(number:1){title}}}`}, []string{"contents", "pull_requests"}},
		{"graphql mixed aliased repos", []string{"api", "graphql", "-f", `query={a:repository(owner:"o",name:"r"){pullRequest(number:1){title}} b:repository(owner:"o",name:"r"){issues(first:1){totalCount}}}`}, []string{"issues", "pull_requests"}},
		{"graphql directive on field", []string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){pullRequest(number:1) @include(if: true) {title}}}`}, []string{"pull_requests"}},
		{"graphql inline fragment", []string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){... on Repository {issues(first:1){totalCount}}}}`}, []string{"issues"}},
		{
			"graphql nested closingIssuesReferences and commit status",
			[]string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){pullRequest(number:1){number title labels(first:100){nodes{name}} closingIssuesReferences(first:100){nodes{title url}} files(first:100){nodes{path} pageInfo{hasNextPage endCursor}} comments(first:100){nodes{body author{login}}} commits(last:1){nodes{commit{oid status{contexts{context state description}}}}}}}}`},
			[]string{"issues", "pull_requests", "statuses"},
		},
		{
			"graphql nested open PRs with baseRef and statusCheckRollup",
			[]string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){pullRequests(states:OPEN,first:100){pageInfo{hasNextPage endCursor} nodes{number title baseRef{target{oid}} commits(last:1){nodes{commit{oid status{context(name:"boss/verify"){state description createdAt}} statusCheckRollup{contexts(first:100){pageInfo{hasNextPage} nodes{__typename ... on CheckRun{name status conclusion checkSuite{workflowRun{workflow{name}}}} ... on StatusContext{context state}}}}}}}}}}}`},
			[]string{"actions", "checks", "contents", "pull_requests", "statuses"},
		},
		{
			"graphql nested statusCheckRollup without baseRef",
			[]string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){pullRequests(states:OPEN,first:10){nodes{number commits(last:1){nodes{commit{oid statusCheckRollup{contexts(first:10){nodes{__typename ... on CheckRun{name status conclusion checkSuite{workflowRun{workflow{name}}}} ... on StatusContext{context state}}}}}}}}}}}`},
			[]string{"actions", "checks", "pull_requests", "statuses"},
		},
		{
			"graphql nested aliased closingIssuesReferences",
			[]string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){pullRequest(number:1){linked:closingIssuesReferences(first:10){nodes{title}}}}}`},
			[]string{"issues", "pull_requests"},
		},
		{
			"graphql nested commit tarballUrl scalar",
			[]string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){pullRequest(number:1){commits(last:1){nodes{commit{oid tarballUrl}}}}}}`},
			[]string{"contents", "pull_requests"},
		},
		{
			"graphql nested CheckRun status scalar does not add statuses",
			[]string{"api", "graphql", "-f", `query={repository(owner:"o",name:"r"){pullRequest(number:1){commits(last:1){nodes{commit{checkSuites(first:10){nodes{checkRuns(first:10){nodes{name status conclusion}}}}}}}}}}`},
			[]string{"checks", "pull_requests"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ClassifyRead(tt.args, ReadEnv{})
			if !got.Routable {
				t.Fatalf("ClassifyRead(%v) not routable: %+v", tt.args, got)
			}
			if !slices.Equal(got.Permissions, tt.perms) {
				t.Fatalf("ClassifyRead(%v).Permissions = %v, want %v", tt.args, got.Permissions, tt.perms)
			}
		})
	}
}
