package projectconfig

import (
	"errors"
	"slices"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/proto"
)

const localVerifyGate = `node "$HOME/.claude/skills/boss-verify/toolbox/cron-gates/boss-verify.mjs"`

func verifyJob(name, marker string) *pb.CronJob {
	return &pb.CronJob{
		Id:          "c-" + name,
		Name:        name,
		Prompt:      "/boss-verify",
		Schedule:    "*/10 * * * *",
		IsEnabled:   true,
		AgentName:   "claude",
		GateCommand: localVerifyGate,
		ManagedBy:   marker,
	}
}

func disableVerifyCfg(edit func(*Cron)) *Config {
	c := Cron{Name: "factory-verify", FactoryStage: ptr("verify"), Enabled: ptr(false)}
	if edit != nil {
		edit(&c)
	}
	return localCfg(func(cfg *Config) {
		cfg.Crons = []Cron{c}
	})
}

func applyCronUpdate(job *pb.CronJob, req *pb.UpdateCronJobRequest) *pb.CronJob {
	out := proto.CloneOf(job)
	if req.Name != nil {
		out.Name = *req.Name
	}
	if req.Prompt != nil {
		out.Prompt = *req.Prompt
	}
	if req.Schedule != nil {
		out.Schedule = *req.Schedule
	}
	if req.Timezone != nil {
		out.Timezone = *req.Timezone
	}
	if req.AgentName != nil {
		out.AgentName = *req.AgentName
	}
	if req.Model != nil {
		out.Model = *req.Model
	}
	if req.GateCommand != nil {
		out.GateCommand = *req.GateCommand
	}
	if req.IsEnabled != nil {
		out.IsEnabled = *req.IsEnabled
	}
	if req.ShouldRunSetupCommand != nil {
		out.ShouldRunSetupCommand = *req.ShouldRunSetupCommand
	}
	if req.IsZeroOutput != nil {
		out.IsZeroOutput = *req.IsZeroOutput
	}
	if req.ConcurrencyPolicy != nil {
		out.ConcurrencyPolicy = *req.ConcurrencyPolicy
	}
	if req.ManagedBy != nil {
		out.ManagedBy = *req.ManagedBy
	}
	return out
}

func assertDisableOnlyUpdate(t *testing.T, req *pb.UpdateCronJobRequest, wantID, wantName, wantMarker string) {
	t.Helper()
	if req.GetId() != wantID {
		t.Fatalf("update id = %q, want %q", req.GetId(), wantID)
	}
	if req.IsEnabled == nil || *req.IsEnabled {
		t.Fatalf("update IsEnabled = %v, want false", req.IsEnabled)
	}
	if wantMarker == "" {
		if req.ManagedBy != nil {
			t.Fatalf("update ManagedBy = %q, want nil", *req.ManagedBy)
		}
	} else if req.ManagedBy == nil || *req.ManagedBy != wantMarker {
		t.Fatalf("update ManagedBy = %v, want %q", req.ManagedBy, wantMarker)
	}
	if wantName == "" {
		if req.Name != nil {
			t.Fatalf("update Name = %q, want nil", *req.Name)
		}
	} else if req.Name == nil || *req.Name != wantName {
		t.Fatalf("update Name = %v, want %q", req.Name, wantName)
	}
	if req.Prompt != nil || req.Schedule != nil || req.Timezone != nil || req.AgentName != nil ||
		req.Model != nil || req.GateCommand != nil || req.ShouldRunSetupCommand != nil ||
		req.IsZeroOutput != nil || req.ConcurrencyPolicy != nil {
		t.Fatalf("disable-only update touched non-disable fields: %+v", req)
	}
}

