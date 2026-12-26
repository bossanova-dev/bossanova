package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/recurser/boss/internal/adapter/linearadmin"
	"github.com/recurser/boss/internal/adapter/repotest"
	"github.com/recurser/bossalib/linearurl"
)

// The fake Linear server speaks just enough of Linear's GraphQL shapes for the
// admin client. No test here reaches the network or reads LINEAR_API_KEY.

const (
	fakeLinearKey      = "lin_api_FAKE-KEY-MARKER"
	fakeBodyMarker     = "FAKE-RESPONSE-BODY-MARKER"
	fakeTeamID         = "team-1"
	fakeLinearPageSize = 250
)

type fakeLinearLabel struct {
	id, name, teamID string
	isGroup          bool
}

type fakeLinear struct {
	mu sync.Mutex

	viewerName, viewerEmail, org string
	viewerApp                    bool
	teams                        []linearTeam
	teamsHasNext                 bool
	states                       []linearState
	statesHasNext                bool
	labels                       []fakeLinearLabel
	createErrCode                string

	// failOp makes one operation ("teams", "viewer", "states", "labels",
	// "create") answer failStatus with a body carrying fakeBodyMarker.
	failOp     string
	failStatus int

	createCalls  int
	labelFilters []json.RawMessage
	createInputs []json.RawMessage
	auth         []string
	queries      []string
}

func newFakeLinear(states ...string) *fakeLinear {
	f := &fakeLinear{
		viewerName: "Ada", viewerEmail: "ada@acme.test", org: "Acme",
		teams: []linearTeam{{ID: fakeTeamID, Name: "Example", Key: "EX"}},
	}
	types := map[string]string{"Backlog": "backlog", "Todo": "unstarted", "In Progress": "started", "In Review": "started", "Done": "completed"}
	if len(states) == 0 {
		states = []string{"Backlog", "Todo", "In Progress", "In Review", "Done"}
	}
	for i, name := range states {
		f.states = append(f.states, linearState{ID: fmt.Sprintf("s%d", i), Name: name, Type: types[name]})
	}
	for i, name := range []string{"agent-build", "needs-human", "agent-plan", "agent-question", "epic"} {
		f.labels = append(f.labels, fakeLinearLabel{id: fmt.Sprintf("l%d", i), name: name, teamID: fakeTeamID})
	}
	return f
}

func (f *fakeLinear) withoutLabel(name string) *fakeLinear {
	kept := f.labels[:0]
	for _, l := range f.labels {
		if l.name != name {
			kept = append(kept, l)
		}
	}
	f.labels = kept
	return f
}

func (f *fakeLinear) setLabelName(from, to string) *fakeLinear {
	for i := range f.labels {
		if f.labels[i].name == from {
			f.labels[i].name = to
		}
	}
	return f
}

func (f *fakeLinear) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return srv
}

func (f *fakeLinear) admin(t *testing.T) *linearadmin.Client {
	srv := f.server(t)
	return linearadmin.NewWithEndpoint(srv.URL, fakeLinearKey, srv.Client())
}

