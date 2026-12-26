package upstream

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/gatecmd"
	"github.com/recurser/bossalib/linearurl"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/adapter/proofenv"
	"github.com/recurser/bossd/internal/adapter/reposecrets/reposecretstest"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/rs/zerolog"
)

const gateTestLinearKey = "lin_api_gate_test"

// gateFixture is a registered repo whose local clone is a temp dir, plus a
// runner over it. probeDir is outside the repo: gates drop evidence there.
type gateFixture struct {
	runner   *TriggerGateRunner
	repos    *db.SQLiteRepoStore
	repoID   string
	repoDir  string
	probeDir string
}

func newGateFixture(t *testing.T) *gateFixture {
	t.Helper()
	sqlDB := dbtest.New(t)
	repos := db.NewRepoStore(sqlDB)
	repoDir := t.TempDir()
	repo, err := repos.Create(context.Background(), db.CreateRepoParams{
		DisplayName:       "widgets",
		LocalPath:         repoDir,
		OriginURL:         triggerTestOrigin,
		DefaultBaseBranch: "main",
		WorktreeBaseDir:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	key := gateTestLinearKey
	if _, err := repos.Update(context.Background(), repo.ID, db.UpdateRepoParams{LinearAPIKey: &key}); err != nil {
		t.Fatalf("set linear key: %v", err)
	}
	probeDir := t.TempDir()
	// Scripts find the probe dir through the inherited environment.
	t.Setenv("GATE_TEST_PROBE", probeDir)
	return &gateFixture{
		runner:   &TriggerGateRunner{Repos: repos, ProofEnv: proofenv.NewNoop(), GateEnv: func(r ProofResolver, repo *models.Repo) (string, []string) { return proofenv.GateEnvFor(r, repo) }, Logger: zerolog.Nop()},
		repos:    repos,
		repoID:   repo.ID,
		repoDir:  repoDir,
		probeDir: probeDir,
	}
}

// writeScript writes an executable (mode 0o755) or plain file under dir.
func writeScript(t *testing.T, dir, rel, body string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), mode); err != nil {
		t.Fatal(err)
	}
}

// ranMarker is the script body that records it ran; ran reports whether it did.
const ranMarker = `touch "$GATE_TEST_PROBE/ran"`

func (f *gateFixture) ran() bool {
	_, err := os.Stat(filepath.Join(f.probeDir, "ran"))
	return err == nil
}

func gateCmd(gateCommand string) *pb.RunTriggerGateCommand {
	return &pb.RunTriggerGateCommand{
		InvocationId:   "inv-gate",
		TriggerId:      "trg-gate",
		RepoOriginUrl:  triggerTestOrigin,
		GateCommand:    gateCommand,
		TimeoutSeconds: 10,
		InputJson:      `{"action":"opened","number":7}`,
	}
}