func runDisabledFactoryCronTests(t *testing.T) {
	t.Helper()

	resolvedVerify := FactoryCron{
		Skill:           "boss-verify",
		Agent:           "claude",
		Prompt:          "/boss-verify",
		GateCommand:     localVerifyGate,
		DefaultSchedule: "*/10 * * * *",
	}

	adoptCases := []struct {
		name       string
		cfg        *Config
		job        *pb.CronJob
		factory    map[string]FactoryResolution
		wantFields []string
		wantRename string
	}{
		{
			name:       "nil resolver",
			cfg:        disableVerifyCfg(nil),
			job:        verifyJob("factory-verify", DefaultsMarker),
			factory:    map[string]FactoryResolution{},
			wantFields: []string{"enabled"},
		},
		{
			name: "resolver with differing prompt, gate, agent and schedule",
			cfg: disableVerifyCfg(func(c *Cron) {
				c.Agent = ptr("codex")
				c.Schedule = ptr("0 1 * * *")
			}),
			job: verifyJob("factory-verify", DefaultsMarker),
			factory: map[string]FactoryResolution{
				"factory-verify": {Cron: FactoryCron{
					Skill:           "boss-verify",
					Agent:           "codex",
					Prompt:          "$boss-verify",
					GateCommand:     "node /other/path/boss-verify.mjs",
					DefaultSchedule: "*/5 * * * *",
				}},
			},
			wantFields: []string{"enabled"},
		},
		{
			name: "resolver with preflight failures",
			cfg:  disableVerifyCfg(nil),
			job:  verifyJob("factory-verify", DefaultsMarker),
			factory: map[string]FactoryResolution{
				"factory-verify": {Cron: FactoryCron{
					Skill:             "boss-verify",
					Agent:             "claude",
					Prompt:            "/boss-verify",
					GateCommand:       localVerifyGate,
					DefaultSchedule:   "*/10 * * * *",
					PreflightFailures: []string{"gate script missing", "node missing"},
				}},
			},
			wantFields: []string{"enabled"},
		},
		{
			name: "resolver error other than unknown stage",
			cfg:  disableVerifyCfg(nil),
			job:  verifyJob("factory-verify", DefaultsMarker),
			factory: map[string]FactoryResolution{
				"factory-verify": {Err: errors.New("no agent available")},
			},
			wantFields: []string{"enabled"},
		},
		{
			name: "renamed row matched by prompt with resolver",
			cfg:  disableVerifyCfg(nil),
			job:  verifyJob("custom-verifier", DefaultsMarker),
			factory: map[string]FactoryResolution{
				"factory-verify": {Cron: FactoryCron{
					Skill:           "boss-verify",
					Agent:           "codex",
					Prompt:          "$boss-verify",
					GateCommand:     "node /other/gate.mjs",
					DefaultSchedule: "*/10 * * * *",
				}},
			},
			wantFields: []string{"name", "enabled"},
			wantRename: "factory-verify",
		},
		{
			name: "renamed row matched by prompt with nil resolver",
			cfg:  disableVerifyCfg(nil),
			job: func() *pb.CronJob {
				j := verifyJob("codex-verifier", DefaultsMarker)
				j.Prompt = "$boss-verify"
				j.AgentName = "codex"
				return j
			}(),
			factory:    map[string]FactoryResolution{},
			wantFields: []string{"name", "enabled"},
			wantRename: "factory-verify",
		},
	}

	for _, tc := range adoptCases {
		t.Run(tc.name, func(t *testing.T) {
			st := localState(localRepo(), tc.job)
			st.Factory = tc.factory

			plan := PlanLocal(tc.cfg, st, localOpts(nil))
			c := changeFor(t, plan, ResourceCron, "factory-verify")
			if c.Action != ActionAdopt || c.NeedsConfirmation || !slices.Equal(fieldNames(c), tc.wantFields) {
				t.Fatalf("change = %+v, want ActionAdopt NeedsConfirmation=false fields=%v\n%s", c, tc.wantFields, plan.Text())
			}
			if plan.NeedsConfirmation() {
				t.Fatalf("plan unexpectedly needs confirmation:\n%s", plan.Text())
			}
			req := cronUpdateFor(t, plan, tc.job.GetId())
			assertDisableOnlyUpdate(t, req, tc.job.GetId(), tc.wantRename, localMarker)

			applied := applyCronUpdate(tc.job, req)
			st2 := localState(localRepo(), applied)
			st2.Factory = tc.factory
			plan2 := PlanLocal(tc.cfg, st2, localOpts(nil))
			c2 := changeFor(t, plan2, ResourceCron, "factory-verify")
			if c2.Action != ActionUnchanged || plan2.HasWrites() {
				t.Fatalf("second plan not idempotent: change=%+v writes=%d\n%s", c2, len(plan2.ops), plan2.Text())
			}
			if hasWarning(plan2, "preflight") {
				t.Fatalf("disabled stage should ignore preflight failures, got warnings: %q", plan2.Warnings)
			}
		})
	}

	t.Run("already-owned enabled row updates enabled only without resolver", func(t *testing.T) {
		job := verifyJob("factory-verify", localMarker)
		st := localState(localRepo(), job)
		st.Factory = map[string]FactoryResolution{}
		cfg := disableVerifyCfg(nil)

		plan := PlanLocal(cfg, st, localOpts(nil))
		c := changeFor(t, plan, ResourceCron, "factory-verify")
		if c.Action != ActionUpdate || c.NeedsConfirmation || !slices.Equal(fieldNames(c), []string{"enabled"}) {
			t.Fatalf("change = %+v\n%s", c, plan.Text())
		}
		req := cronUpdateFor(t, plan, job.GetId())
		assertDisableOnlyUpdate(t, req, job.GetId(), "", "")

		st2 := localState(localRepo(), applyCronUpdate(job, req))
		st2.Factory = map[string]FactoryResolution{}
		plan2 := PlanLocal(cfg, st2, localOpts(nil))
		if c2 := changeFor(t, plan2, ResourceCron, "factory-verify"); c2.Action != ActionUnchanged || plan2.HasWrites() {
			t.Fatalf("second plan not idempotent: %+v\n%s", c2, plan2.Text())
		}
	})

	t.Run("unknown factory stage still blocks even when enabled is false", func(t *testing.T) {
		st := localState(localRepo(), verifyJob("factory-verify", DefaultsMarker))
		st.Factory = map[string]FactoryResolution{
			"factory-verify": {Err: ErrUnknownFactoryStage},
		}
		plan := PlanLocal(disableVerifyCfg(nil), st, localOpts(nil))
		c := changeFor(t, plan, ResourceCron, "factory-verify")
		if c.Action != ActionSkip || c.Reason != ReasonUnknownStage || plan.HasWrites() {
			t.Fatalf("change = %+v writes=%d\n%s", c, len(plan.ops), plan.Text())
		}
	})

	t.Run("no live row with nil resolver skips with factory-unavailable", func(t *testing.T) {
		st := localState(localRepo())
		st.Factory = map[string]FactoryResolution{}
		plan := PlanLocal(disableVerifyCfg(nil), st, localOpts(nil))
		c := changeFor(t, plan, ResourceCron, "factory-verify")
		if c.Action != ActionSkip || c.Reason != ReasonFactoryUnavailable || plan.HasWrites() {
			t.Fatalf("change = %+v writes=%d\n%s", c, len(plan.ops), plan.Text())
		}
	})

	t.Run("no live row with resolver error skips with factory-unavailable", func(t *testing.T) {
		st := localState(localRepo())
		st.Factory = map[string]FactoryResolution{
			"factory-verify": {Err: errors.New("no agent available")},
		}
		plan := PlanLocal(disableVerifyCfg(nil), st, localOpts(nil))
		c := changeFor(t, plan, ResourceCron, "factory-verify")
		if c.Action != ActionSkip || c.Reason != ReasonFactoryUnavailable || c.Detail != "no agent available" || plan.HasWrites() {
			t.Fatalf("change = %+v writes=%d\n%s", c, len(plan.ops), plan.Text())
		}
	})

	t.Run("no live row with healthy resolver still creates disabled", func(t *testing.T) {
		st := localState(localRepo())
		st.Factory = map[string]FactoryResolution{
			"factory-verify": {Cron: resolvedVerify},
		}
		plan := PlanLocal(disableVerifyCfg(nil), st, localOpts(nil))
		c := changeFor(t, plan, ResourceCron, "factory-verify")
		if c.Action != ActionCreate || !c.NeedsConfirmation {
			t.Fatalf("change = %+v\n%s", c, plan.Text())
		}
		if len(plan.ops) != 1 || plan.ops[0].createCron == nil || plan.ops[0].createCron.GetIsEnabled() {
			t.Fatalf("ops = %+v", plan.ops)
		}
		if got := plan.ops[0].createCron; got.GetPrompt() != "/boss-verify" || got.GetGateCommand() != localVerifyGate {
			t.Fatalf("createCron = %+v", got)
		}
	})

	t.Run("no live row under host-free factory skips create-via-cli", func(t *testing.T) {
		st := localState(localRepo())
		st.Factory = map[string]FactoryResolution{
			"factory-verify": {Cron: resolvedVerify},
		}
		opts := localOpts(nil)
		opts.HostFreeFactory = true
		plan := PlanLocal(disableVerifyCfg(nil), st, opts)
		c := changeFor(t, plan, ResourceCron, "factory-verify")
		if c.Action != ActionSkip || c.Reason != ReasonCreateViaCLI || plan.HasWrites() {
			t.Fatalf("change = %+v writes=%d\n%s", c, len(plan.ops), plan.Text())
		}
	})
}