func (f *fakeLinear) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var req struct {
		Query     string                     `json:"query"`
		Variables map[string]json.RawMessage `json:"variables"`
	}
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &req)
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	f.queries = append(f.queries, req.Query)

	var op string
	switch {
	case strings.Contains(req.Query, "issueLabelCreate"):
		op = "create"
	case strings.Contains(req.Query, "issueLabels("):
		op = "labels"
	case strings.Contains(req.Query, "states("):
		op = "states"
	case strings.Contains(req.Query, "viewer"):
		op = "viewer"
	case strings.Contains(req.Query, "teams("):
		op = "teams"
	}
	if op == "create" {
		f.createCalls++
		f.createInputs = append(f.createInputs, req.Variables["input"])
	}
	if op == f.failOp {
		w.WriteHeader(f.failStatus)
		_, _ = io.WriteString(w, `{"errors":[{"message":"`+fakeBodyMarker+` `+fakeLinearKey+`"}]}`)
		return
	}
	write := func(data any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}
	switch op {
	case "teams":
		nodes := []map[string]string{}
		for _, t := range f.teams {
			nodes = append(nodes, map[string]string{"id": t.ID, "name": t.Name, "key": t.Key})
		}
		write(map[string]any{"teams": map[string]any{"nodes": nodes, "pageInfo": map[string]bool{"hasNextPage": f.teamsHasNext}}})
	case "viewer":
		write(map[string]any{"viewer": map[string]any{"id": "u1", "name": f.viewerName, "email": f.viewerEmail, "app": f.viewerApp, "organization": map[string]string{"name": f.org}}})
	case "states":
		nodes := []map[string]string{}
		for _, s := range f.states {
			nodes = append(nodes, map[string]string{"id": s.ID, "name": s.Name, "type": s.Type})
		}
		write(map[string]any{"team": map[string]any{"states": map[string]any{"nodes": nodes, "pageInfo": map[string]bool{"hasNextPage": f.statesHasNext}}}})
	case "labels":
		f.labelFilters = append(f.labelFilters, req.Variables["labels"])
		var filter struct {
			Or []struct {
				Name struct {
					EqIgnoreCase string `json:"eqIgnoreCase"`
				} `json:"name"`
			} `json:"or"`
		}
		_ = json.Unmarshal(req.Variables["labels"], &filter)
		nodes := []map[string]any{}
		for _, l := range f.labels {
			for _, clause := range filter.Or {
				if strings.EqualFold(l.name, clause.Name.EqIgnoreCase) {
					var team any
					if l.teamID != "" {
						team = map[string]string{"id": l.teamID}
					}
					nodes = append(nodes, map[string]any{"id": l.id, "name": l.name, "isGroup": l.isGroup, "team": team})
					break
				}
			}
		}
		hasNext := len(nodes) > fakeLinearPageSize
		if hasNext {
			nodes = nodes[:fakeLinearPageSize]
		}
		write(map[string]any{"issueLabels": map[string]any{"nodes": nodes, "pageInfo": map[string]bool{"hasNextPage": hasNext}}})
	case "create":
		if f.createErrCode != "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"message": fakeBodyMarker, "extensions": map[string]string{"code": f.createErrCode}}}})
			return
		}
		var input struct {
			Name   string `json:"name"`
			TeamID string `json:"teamId"`
		}
		_ = json.Unmarshal(req.Variables["input"], &input)
		label := fakeLinearLabel{id: fmt.Sprintf("new-%d", f.createCalls), name: input.Name, teamID: input.TeamID}
		f.labels = append(f.labels, label)
		write(map[string]any{"issueLabelCreate": map[string]any{"success": true, "issueLabel": map[string]any{"id": label.id, "name": label.name, "team": map[string]string{"id": label.teamID}}}})
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

// assertNoLeak fails when s carries the fake's response-body marker or the key.
func assertNoLeak(t *testing.T, what, s string) {
	t.Helper()
	if strings.Contains(s, fakeBodyMarker) {
		t.Errorf("%s echoes the response body:\n%s", what, s)
	}
	if strings.Contains(s, fakeLinearKey) {
		t.Errorf("%s echoes the API key:\n%s", what, s)
	}
}

func linearSection(t *testing.T, tracker map[string]any, key string) map[string]any {
	t.Helper()
	linear, _ := tracker["linear"].(map[string]any)
	section, _ := linear[key].(map[string]any)
	return section
}

func TestInitLinearUnauthorizedKeyNeverLeaks(t *testing.T) {
	g := newTestGroup()

	t.Run("teams listing degrades to guidance", func(t *testing.T) {
		f := newFakeLinear()
		f.failOp, f.failStatus = "teams", http.StatusUnauthorized
		report, tracker, err := g.runInitWithTracker(t, initOptions{mapRoles: true, linear: f.admin(t)})
		if err != nil {
			t.Fatalf("a failed team listing must not fail boss init: %v", err)
		}
		if tracker != nil {
			t.Fatalf("a failed listing wrote a tracker block: %v", tracker)
		}
		if !strings.Contains(strings.Join(strings.Fields(report), " "), "could not be listed (unauthorized)") {
			t.Errorf("report lacks the unauthorized class:\n%s", report)
		}
		assertNoLeak(t, "report", report)
	})
	t.Run("viewer failure fails closed", func(t *testing.T) {
		f := newFakeLinear()
		f.failOp, f.failStatus = "viewer", http.StatusUnauthorized
		report, _, err := g.runInitWithTracker(t, initOptions{mapRoles: true, linear: f.admin(t)})
		if err == nil || !strings.Contains(err.Error(), "unauthorized") {
			t.Fatalf("err = %v; want an unauthorized failure", err)
		}
		assertNoLeak(t, "error", err.Error())
		assertNoLeak(t, "report", report)
	})
}