func TestTriggerGateRunner_Verdicts(t *testing.T) {
	tests := []struct {
		name        string
		command     string
		script      string // relative path to write; "" writes nothing
		body        string
		mode        os.FileMode
		timeout     int32
		wantVerdict pb.TriggerGateVerdict
		wantFailure gatecmd.FailureKind
		wantExit    int32
	}{
		{
			name: "script exit 0 passes", command: "./scripts/gate.sh", script: "scripts/gate.sh", mode: 0o755,
			body:        `[ "$(cat)" = '{"action":"opened","number":7}' ] || exit 3`,
			wantVerdict: pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_PASSED,
			wantFailure: gatecmd.FailureNone, wantExit: 0,
		},
		{
			name:        "shell command reads stdin and passes",
			command:     `grep -q '"action":"opened"' && test -n "$BOSS_TRIGGER_ID"`,
			wantVerdict: pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_PASSED,
			wantFailure: gatecmd.FailureNone, wantExit: 0,
		},
		{
			name: "script exit 1 blocks", command: "./scripts/gate.sh", script: "scripts/gate.sh", mode: 0o755, body: "exit 1",
			wantVerdict: pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_BLOCKED,
			wantFailure: gatecmd.FailureNonZeroExit, wantExit: 1,
		},
		{
			name: "shell command exit 1 blocks", command: `grep -q '"action":"closed"'`,
			wantVerdict: pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_BLOCKED,
			wantFailure: gatecmd.FailureNonZeroExit, wantExit: 1,
		},
		{
			name: "timeout could not run", command: "./scripts/gate.sh", script: "scripts/gate.sh", mode: 0o755, body: "exec sleep 30", timeout: 1,
			wantVerdict: pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_COULD_NOT_RUN,
			wantFailure: gatecmd.FailureTimeout, wantExit: -1,
		},
		{
			name: "missing script could not run", command: "./scripts/gate.sh",
			wantVerdict: pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_COULD_NOT_RUN,
			wantFailure: gatecmd.FailureCommandNotFound, wantExit: -1,
		},
		{
			name: "missing shell command could not run", command: "no-such-gate-command-bos1467",
			wantVerdict: pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_COULD_NOT_RUN,
			wantFailure: gatecmd.FailureCommandNotFound, wantExit: 127,
		},
		{
			name: "non-executable script could not run", command: "./scripts/gate.sh", script: "scripts/gate.sh", mode: 0o644, body: "exit 0",
			wantVerdict: pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_COULD_NOT_RUN,
			wantFailure: gatecmd.FailureNotExecutable, wantExit: -1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newGateFixture(t)
			if tc.script != "" {
				writeScript(t, fx.repoDir, tc.script, tc.body, tc.mode)
			}
			cmd := gateCmd(tc.command)
			if tc.timeout != 0 {
				cmd.TimeoutSeconds = tc.timeout
			}
			res, code, err := fx.runner.Run(context.Background(), cmd)
			if err != nil {
				t.Fatalf("Run error = %v (code %v), want a verdict", err, code)
			}
			if res.GetVerdict() != tc.wantVerdict {
				t.Fatalf("verdict = %v, want %v (%+v)", res.GetVerdict(), tc.wantVerdict, res)
			}
			if res.GetFailureKind() != tc.wantFailure.String() {
				t.Fatalf("failure_kind = %q, want %q", res.GetFailureKind(), tc.wantFailure.String())
			}
			if res.GetExitCode() != tc.wantExit {
				t.Fatalf("exit_code = %d, want %d", res.GetExitCode(), tc.wantExit)
			}
		})
	}
}

// TestTriggerGateRunner_Output pins that the reply carries the command's
// combined output for the invocation record, capped to its last 4 KiB.
func TestTriggerGateRunner_Output(t *testing.T) {
	fx := newGateFixture(t)
	res, _, err := fx.runner.Run(context.Background(), gateCmd(`echo "not opened"; echo oops >&2; exit 1`))
	if err != nil || res.GetVerdict() != pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_BLOCKED {
		t.Fatalf("Run = %+v, %v; want BLOCKED", res, err)
	}
	if got := res.GetOutput(); got != "not opened\noops\n" {
		t.Fatalf("output = %q, want the combined stdout and stderr", got)
	}

	res, _, err = fx.runner.Run(context.Background(), gateCmd(`head -c 5000 /dev/zero | tr '\0' x; echo; echo tail-line`))
	if err != nil {
		t.Fatalf("Run error = %v", err)
	}
	got := res.GetOutput()
	if !strings.HasPrefix(got, "[truncated ") || !strings.HasSuffix(got, "tail-line\n") {
		t.Fatalf("output = %.60q…, want a truncation marker and the tail", got)
	}
	if body := got[strings.Index(got, "\n")+1:]; len(body) != maxGateOutput {
		t.Fatalf("kept %d bytes of output, want %d", len(body), maxGateOutput)
	}
}

