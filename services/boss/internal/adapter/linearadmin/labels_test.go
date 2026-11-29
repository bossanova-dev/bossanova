package linearadmin

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestPipelineLabelRolesAndDefaults(t *testing.T) {
	wantRoles := []string{"agentBuild", "needsHuman", "agentPlan", "agentQuestion", "epic"}
	if !slices.Equal(PipelineLabelRoles, wantRoles) {
		t.Fatalf("PipelineLabelRoles = %v; want %v", PipelineLabelRoles, wantRoles)
	}
	if len(PipelineLabelDefaults) != len(PipelineLabelRoles) {
		t.Fatalf("PipelineLabelDefaults len = %d; want %d", len(PipelineLabelDefaults), len(PipelineLabelRoles))
	}
	for _, role := range PipelineLabelRoles {
		if PipelineLabelDefaults[role] == "" {
			t.Errorf("PipelineLabelDefaults[%q] is empty", role)
		}
	}
}

func TestResolveTeam(t *testing.T) {
	alpha := Team{ID: "id-alpha", Name: "Alpha", Key: "ALP"}
	beta := Team{ID: "id-beta", Name: "Beta", Key: "BET"}
	keyCollision := Team{ID: "id-eng", Name: "ENG", Key: "CORE"}
	engKey := Team{ID: "id-other", Name: "Platform", Key: "ENG"}

	cases := []struct {
		name   string
		teams  []Team
		cfg    string
		cfgKey string
		want   Team
		ok     bool
	}{
		{name: "single visible team with no config", teams: []Team{alpha}, want: alpha, ok: true},
		{name: "no visible teams with no config", teams: nil, ok: false},
		{name: "several visible teams with no config", teams: []Team{alpha, beta}, ok: false},
		{name: "configured name case-insensitive", teams: []Team{alpha, beta}, cfg: " beta ", want: beta, ok: true},
		{name: "configured key case-insensitive", teams: []Team{alpha, beta}, cfgKey: " alp ", want: alpha, ok: true},
		{name: "configured name misses, key matches", teams: []Team{alpha, beta}, cfg: "Renamed", cfgKey: "BET", want: beta, ok: true},
		{name: "configured name matches key", teams: []Team{alpha, beta}, cfg: "bet", want: beta, ok: true},
		{name: "configured name matches id", teams: []Team{alpha, beta}, cfg: "id-alpha", want: alpha, ok: true},
		{name: "exact name match beats key match", teams: []Team{engKey, keyCollision}, cfg: "eng", want: keyCollision, ok: true},
		{name: "configured unknown name refuses single-team fallback", teams: []Team{alpha}, cfg: "Unknown", ok: false},
		{name: "configured unknown key refuses single-team fallback", teams: []Team{alpha}, cfgKey: "ZZZ", ok: false},
		{name: "configured name with empty teams", teams: nil, cfg: "Alpha", ok: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ResolveTeam(tc.teams, tc.cfg, tc.cfgKey)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("ResolveTeam(%v, %q, %q) = (%+v, %v); want (%+v, %v)", tc.teams, tc.cfg, tc.cfgKey, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestMissingLabels(t *testing.T) {
	found := []Label{
		{ID: "l1", Name: "Agent-Build", TeamID: "team-1"},
		{ID: "l2", Name: "epic"},
	}

	t.Run("case-insensitive match preserves request order and deduplicates", func(t *testing.T) {
		want := []string{"agent-build", "needs-human", "EPIC", "agent-plan", "Needs-Human", "", "   "}
		got := MissingLabels(found, want)
		expected := []string{"needs-human", "agent-plan"}
		if !slices.Equal(got, expected) {
			t.Fatalf("MissingLabels = %v; want %v", got, expected)
		}
	})

	t.Run("all present returns empty", func(t *testing.T) {
		if got := MissingLabels(found, []string{"agent-build", "epic"}); len(got) != 0 {
			t.Fatalf("MissingLabels = %v; want empty", got)
		}
	})

	t.Run("none found returns all unique want", func(t *testing.T) {
		want := []string{"agent-build", "needs-human"}
		if got := MissingLabels(nil, want); !slices.Equal(got, want) {
			t.Fatalf("MissingLabels = %v; want %v", got, want)
		}
	})
}

type stubLabelCreator struct {
	results map[string]struct {
		label Label
		err   error
	}
	calls []string
}

func (s *stubLabelCreator) ListTeams(context.Context) ([]Team, bool, error) { return nil, false, nil }
func (s *stubLabelCreator) Viewer(context.Context) (Viewer, error)          { return Viewer{}, nil }
func (s *stubLabelCreator) ListStates(context.Context, string) ([]State, error) {
	return nil, nil
}
func (s *stubLabelCreator) FindLabels(context.Context, string, []string) ([]Label, error) {
	return nil, nil
}
func (s *stubLabelCreator) CreateLabel(_ context.Context, teamID, name string) (Label, error) {
	s.calls = append(s.calls, teamID+":"+name)
	res, ok := s.results[name]
	if !ok {
		return Label{ID: "id-" + name, Name: name, TeamID: teamID}, nil
	}
	return res.label, res.err
}

func TestCreateMissing(t *testing.T) {
	t.Run("empty names makes no calls", func(t *testing.T) {
		stub := &stubLabelCreator{}
		if got := CreateMissing(context.Background(), stub, "team-1", nil); len(got) != 0 || len(stub.calls) != 0 {
			t.Fatalf("CreateMissing(nil) = %v (calls=%v); want nil, 0 calls", got, stub.calls)
		}
	})

	t.Run("preserves order, records error classes, and continues after failure", func(t *testing.T) {
		stub := &stubLabelCreator{
			results: map[string]struct {
				label Label
				err   error
			}{
				"agent-build": {label: Label{ID: "l1", Name: "Agent-Build", TeamID: "team-1"}},
				"needs-human": {err: NewAPIError("create Linear label", "forbidden")},
				"agent-plan":  {err: errors.New("unexpected transport error")},
				"epic":        {label: Label{ID: "l4", Name: "epic", TeamID: "team-1"}},
			},
		}
		names := []string{"agent-build", "needs-human", "agent-plan", "epic"}
		outcomes := CreateMissing(context.Background(), stub, "team-1", names)

		wantCalls := []string{"team-1:agent-build", "team-1:needs-human", "team-1:agent-plan", "team-1:epic"}
		if !slices.Equal(stub.calls, wantCalls) {
			t.Fatalf("calls = %v; want %v", stub.calls, wantCalls)
		}
		if len(outcomes) != 4 {
			t.Fatalf("len(outcomes) = %d; want 4", len(outcomes))
		}
		if outcomes[0].Requested != "agent-build" || outcomes[0].Label == nil || outcomes[0].Label.Name != "Agent-Build" || outcomes[0].Class != "" {
			t.Fatalf("outcome[0] = %+v; want Agent-Build success", outcomes[0])
		}
		if outcomes[1].Requested != "needs-human" || outcomes[1].Label != nil || outcomes[1].Class != "forbidden" {
			t.Fatalf("outcome[1] = %+v; want forbidden failure", outcomes[1])
		}
		if outcomes[2].Requested != "agent-plan" || outcomes[2].Label != nil || outcomes[2].Class != "request failed" {
			t.Fatalf("outcome[2] = %+v; want request failed fallback", outcomes[2])
		}
		if outcomes[3].Requested != "epic" || outcomes[3].Label == nil || outcomes[3].Label.ID != "l4" || outcomes[3].Class != "" {
			t.Fatalf("outcome[3] = %+v; want epic success", outcomes[3])
		}
	})

	t.Run("stops issuing mutations once context is canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		var calls []string
		admin := &cancelingLabelCreator{
			onCreate: func(name string) {
				calls = append(calls, name)
				cancel()
			},
		}
		outcomes := CreateMissing(ctx, admin, "team-1", []string{"agent-build", "needs-human", "epic"})
		if !slices.Equal(calls, []string{"agent-build"}) {
			t.Fatalf("calls = %v, want [agent-build]", calls)
		}
		if len(outcomes) != 3 {
			t.Fatalf("len(outcomes) = %d, want 3", len(outcomes))
		}
		if outcomes[0].Label == nil || outcomes[1].Class != "canceled" || outcomes[2].Class != "canceled" {
			t.Fatalf("outcomes = %+v, want first created and remaining canceled", outcomes)
		}
	})
}

type cancelingLabelCreator struct {
	stubLabelCreator
	onCreate func(name string)
}

func (c *cancelingLabelCreator) CreateLabel(_ context.Context, teamID, name string) (Label, error) {
	c.onCreate(name)
	return Label{ID: "id-" + name, Name: name, TeamID: teamID}, nil
}