func TestInitLinearReportsViewerAndWorkspaceBeforeWriting(t *testing.T) {
	g := newTestGroup()

	f := newFakeLinear().withoutLabel("needs-human")
	report, _, err := g.runInitWithTracker(t, initOptions{mapRoles: true, linear: f.admin(t), createLabels: true})
	if err != nil {
		t.Fatalf("runInit: %v", err)
	}
	viewer := strings.Index(report, `Linear key belongs to Ada <ada@acme.test> in workspace "Acme"`)
	create := strings.Index(report, `Creating Linear labels in workspace "Acme", team Example (EX): needs-human`)
	wrote := strings.Index(report, "Wrote ")
	if viewer < 0 || create < 0 || wrote < 0 || viewer > create || create > wrote {
		t.Fatalf("want viewer, then the label-create target, then the write (got %d, %d, %d):\n%s", viewer, create, wrote, report)
	}
	if strings.Contains(report, "app/bot") {
		t.Errorf("a human viewer drew the bot warning:\n%s", report)
	}
}

func TestInitLinearAppViewerWarns(t *testing.T) {
	g := newTestGroup()

	f := newFakeLinear()
	f.viewerApp = true
	report, _, err := g.runInitWithTracker(t, initOptions{mapRoles: true, linear: f.admin(t)})
	if err != nil {
		t.Fatalf("runInit: %v", err)
	}
	if !strings.Contains(report, "Warning: the Linear key belongs to an app/bot user") {
		t.Fatalf("no bot warning:\n%s", report)
	}
}

func TestInitLinearTruncatedListingsFailClosed(t *testing.T) {
	g := newTestGroup()

	cases := []struct {
		name  string
		setup func(*fakeLinear)
		team  string
	}{
		{"states page", func(f *fakeLinear) { f.statesHasNext = true }, ""},
		{"teams page", func(f *fakeLinear) { f.teamsHasNext = true }, ""},
		{"teams page, --team beyond it", func(f *fakeLinear) { f.teamsHasNext = true }, "Zeta"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeLinear()
			tc.setup(f)
			// runInitWithTracker fails the test if a config exists after an error.
			report, _, err := g.runInitWithTracker(t, initOptions{mapRoles: true, linear: f.admin(t), team: tc.team})
			var apiErr *linearAPIError
			if !errors.As(err, &apiErr) || apiErr.Class() != "truncated" || !strings.Contains(err.Error(), "nothing written") {
				t.Fatalf("err = %v; want a class-only truncated failure", err)
			}
			assertNoLeak(t, "error", err.Error())
			assertNoLeak(t, "report", report)
		})
	}
}

func TestInitLinearResolvesRolesAmongFourHundredLabels(t *testing.T) {
	g := newTestGroup()

	f := newFakeLinear().setLabelName("agent-build", "Agent-Build")
	for i := range 400 {
		f.labels = append(f.labels, fakeLinearLabel{id: fmt.Sprintf("bulk-%d", i), name: fmt.Sprintf("area-%03d", i), teamID: fakeTeamID})
	}
	report, tracker, err := g.runInitWithTracker(t, initOptions{mapRoles: true, linear: f.admin(t), createLabels: true})
	if err != nil {
		t.Fatalf("runInit: %v", err)
	}
	if f.createCalls != 0 {
		t.Fatalf("created %d labels; every role exists", f.createCalls)
	}
	labels := linearSection(t, tracker, "labels")
	if len(labels) != 1 || labels["agentBuild"] != "Agent-Build" {
		t.Fatalf("labels = %v; want exactly agentBuild: Agent-Build", labels)
	}
	if strings.Contains(report, "truncated") {
		t.Errorf("the name filter still truncated:\n%s", report)
	}
}

func TestInitLinearCaseDifferencesAreWritten(t *testing.T) {
	g := newTestGroup()

	f := newFakeLinear("Backlog", "Todo", "In progress", "In Review", "Done").setLabelName("agent-build", "Agent-Build")
	f.states[2].Type = "started"
	report, tracker, err := g.runInitWithTracker(t, initOptions{mapRoles: true, linear: f.admin(t)})
	if err != nil {
		t.Fatalf("runInit: %v", err)
	}
	states, labels := linearSection(t, tracker, "states"), linearSection(t, tracker, "labels")
	if len(states) != 1 || states["inProgress"] != "In progress" {
		t.Errorf("states = %v; want exactly inProgress: In progress", states)
	}
	if len(labels) != 1 || labels["agentBuild"] != "Agent-Build" {
		t.Errorf("labels = %v; want exactly agentBuild: Agent-Build", labels)
	}
	if f.createCalls != 0 {
		t.Errorf("a case-different label was created (%d calls)", f.createCalls)
	}
	if !strings.Contains(report, `states.inProgress: "In progress"`) {
		t.Errorf("report does not name the mapped role:\n%s", report)
	}
}