func TestTriggerGateRunner_CommandErrors(t *testing.T) {
	t.Run("unknown repo origin is not found", func(t *testing.T) {
		fx := newGateFixture(t)
		cmd := gateCmd(ranMarker)
		cmd.RepoOriginUrl = "https://github.com/acme/elsewhere.git"
		_, code, err := fx.runner.Run(context.Background(), cmd)
		if err == nil || code != pb.CommandResult_ERROR_CODE_NOT_FOUND {
			t.Fatalf("code=%v err=%v, want NOT_FOUND", code, err)
		}
		if fx.ran() {
			t.Fatal("a gate ran for an unregistered repo")
		}
	})

	t.Run("blank fields are invalid", func(t *testing.T) {
		fx := newGateFixture(t)
		for _, mutate := range []func(*pb.RunTriggerGateCommand){
			func(c *pb.RunTriggerGateCommand) { c.InvocationId = " " },
			func(c *pb.RunTriggerGateCommand) { c.TriggerId = "" },
			func(c *pb.RunTriggerGateCommand) { c.RepoOriginUrl = "" },
			func(c *pb.RunTriggerGateCommand) { c.GateCommand = " \t" },
		} {
			cmd := gateCmd(ranMarker)
			mutate(cmd)
			if _, code, err := fx.runner.Run(context.Background(), cmd); err == nil || code != pb.CommandResult_ERROR_CODE_INVALID_ARGUMENT {
				t.Fatalf("code=%v err=%v, want INVALID_ARGUMENT for %+v", code, err, cmd)
			}
		}
		if fx.ran() {
			t.Fatal("a gate ran despite an invalid command")
		}
	})

	t.Run("unwired adapter fails rather than dropping the command", func(t *testing.T) {
		if _, _, err := (&CommandHandlerAdapter{}).RunTriggerGate(context.Background(), gateCmd("true")); err == nil {
			t.Fatal("expected an error from an adapter with no gate runner")
		}
	})
}

// TestTriggerGateRunner_Environment pins what a gate command sees: the trigger
// ids, the repo dir and the repo's Linear key, and none of the proof upload
// variables — even when the daemon's own environment and proof overlay carry
// them.
func TestTriggerGateRunner_Environment(t *testing.T) {
	fx := newGateFixture(t)
	for _, name := range []string{
		proofenv.EnvCloudflareAPIToken, proofenv.EnvR2Bucket,
		proofenv.EnvPublicBaseURL, proofenv.EnvCloudflareAccountID,
	} {
		t.Setenv(name, "ambient-"+name)
	}
	fx.runner.ProofEnv = proofenv.StaticResolver{Env: map[string]string{
		proofenv.EnvCloudflareAPIToken: "overlay-upload-token",
		proofenv.EnvR2Bucket:           "overlay-bucket",
	}}
	res, _, err := fx.runner.Run(context.Background(), gateCmd(`env > "$GATE_TEST_PROBE/env"`))
	if err != nil || res.GetVerdict() != pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_PASSED {
		t.Fatalf("Run = %+v, %v; want PASSED", res, err)
	}
	raw, err := os.ReadFile(filepath.Join(fx.probeDir, "env"))
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			env[k] = v
		}
	}
	for name, want := range map[string]string{
		envTriggerID:           "trg-gate",
		envTriggerInvocationID: "inv-gate",
		"REPO_DIR":             fx.repoDir,
		"LINEAR_API_KEY":       gateTestLinearKey,
	} {
		if got := env[name]; got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{
		proofenv.EnvCloudflareAPIToken, proofenv.EnvR2Bucket,
		proofenv.EnvPublicBaseURL, proofenv.EnvCloudflareAccountID,
	} {
		if v, ok := env[name]; ok {
			t.Errorf("gate saw proof variable %s=%q", name, v)
		}
	}
}