func TestPlanLocalDisabledFactoryCron(t *testing.T) {
	runDisabledFactoryCronTests(t)
}

func TestPlanLocalDisabledFactoryCron_ProjectConfig_AC270703(t *testing.T) {
	runDisabledFactoryCronTests(t)
}

func TestLocalPlanWithoutConfirmation(t *testing.T) {
	origin := "https://github.com/acme/widget"
	cfg := localCfg(func(c *Config) {
		c.Repo.IsTrusted = ptr(true)
		c.Repo.Settings = &RepoSettings{CanAutoRepair: ptr(false)}
		c.Crons = []Cron{
			{Name: "fresh", Prompt: ptr("/fresh"), Schedule: ptr("0 4 * * *")},
			{Name: "nightly", Prompt: ptr("/nightly --changed"), Schedule: ptr("0 3 * * *")},
			{Name: "scheduled", Prompt: ptr("/scheduled"), Schedule: ptr("0 5 * * *")},
			{Name: "factory-verify", FactoryStage: ptr("verify"), Enabled: ptr(false)},
		}
	})
	scheduledJob := &pb.CronJob{
		Id:        "c-scheduled",
		Name:      "scheduled",
		Prompt:    "/scheduled",
		Schedule:  "0 1 * * *",
		IsEnabled: true,
		ManagedBy: localMarker,
	}
	st := localState(localRepo(), nightlyJob(localMarker), scheduledJob, verifyJob("factory-verify", DefaultsMarker))
	st.Factory = map[string]FactoryResolution{}

	plan := PlanLocal(cfg, st, localOpts(nil))
	if !plan.NeedsConfirmation() {
		t.Fatalf("expected original plan to need confirmation:\n%s", plan.Text())
	}

	const why = "not confirmed when the repo was added"
	filtered := plan.WithoutConfirmation(why)

	if !plan.NeedsConfirmation() {
		t.Fatal("WithoutConfirmation mutated original plan")
	}
	if c := changeFor(t, plan, ResourceRepo, "repo.isTrusted"); c.Action != ActionUpdate || !c.NeedsConfirmation {
		t.Fatalf("original trust change mutated: %+v", c)
	}

	if filtered.NeedsConfirmation() {
		t.Fatalf("filtered plan still needs confirmation:\n%s", filtered.Text())
	}
	if !filtered.HasWrites() {
		t.Fatalf("filtered plan dropped non-confirmation writes:\n%s", filtered.Text())
	}
	for _, dropped := range []struct {
		res Resource
		id  string
	}{
		{ResourceRepo, "repo.isTrusted"},
		{ResourceCron, "fresh"},
		{ResourceCron, "nightly"},
	} {
		c := changeFor(t, filtered, dropped.res, dropped.id)
		if c.Action != ActionSkip || c.Reason != ReasonOverridden || c.Detail != why || c.Fields != nil || c.NeedsConfirmation {
			t.Fatalf("%s %q = %+v, want ReasonOverridden skip", dropped.res, dropped.id, c)
		}
	}

	if c := changeFor(t, filtered, ResourceRepo, origin); c.Action != ActionUpdate || c.NeedsConfirmation {
		t.Fatalf("repo settings change = %+v", c)
	}
	if c := changeFor(t, filtered, ResourceCron, "scheduled"); c.Action != ActionUpdate || c.NeedsConfirmation {
		t.Fatalf("scheduled cron change = %+v", c)
	}
	if c := changeFor(t, filtered, ResourceCron, "factory-verify"); c.Action != ActionAdopt || c.NeedsConfirmation {
		t.Fatalf("factory-verify change = %+v", c)
	}

	var opNames []string
	for _, op := range filtered.ops {
		opNames = append(opNames, op.name)
	}
	wantOps := []string{origin, "factory-verify", "scheduled"}
	if !slices.Equal(opNames, wantOps) {
		t.Fatalf("filtered ops = %v, want %v", opNames, wantOps)
	}
}