func TestInitLinearDefaultNamesWriteNoRoleOverrides(t *testing.T) {
	g := newTestGroup()

	report, tracker, err := g.runInitWithTracker(t, initOptions{mapRoles: true, linear: newFakeLinear().admin(t)})
	if err != nil {
		t.Fatalf("runInit: %v", err)
	}
	linear, _ := tracker["linear"].(map[string]any)
	if linear["team"] != "Example" || linear["states"] != nil || linear["labels"] != nil {
		t.Fatalf("trackerConfig.linear = %v; want the team and no role overrides", linear)
	}
	if !strings.Contains(report, "every state and label matches its default name") {
		t.Errorf("report lacks the all-defaults line:\n%s", report)
	}
}

func TestInitLinearCreateLabelsOnceThenNone(t *testing.T) {
	g := newTestGroup()

	f := newFakeLinear().withoutLabel("needs-human")
	admin := f.admin(t)

	report, _, err := g.runInitWithTracker(t, initOptions{mapRoles: true, linear: admin})
	if err != nil {
		t.Fatalf("runInit without --create-labels: %v", err)
	}
	if f.createCalls != 0 || !strings.Contains(report, "re-run with --create-labels") {
		t.Fatalf("without consent: %d create calls; report:\n%s", f.createCalls, report)
	}

	if _, _, err := g.runInitWithTracker(t, initOptions{mapRoles: true, linear: admin, createLabels: true}); err != nil {
		t.Fatalf("first --create-labels run: %v", err)
	}
	if f.createCalls != 1 || string(f.createInputs[0]) != `{"name":"needs-human","teamId":"team-1"}` {
		t.Fatalf("first run: %d create calls (%s); want one team-scoped needs-human", f.createCalls, f.createInputs)
	}

	if _, _, err := g.runInitWithTracker(t, initOptions{mapRoles: true, linear: admin, createLabels: true}); err != nil {
		t.Fatalf("second --create-labels run: %v", err)
	}
	if f.createCalls != 1 {
		t.Fatalf("re-run made %d more create calls; want zero", f.createCalls-1)
	}
}

func TestInitLinearCreateLabelPermissionErrorContinues(t *testing.T) {
	g := newTestGroup()

	f := newFakeLinear().withoutLabel("needs-human")
	f.createErrCode = "FORBIDDEN"
	report, tracker, err := g.runInitWithTracker(t, initOptions{mapRoles: true, linear: f.admin(t), createLabels: true})
	if err != nil {
		t.Fatalf("a failed label create must not fail boss init: %v", err)
	}
	if f.createCalls != 1 {
		t.Fatalf("create calls = %d; want 1", f.createCalls)
	}
	if !strings.Contains(report, `could not create label "needs-human" for role needsHuman (forbidden)`) {
		t.Errorf("report lacks the class-only create failure:\n%s", report)
	}
	if labels := linearSection(t, tracker, "labels"); labels["needsHuman"] != nil {
		t.Errorf("needsHuman = %v; want it left at its default", labels["needsHuman"])
	}
	assertNoLeak(t, "report", report)
}