// TestTriggerGateRunner_ProofKeyOnlyForTrustedRepo pins BOS-1562 for trigger
// gates: an untrusted repo's gate sees no PROOF_ANTHROPIC_API_KEY — neither the
// overlay's nor an ambient one — and the same gate sees the overlay key once
// the repo is trusted.
func TestTriggerGateRunner_ProofKeyOnlyForTrustedRepo(t *testing.T) {
	fx := newGateFixture(t)
	t.Setenv(proofenv.EnvAnthropicAPIKey, "ambient-proof-key")
	fx.runner.ProofEnv = proofenv.StaticResolver{Env: map[string]string{
		proofenv.EnvAnthropicAPIKey: "overlay-proof-key",
	}}
	probe := gateCmd(`echo "[${PROOF_ANTHROPIC_API_KEY-unset}]" > "$GATE_TEST_PROBE/proof"`)
	readProbe := func() string {
		t.Helper()
		res, _, err := fx.runner.Run(context.Background(), probe)
		if err != nil || res.GetVerdict() != pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_PASSED {
			t.Fatalf("Run = %+v, %v; want PASSED", res, err)
		}
		raw, err := os.ReadFile(filepath.Join(fx.probeDir, "proof"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(raw))
	}

	if got := readProbe(); got != "[unset]" {
		t.Errorf("untrusted repo gate PROOF_ANTHROPIC_API_KEY = %s, want unset", got)
	}

	trusted := true
	if _, err := fx.repos.Update(context.Background(), fx.repoID, db.UpdateRepoParams{IsTrusted: &trusted}); err != nil {
		t.Fatalf("trust repo: %v", err)
	}
	if got := readProbe(); got != "[overlay-proof-key]" {
		t.Errorf("trusted repo gate PROOF_ANTHROPIC_API_KEY = %s, want the overlay key", got)
	}
}

func TestRunTriggerGateLinearEndpoint(t *testing.T) {
	const (
		repoURL   = "https://issues.so/graphql"
		daemonURL = "https://daemon.example/graphql"
		valid     = `{"trackerConfig":{"linear":{"apiUrl":"` + repoURL + `"}}}`
		invalid   = `{"trackerConfig":{"linear":{"apiUrl":"http://issues.so/graphql"}}}`
	)
	tests := []struct {
		name      string
		trusted   bool
		config    string
		daemonURL string
		want      string
	}{
		{name: "trusted and valid", trusted: true, config: valid, want: "[" + gateTestLinearKey + "][" + repoURL + "]"},
		{
			name: "the daemon's own value wins", trusted: true, config: valid, daemonURL: daemonURL,
			want: "[" + gateTestLinearKey + "][" + daemonURL + "]",
		},
		{name: "untrusted and declared", config: valid, want: "[][]"},
		{name: "trusted and invalid", trusted: true, config: invalid, want: "[][]"},
		{name: "undeclared", want: "[" + gateTestLinearKey + "][]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newGateFixture(t)
			t.Setenv(linearurl.EnvVar, tt.daemonURL)
			t.Setenv("LINEAR_API_KEY", "daemon-key")
			if tt.config != "" {
				if err := os.WriteFile(filepath.Join(fx.repoDir, ".boss-skills.json"), []byte(tt.config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := fx.repos.Update(context.Background(), fx.repoID, db.UpdateRepoParams{IsTrusted: &tt.trusted}); err != nil {
				t.Fatalf("set trust: %v", err)
			}

			res, _, err := fx.runner.Run(context.Background(),
				gateCmd(`echo "[${LINEAR_API_KEY-unset}][$LINEAR_API_ENDPOINT]"`))

			if err != nil || res.GetVerdict() != pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_PASSED {
				t.Fatalf("Run = %+v, %v; want PASSED", res, err)
			}
			if got := strings.TrimSpace(res.GetOutput()); got != tt.want {
				t.Fatalf("gate saw %s, want %s", got, tt.want)
			}
		})
	}
}

func TestRunTriggerGate_WithholdsNamedKeys(t *testing.T) {
	t.Setenv("ISSUES_LINEAR_API_KEY", "ambient-issues")
	f := newGateFixture(t)
	if err := os.WriteFile(filepath.Join(f.repoDir, ".boss-skills.json"), []byte(`{"trackerConfig":{"linear":{"apiUrl":"https://issues.so/graphql"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f.repos = db.NewRepoStore(dbtest.New(t), db.WithRepoSecrets(reposecretstest.NewStore(reposecretstest.NewRing())))
	f.runner.Repos = f.repos
	repo, err := f.repos.Create(t.Context(), db.CreateRepoParams{DisplayName: "widgets", LocalPath: f.repoDir, OriginURL: triggerTestOrigin, DefaultBaseBranch: "main", WorktreeBaseDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		trusted bool
		want    string
	}{{false, "[]"}, {true, "[fake-issues]"}} {
		if _, err := f.repos.Update(t.Context(), repo.ID, db.UpdateRepoParams{IsTrusted: &tc.trusted, TrackerKeys: map[string]string{"ISSUES_LINEAR_API_KEY": "fake-issues"}}); err != nil {
			t.Fatal(err)
		}
		res, _, err := f.runner.Run(t.Context(), gateCmd(`echo "[${ISSUES_LINEAR_API_KEY-unset}]"`))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(res.GetOutput()); got != tc.want {
			t.Errorf("trusted=%t: gate saw %s, want %s", tc.trusted, got, tc.want)
		}
	}
}

func TestTriggerGateTimeout(t *testing.T) {
	for _, tc := range []struct {
		seconds int32
		want    time.Duration
	}{
		{0, gatecmd.DefaultTimeout},
		{-5, time.Second},
		{1, time.Second},
		{45, 45 * time.Second},
		{300, 300 * time.Second},
		{3600, maxTriggerGateTimeout},
	} {
		if got := triggerGateTimeout(tc.seconds); got != tc.want {
			t.Errorf("triggerGateTimeout(%d) = %v, want %v", tc.seconds, got, tc.want)
		}
	}
}

// TestRunTriggerGateDispatch runs a real gate command through the whole daemon chain
// — command reader, async dispatch, adapter, runner, gatecmd — and checks the
// reply on the outbound stream.
func TestRunTriggerGateDispatch(t *testing.T) {
	fx := newGateFixture(t)
	client := newDispatcherClient(&CommandHandlerAdapter{TriggerGates: fx.runner}, nil, nil)
	client.targetObjects = dispatcherTargetFixture{repoID: fx.repoID}
	out := make(chan *pb.DaemonEvent, 2)

	client.handleCommand(context.Background(), &pb.OrchestratorCommand{
		CommandId: "gate-1",
		Cmd:       &pb.OrchestratorCommand_RunTriggerGate{RunTriggerGate: gateCmd("echo nope; exit 1")},
	}, out)
	r := recvEvent(t, out).GetResult()
	if r.GetCommandId() != "gate-1" || !r.GetOk() {
		t.Fatalf("result = %+v, want ok for gate-1", r)
	}
	if got := r.GetRunTriggerGate(); got.GetVerdict() != pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_BLOCKED || got.GetExitCode() != 1 || got.GetOutput() != "nope\n" {
		t.Fatalf("payload = %+v, want BLOCKED with exit 1 and its output", got)
	}

	client.handleCommand(context.Background(), &pb.OrchestratorCommand{
		CommandId: "gate-2",
		Cmd:       &pb.OrchestratorCommand_RunTriggerGate{RunTriggerGate: gateCmd("")},
	}, out)
	r = recvEvent(t, out).GetResult()
	if r.GetOk() || r.GetErrorCode() != pb.CommandResult_ERROR_CODE_INVALID_ARGUMENT {
		t.Fatalf("result = %+v, want ok=false with INVALID_ARGUMENT", r)
	}
}

// TestRunTriggerGateDoesNotBlockReader proves the dispatcher runs the gate
// asynchronously: a gate still running toward its timeout must not wedge the
// single-threaded command reader, so a command sent right behind it (and, by
// the same token, the heartbeat that loop services) completes first.
func TestRunTriggerGateDoesNotBlockReader(t *testing.T) {
	release := make(chan struct{})
	fake := &fakeCommandHandler{
		session:    &pb.Session{Id: "s1"},
		gateBlock:  release,
		gateResult: &pb.RunTriggerGateResult{Verdict: pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_PASSED},
	}
	client := newDispatcherClient(fake, nil, nil)
	out := make(chan *pb.DaemonEvent, 4)
	ctx := context.Background()

	client.handleCommand(ctx, &pb.OrchestratorCommand{
		CommandId: "slow-gate",
		Cmd:       &pb.OrchestratorCommand_RunTriggerGate{RunTriggerGate: gateCmd("true")},
	}, out)
	client.handleCommand(ctx, &pb.OrchestratorCommand{
		CommandId: "fast",
		Cmd:       &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "s1"}},
	}, out)

	ev := recvEvent(t, out)
	if got := ev.GetResult().GetCommandId(); got != "fast" {
		t.Fatalf("expected fast command result first, got %q (the gate wedged the reader)", got)
	}

	close(release)
	ev = recvEvent(t, out)
	if got := ev.GetResult().GetCommandId(); got != "slow-gate" {
		t.Fatalf("expected the gate result after release, got %q", got)
	}
	if got := ev.GetResult().GetRunTriggerGate().GetVerdict(); got != pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_PASSED {
		t.Fatalf("gate payload verdict = %v, want PASSED", got)
	}
}

func TestGateOutputTail(t *testing.T) {
	tests := []struct {
		name string
		out  string
		max  int
		want string
	}{
		{name: "empty", out: "", max: 4, want: ""},
		{name: "under the cap", out: "abc", max: 4, want: "abc"},
		{name: "at the cap", out: "abcd", max: 4, want: "abcd"},
		{name: "over the cap keeps the tail", out: "abcdefgh", max: 3, want: "[truncated 5 bytes]\nfgh"},
		// "é" is two bytes; a cut landing on its continuation byte moves past it.
		{name: "never starts mid-rune", out: "xé12", max: 3, want: "[truncated 3 bytes]\n12"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := gateOutputTail([]byte(tc.out), tc.max); got != tc.want {
				t.Fatalf("gateOutputTail(%q, %d) = %q, want %q", tc.out, tc.max, got, tc.want)
			}
		})
	}
}

func TestRunTriggerGate_PassesTrackerKeys(t *testing.T) {
	t.Setenv("OTHER_LINEAR_API_KEY", "ambient-other")
	f := newGateFixture(t)
	f.repos = db.NewRepoStore(dbtest.New(t), db.WithRepoSecrets(reposecretstest.NewStore(reposecretstest.NewRing())))
	f.runner.Repos = f.repos
	repo, err := f.repos.Create(t.Context(), db.CreateRepoParams{DisplayName: "widgets", LocalPath: f.repoDir, OriginURL: triggerTestOrigin, DefaultBaseBranch: "main", WorktreeBaseDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.repos.Update(t.Context(), repo.ID, db.UpdateRepoParams{TrackerKeys: map[string]string{"ISSUES_LINEAR_API_KEY": "fake-issues"}}); err != nil {
		t.Fatal(err)
	}
	res, _, err := f.runner.Run(t.Context(), &pb.RunTriggerGateCommand{
		InvocationId: "inv", TriggerId: "trig", RepoOriginUrl: triggerTestOrigin,
		GateCommand: `[ "$ISSUES_LINEAR_API_KEY" = fake-issues ] && [ "$OTHER_LINEAR_API_KEY" = ambient-other ]`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.GetVerdict() != pb.TriggerGateVerdict_TRIGGER_GATE_VERDICT_PASSED {
		t.Fatalf("verdict = %v (exit %d), want passed", res.GetVerdict(), res.GetExitCode())
	}
}