func TestInitLinearExplicitStateFlagsAreChecked(t *testing.T) {
	g := newTestGroup()

	f := newFakeLinear("Triage", "Ready", "Doing", "Review", "Shipped")
	for i, typ := range []string{"triage", "unstarted", "started", "started", "completed"} {
		f.states[i].Type = typ
	}
	explicit, err := parseLinearOverrides([]string{"unplanned=Triage", "planned=Ready", "inProgress=Doing", "inReview=Review", "done=Shipped"}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	_, tracker, err := g.runInitWithTracker(t, initOptions{mapRoles: true, linear: f.admin(t), overrides: explicit})
	if err != nil {
		t.Fatalf("runInit: %v", err)
	}
	if states := linearSection(t, tracker, "states"); len(states) != 5 || states["done"] != "Shipped" {
		t.Fatalf("states = %v; want all five roles", states)
	}

	typo, _ := parseLinearOverrides([]string{"planned=Redy"}, nil, false)
	_, _, err = g.runInitWithTracker(t, initOptions{mapRoles: true, linear: newFakeLinear().admin(t), overrides: typo})
	if err == nil || !strings.Contains(err.Error(), "available: Backlog, Todo, In Progress, In Review, Done") {
		t.Fatalf("err = %v; want the typo named with the available states", err)
	}
}

func TestInitLinearMergeSeedsRolesFromExistingConfig(t *testing.T) {
	g := newTestGroup()

	f := newFakeLinear("Backlog", "Ready for Dev", "In Progress", "In Review", "Done").setLabelName("agent-build", "build-me")
	f.states[1].Type = "unstarted"
	dir := t.TempDir()
	target := filepath.Join(dir, ".boss-skills.json")
	source := `{"trackerConfig":{"linear":{"states":{"planned":"Ready for Dev"},"labels":{"agentBuild":"build-me"}}}}` + "\n"
	writeFixture(t, dir, map[string]string{"Makefile": "build:\n\t@true\n", ".boss-skills.json": source})
	var out bytes.Buffer
	if err := g.runInit(&out, dir, false, initOptions{mapRoles: true, linear: f.admin(t), mergeExisting: true}); err != nil {
		t.Fatalf("runInit --merge over an existing role mapping: %v", err)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}
	tracker, _ := onDisk["trackerConfig"].(map[string]any)
	if states := linearSection(t, tracker, "states"); states["planned"] != "Ready for Dev" {
		t.Errorf("states = %v; want the existing planned: Ready for Dev kept", states)
	}
	if labels := linearSection(t, tracker, "labels"); labels["agentBuild"] != "build-me" {
		t.Errorf("labels = %v; want the existing agentBuild: build-me kept", labels)
	}
	if strings.Contains(out.String(), "agent-build") {
		t.Errorf("the default label was looked up as missing despite the existing mapping:\n%s", out.String())
	}
}

func TestInitLinearMergeStaleSeededState(t *testing.T) {
	g := newTestGroup()

	for _, command := range []bool{false, true} {
		t.Run(fmt.Sprintf("command=%t", command), func(t *testing.T) {
			dir := initGitRepo(t)
			const source = `{"trackerConfig":{"linear":{"team":"Example","states":{"planned":"Ready"}}}}`
			writeFixture(t, dir, map[string]string{"Makefile": "build:\n\t@true\n", ConfigFilename: source})
			f := newFakeLinear()
			var out bytes.Buffer
			var err error
			if command {
				old := g.initNewLinearAdmin
				t.Cleanup(func() { g.initNewLinearAdmin = old })
				g.initNewLinearAdmin = func(string) linearAdmin { return f.admin(t) }
				t.Setenv("LINEAR_API_KEY", fakeLinearKey)
				cmd := g.initCmd()
				cmd.SetOut(&out)
				cmd.SetErr(&out)
				cmd.SetArgs([]string{"--dir", dir, "--merge"})
				err = cmd.Execute()
			} else {
				err = g.runInit(&out, dir, false, initOptions{mapRoles: true, linear: f.admin(t), mergeExisting: true})
			}
			if command {
				sawStates := false
				for _, query := range f.queries {
					sawStates = sawStates || strings.Contains(query, "states(")
				}
				if !sawStates {
					t.Fatal("Cobra command skipped role mapping")
				}
			}
			if err == nil {
				t.Fatal("stale seeded state accepted")
			}
			for _, want := range []string{"trackerConfig.linear.states.planned", `"Ready"`, "Todo", "nothing written"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q missing %q", err, want)
				}
			}
			if strings.Contains(err.Error(), "--state planned=") {
				t.Errorf("seeded value reported as flag: %v", err)
			}
			var unresolved *unresolvedRoleError
			if errors.As(err, &unresolved) {
				t.Errorf("seeded miss prompts as default: %v", err)
			}
			got, readErr := os.ReadFile(filepath.Join(dir, ConfigFilename))
			if readErr != nil || string(got) != source {
				t.Fatalf("config changed: %s (%v)", got, readErr)
			}
			t.Logf("exit=1; config unchanged; %v", err)
		})
	}
}

func TestInitLinearFlagOverridesStaleSeededState(t *testing.T) {
	g := newTestGroup()

	dir := t.TempDir()
	writeFixture(t, dir, map[string]string{"Makefile": "build:\n\t@true\n", ConfigFilename: `{"trackerConfig":{"linear":{"states":{"planned":"Ready"}}}}`})
	ov := mustOverrides(t, []string{"planned=TODO"}, nil)
	f := newFakeLinear("Backlog", "TODO", "In Progress", "In Review", "Done")
	var out bytes.Buffer
	if err := g.runInit(&out, dir, false, initOptions{linear: f.admin(t), mapRoles: true, mergeExisting: true, overrides: ov}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ConfigFilename))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"planned": "TODO"`) {
		t.Fatalf("flag did not replace seeded state: %s", raw)
	}
}

func TestInitLinearUsesEndpointEnv_BossInit_AC309801(t *testing.T) {
	g := newTestGroup()

	const declaredURL = "https://linear.example.test/graphql"
	declaring := func(url string) string {
		return `{"trackerConfig":{"linear":{"team":"Example","apiUrl":"` + url + `"}}}`
	}
	assertRefused := func(t *testing.T, f *interviewFixture, d *repotest.RepoFake, config, report string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), linearurl.EnvVar) {
			t.Fatalf("err = %v; want one naming %s\n%s", err, linearurl.EnvVar, report)
		}
		for _, secret := range []string{fakeLinearKey, "example.test"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error echoes %q: %v", secret, err)
			}
		}
		if len(f.linear.queries) != 0 {
			t.Errorf("%d Linear requests; want none", len(f.linear.queries))
		}
		if n, u := len(d.RegisterRepoCalls()), len(d.UpdateRepoCalls()); n != 0 || u != 0 {
			t.Errorf("%d registrations and %d updates; want none", n, u)
		}
		if got := string(f.config()); got != config {
			t.Errorf("config changed: %s", got)
		}
	}
	flags := []string{"--register", "--store-env-keys"}

	t.Run("variable set: the key goes to that URL", func(t *testing.T) {
		f := g.newInterviewFixture(t)
		d := f.daemon()
		writeFixture(t, f.dir, map[string]string{ConfigFilename: declaring(declaredURL)})
		g.initNewLinearAdmin = newLinearAdmin
		t.Setenv(linearurl.EnvVar, f.linear.server(t).URL)

		report, err := f.runFlags(append(flags, "--tracker", "linear", "--merge")...)
		if err != nil {
			t.Fatalf("boss init: %v\n%s", err, report)
		}
		listed := len(f.linear.auth)
		if listed == 0 {
			t.Fatalf("no request reached the endpoint:\n%s", report)
		}
		if _, err := g.validateLinearKey(t.Context(), fakeLinearKey); err != nil {
			t.Fatalf("validateLinearKey: %v", err)
		}
		if len(f.linear.auth) != listed+1 {
			t.Errorf("validateLinearKey did not use the endpoint")
		}
		for _, auth := range f.linear.auth {
			if auth != fakeLinearKey {
				t.Errorf("Authorization = %q, want the key", auth)
			}
		}
		if len(d.UpdateRepoCalls()) != 1 {
			t.Errorf("%d key updates, want 1", len(d.UpdateRepoCalls()))
		}
	})

	for name, tc := range map[string]struct {
		config string
		args   []string
	}{
		"declared URL":            {declaring(declaredURL), []string{"--tracker", "linear", "--merge"}},
		"unusable URL":            {declaring("http://linear.example.test"), []string{"--tracker", "linear"}},
		"detected linear tracker": {declaring(declaredURL), nil},
	} {
		t.Run("flag path stops: "+name, func(t *testing.T) {
			f := g.newInterviewFixture(t)
			d := f.daemon()
			writeFixture(t, f.dir, map[string]string{ConfigFilename: tc.config})
			t.Setenv(linearurl.EnvVar, "")
			report, err := f.runFlags(append(tc.args, flags...)...)
			assertRefused(t, f, d, tc.config, report, err)
		})
	}

	for name, tc := range map[string]struct {
		args   []string
		script []scriptStep
	}{
		"tracker flag":  {args: []string{"--tracker", "linear"}},
		"tracker asked": {script: []scriptStep{{match: "Tracker: linear or github", answer: "linear"}}},
	} {
		t.Run("interview stops: "+name, func(t *testing.T) {
			f := g.newInterviewFixture(t)
			d := f.daemon()
			config := declaring(declaredURL)
			writeFixture(t, f.dir, map[string]string{ConfigFilename: config})
			t.Setenv(linearurl.EnvVar, "")
			_, report, _, err := f.runInterview(tc.script, append(tc.args, flags...)...)
			assertRefused(t, f, d, config, report, err)
		})
	}

	// The declaration need not sit in --dir: it applies from the enclosing
	// checkout and from the main checkout the registration is matched against.
	addWorktree := func(t *testing.T, repo string) string {
		t.Helper()
		worktree := filepath.Join(t.TempDir(), "worktree")
		runGit(t, repo, "worktree", "add", "--quiet", "-b", "feature", worktree)
		return worktree
	}
	subdirectory := func(t *testing.T, root string) string {
		t.Helper()
		writeFixture(t, root, map[string]string{"sub/dir/keep": ""})
		return filepath.Join(root, "sub", "dir")
	}
	undeclared := `{"trackerConfig":{"linear":{"team":"Example"}}}`
	for name, tc := range map[string]struct {
		config string // the main checkout's file
		target func(*testing.T, *interviewFixture) string
	}{
		"subdirectory": {declaring(declaredURL), func(t *testing.T, f *interviewFixture) string {
			return subdirectory(t, f.dir)
		}},
		"linked worktree without apiUrl": {declaring(declaredURL), func(t *testing.T, f *interviewFixture) string {
			return addWorktree(t, f.dir)
		}},
		"subdirectory of a linked worktree with apiUrl": {undeclared, func(t *testing.T, f *interviewFixture) string {
			worktree := addWorktree(t, f.dir)
			writeFixture(t, worktree, map[string]string{ConfigFilename: declaring(declaredURL)})
			return subdirectory(t, worktree)
		}},
	} {
		for mode, run := range map[string]func(*interviewFixture, []string) (string, error){
			"flag path": func(f *interviewFixture, args []string) (string, error) { return f.runFlags(args...) },
			"interview": func(f *interviewFixture, args []string) (string, error) {
				_, report, _, err := f.runInterview(nil, args...)
				return report, err
			},
		} {
			t.Run(mode+" stops: "+name, func(t *testing.T) {
				f := g.newInterviewFixture(t)
				d := f.daemon()
				writeFixture(t, f.dir, map[string]string{ConfigFilename: tc.config})
				target := tc.target(t, f)
				t.Setenv(linearurl.EnvVar, "")
				report, err := run(f, append([]string{"--dir", target, "--tracker", "linear", "--force"}, flags...))
				assertRefused(t, f, d, tc.config, report, err)
			})
		}
	}

	t.Run("the working directory is checked without --dir", func(t *testing.T) {
		dir := t.TempDir()
		writeFixture(t, dir, map[string]string{ConfigFilename: declaring(declaredURL)})
		t.Chdir(dir)
		t.Setenv(linearurl.EnvVar, "")
		if err := requireLinearEndpoint(""); err == nil {
			t.Fatal("requireLinearEndpoint(\"\") = nil, want a refusal")
		}
	})

	t.Run("a github run is not stopped", func(t *testing.T) {
		dir := t.TempDir()
		writeFixture(t, dir, map[string]string{ConfigFilename: declaring(declaredURL)})
		t.Setenv(linearurl.EnvVar, "")
		old := g.initNewGitHubAdmin
		t.Cleanup(func() { g.initNewGitHubAdmin = old })
		g.initNewGitHubAdmin = func() githubAdmin { return &initGitHubFixture{} }
		cmd := g.initCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"--dir", dir, "--tracker", "github", "--github-repo", "octo-org/octo-repo", "--force"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("boss init --tracker github: %v\n%s", err, out.String())
		}
	})

	t.Run("undeclared keeps Linear's default", func(t *testing.T) {
		t.Setenv(linearurl.EnvVar, "")
		if err := requireLinearEndpoint(t.TempDir()); err != nil {
			t.Fatalf("undeclared repo refused: %v", err)
		}
		if got := newLinearAdmin(fakeLinearKey); !reflect.DeepEqual(got, linearAdmin(linearadmin.New(fakeLinearKey))) {
			t.Fatalf("newLinearAdmin = %#v, want Linear's default client", got)
		}
		t.Setenv(linearurl.EnvVar, "http://127.0.0.1:1")
		if got := newLinearAdmin("  "); got != nil {
			t.Fatalf("newLinearAdmin(blank) = %#v, want nil", got)
		}
	})
}
