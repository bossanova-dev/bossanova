package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// newTestServer returns a Server wired to a nil host (the host client is only
// used by run-path RPCs these tests do not exercise) and a default Runner.
// Tests that need the introspection store point it at a fixture DB afterwards
// (see withFixtureStore), so no runner Options are needed here.
func newTestServer(t *testing.T) *Server {
	t.Helper()
	return newServer(nil, zerolog.Nop())
}

// TestGetInfo pins the opencode plugin's identity and its single foundation
// user setting: name "opencode", the agent_runner capability, and a STRING
// "model" setting. This is the acceptance contract for BOS-433 — the daemon
// enumerates plugins by this Info, and the settings UI surfaces the model knob.
func TestGetInfo(t *testing.T) {
	s := newTestServer(t)
	resp, err := s.GetInfo(context.Background(), &bossanovav1.AgentRunnerServiceGetInfoRequest{})
	if err != nil {
		t.Fatalf("GetInfo: %v", err)
	}
	if resp.Info == nil {
		t.Fatal("Info nil")
	}
	if resp.Info.Name != "opencode" {
		t.Errorf("Info.Name = %q, want opencode", resp.Info.Name)
	}

	if !slices.Contains(resp.Info.Capabilities, "agent_runner") {
		t.Errorf("Capabilities = %v, want to contain agent_runner", resp.Info.Capabilities)
	}

	model := userSettingByKey(resp.Info.UserSettings, "model")
	if model == nil {
		t.Fatalf("user setting %q missing from GetInfo", "model")
	}
	if model.Type != bossanovav1.UserSettingType_USER_SETTING_TYPE_STRING {
		t.Errorf("model.Type = %v, want USER_SETTING_TYPE_STRING", model.Type)
	}
	if len(model.AllowedValues) != 0 {
		t.Errorf("model.AllowedValues = %v, want empty (string-typed setting)", model.AllowedValues)
	}
}

func TestBuildInteractiveCommand_Chat_AC560702(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name        string
		server      *Server
		req         *bossanovav1.BuildInteractiveCommandRequest
		wantArgv    []string
		wantSupport bossanovav1.AppendSystemPromptSupport
	}{
		{
			name:   "fresh launch carries context and prompt",
			server: newServer(nil, zerolog.Nop(), WithCLIVersion("1.18.4")),
			req: &bossanovav1.BuildInteractiveCommandRequest{
				SessionId:          "ses_fresh",
				AppendSystemPrompt: "boss context",
				InitialPrompt:      "implement the plan",
				Model:              "openai/gpt-5.5",
			},
			wantArgv:    []string{"opencode", "--auto", "--model", "openai/gpt-5.5", "--prompt", "<system-reminder>\nboss context\n</system-reminder>\n\nimplement the plan"},
			wantSupport: bossanovav1.AppendSystemPromptSupport_APPEND_SYSTEM_PROMPT_SUPPORT_IN_ARGV,
		},
		{
			name:   "command launch keeps slash command before context",
			server: newServer(nil, zerolog.Nop(), WithCLIVersion("1.18.4")),
			req: &bossanovav1.BuildInteractiveCommandRequest{
				AppendSystemPrompt: "boss context",
				InitialCommand:     "boss-repair watch",
			},
			wantArgv:    []string{"opencode", "--auto", "--prompt", "/boss-repair watch\n\n<system-reminder>\nboss context\n</system-reminder>"},
			wantSupport: bossanovav1.AppendSystemPromptSupport_APPEND_SYSTEM_PROMPT_SUPPORT_IN_ARGV,
		},
		{
			name:   "resume leaves the input to bossd and uses the legacy permission flag",
			server: newServer(nil, zerolog.Nop(), WithCLIVersion("1.17.11")),
			req: &bossanovav1.BuildInteractiveCommandRequest{
				SessionId:      "ses_resume",
				Resume:         true,
				InitialCommand: "boss-repair watch",
			},
			wantArgv:    []string{"opencode", "--session", "ses_resume", "--dangerously-skip-permissions"},
			wantSupport: bossanovav1.AppendSystemPromptSupport_APPEND_SYSTEM_PROMPT_SUPPORT_NONE,
		},
		{
			name:   "wake-only launch does not submit context",
			server: newServer(nil, zerolog.Nop(), WithCLIVersion("1.18.4")),
			req: &bossanovav1.BuildInteractiveCommandRequest{
				SessionId:          "ses_resume",
				Resume:             true,
				AppendSystemPrompt: "boss context",
			},
			wantArgv:    []string{"opencode", "--session", "ses_resume", "--auto"},
			wantSupport: bossanovav1.AppendSystemPromptSupport_APPEND_SYSTEM_PROMPT_SUPPORT_NONE,
		},
		{
			name:        "unparseable version keeps argv non-empty",
			server:      newServer(nil, zerolog.Nop(), WithCLIVersion("unknown")),
			req:         &bossanovav1.BuildInteractiveCommandRequest{},
			wantArgv:    []string{"opencode", "--dangerously-skip-permissions"},
			wantSupport: bossanovav1.AppendSystemPromptSupport_APPEND_SYSTEM_PROMPT_SUPPORT_NONE,
		},
		{
			name:   "empty request model uses plugin default",
			server: newServer(nil, zerolog.Nop(), WithCLIVersion("1.18.4"), WithModel("anthropic/claude-sonnet")),
			req:    &bossanovav1.BuildInteractiveCommandRequest{},
			wantArgv: []string{
				"opencode", "--auto", "--model", "anthropic/claude-sonnet",
			},
			wantSupport: bossanovav1.AppendSystemPromptSupport_APPEND_SYSTEM_PROMPT_SUPPORT_NONE,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := tt.server.BuildInteractiveCommand(ctx, tt.req)
			if err != nil {
				t.Fatalf("BuildInteractiveCommand: %v", err)
			}
			if !slices.Equal(resp.Argv, tt.wantArgv) {
				t.Errorf("Argv = %q, want %q", resp.Argv, tt.wantArgv)
			}
			if len(resp.Argv) == 0 {
				t.Error("Argv must never be empty")
			}
			if resp.ReadyMarker != "┃" {
				t.Errorf("ReadyMarker = %q, want %q", resp.ReadyMarker, "┃")
			}
			if resp.CommandPrefix != "/" {
				t.Errorf("CommandPrefix = %q, want /", resp.CommandPrefix)
			}
			hasInput := tt.req.GetInitialPrompt() != "" || tt.req.GetInitialCommand() != ""
			if resp.ConsumesInitialInput != (hasInput && !tt.req.GetResume()) {
				t.Errorf("ConsumesInitialInput = %v", resp.ConsumesInitialInput)
			}
			if resp.AppendSystemPromptSupport != tt.wantSupport {
				t.Errorf("AppendSystemPromptSupport = %v, want %v", resp.AppendSystemPromptSupport, tt.wantSupport)
			}
			assertAppendSystemPromptDeclarationMatchesArgv(t, tt.req, resp)
		})
	}
}

// With an input file and a login shell, the rendered --prompt value (context
// plus prompt) is written 0600 and read at exec time, not inlined into argv.
func TestBuildInteractiveCommandWritesRenderedPromptToFile(t *testing.T) {
	srv := newServer(nil, zerolog.Nop(), WithCLIVersion("1.18.4"), WithLoginShell("/bin/zsh"))
	path := filepath.Join(t.TempDir(), "ses.initial-input")
	req := &bossanovav1.BuildInteractiveCommandRequest{
		AppendSystemPrompt: "boss context",
		InitialPrompt:      "implement the plan",
		InitialInputPath:   path,
	}
	resp, err := srv.BuildInteractiveCommand(context.Background(), req)
	if err != nil {
		t.Fatalf("BuildInteractiveCommand: %v", err)
	}
	if !resp.GetConsumesInitialInput() {
		t.Fatal("ConsumesInitialInput = false, want true")
	}
	argv := resp.GetArgv()
	if got := argv[len(argv)-1]; got != "--prompt" {
		t.Fatalf("argv must end with --prompt so the file read is its value: %q", argv)
	}
	if !slices.Contains(argv, path) {
		t.Fatalf("argv must reference the input file: %q", argv)
	}
	for _, a := range argv {
		if strings.Contains(a, "implement the plan") {
			t.Fatalf("prompt must not be inlined: %q", argv)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("input file not written: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("input file mode = %o, want 600", perm)
	}
	if b, _ := os.ReadFile(path); string(b) != opencodeInitialInput(req) {
		t.Fatalf("input file = %q, want rendered %q", b, opencodeInitialInput(req))
	}
	if resp.GetAppendSystemPromptSupport() != bossanovav1.AppendSystemPromptSupport_APPEND_SYSTEM_PROMPT_SUPPORT_IN_ARGV {
		t.Fatalf("context still reaches the launch through the file; support = %v", resp.GetAppendSystemPromptSupport())
	}
}

// assertAppendSystemPromptDeclarationMatchesArgv pins the contract bossd relies
// on: IN_ARGV is true exactly when the returned --prompt argument contains the
// boss context. Checking only a table's expected enum would let argv and the
// declaration drift together without catching a dropped session context.
func assertAppendSystemPromptDeclarationMatchesArgv(t *testing.T, req *bossanovav1.BuildInteractiveCommandRequest, resp *bossanovav1.BuildInteractiveCommandResponse) {
	t.Helper()
	context := req.GetAppendSystemPrompt()
	carriesContext := false
	if context != "" {
		for i, arg := range resp.GetArgv() {
			if arg == "--prompt" && i+1 < len(resp.GetArgv()) && strings.Contains(resp.GetArgv()[i+1], context) {
				carriesContext = true
				break
			}
		}
	}
	claimed := resp.GetAppendSystemPromptSupport() == bossanovav1.AppendSystemPromptSupport_APPEND_SYSTEM_PROMPT_SUPPORT_IN_ARGV
	if carriesContext != claimed {
		t.Fatalf("append_system_prompt_support %v disagrees with argv %v (context carried = %v)",
			resp.GetAppendSystemPromptSupport(), resp.GetArgv(), carriesContext)
	}
}

func userSettingByKey(settings []*bossanovav1.UserSetting, key string) *bossanovav1.UserSetting {
	for _, us := range settings {
		if us.Key == key {
			return us
		}
	}
	return nil
}

// withFixtureStore points the server's introspection store at the vendored
// fixture DB (no subprocess / env probing) so the wired RPCs are exercised
// deterministically.
func withFixtureStore(t *testing.T, s *Server) {
	t.Helper()
	s.store = fixtureStore(t)
}

// TestIntrospectionRPCs_WiredToStore proves the four SQLite-backed RPCs return
// the store's values through the gRPC handler layer (request-field plumbing +
// response shapes), against the fixture DB.
func TestIntrospectionRPCs_WiredToStore(t *testing.T) {
	s := newTestServer(t)
	withFixtureStore(t, s)
	ctx := context.Background()

	title, err := s.GetChatTitle(ctx, &bossanovav1.GetChatTitleRequest{SessionId: "ses_fixturealpha00000000aa"})
	if err != nil {
		t.Fatalf("GetChatTitle: %v", err)
	}
	if !title.Supported {
		t.Error("GetChatTitle.Supported = false, want true")
	}
	if title.Title != "Fixture Alpha Session" {
		t.Errorf("GetChatTitle.Title = %q, want %q", title.Title, "Fixture Alpha Session")
	}
	if title.Explicit {
		t.Error("GetChatTitle.Explicit = true, want false")
	}

	exists, err := s.TranscriptExists(ctx, &bossanovav1.TranscriptExistsRequest{AgentSessionId: "ses_fixturebeta000000000bb"})
	if err != nil {
		t.Fatalf("TranscriptExists: %v", err)
	}
	if !exists.Exists {
		t.Error("TranscriptExists.Exists = false, want true")
	}

	lastUser, err := s.LastTurnIsUser(ctx, &bossanovav1.LastTurnIsUserRequest{AgentSessionId: "ses_fixturebeta000000000bb"})
	if err != nil {
		t.Fatalf("LastTurnIsUser: %v", err)
	}
	if !lastUser.IsUser {
		t.Error("LastTurnIsUser.IsUser = false, want true (beta ends with a user turn)")
	}

	resolved, err := s.ResolveInteractiveSessionID(ctx, &bossanovav1.ResolveInteractiveSessionIDRequest{WorkDir: "/tmp/bos435-fixture/shared"})
	if err != nil {
		t.Fatalf("ResolveInteractiveSessionID: %v", err)
	}
	if !resolved.Found || resolved.SessionId != "ses_fixtureshared_new0000dd" {
		t.Errorf("ResolveInteractiveSessionID = (%q, found=%v), want (ses_fixtureshared_new0000dd, true)",
			resolved.SessionId, resolved.Found)
	}
	if resolved.TranscriptPath != "" {
		t.Errorf("ResolveInteractiveSessionID.TranscriptPath = %q, want empty (opencode has no per-session file)", resolved.TranscriptPath)
	}
}

// TestIntrospectionRPCs_DegradeWhenNoDB proves the handlers never error and
// return zero-value payloads when the store cannot resolve a DB.
func TestIntrospectionRPCs_DegradeWhenNoDB(t *testing.T) {
	s := newTestServer(t)
	s.store = &opencodeStore{resolvePathFn: func() string { return "" }}
	ctx := context.Background()

	title, err := s.GetChatTitle(ctx, &bossanovav1.GetChatTitleRequest{SessionId: "ses_x"})
	if err != nil {
		t.Fatalf("GetChatTitle: %v", err)
	}
	if !title.Supported || title.Title != "" {
		t.Errorf("GetChatTitle = (supported=%v, title=%q), want (true, \"\")", title.Supported, title.Title)
	}

	exists, err := s.TranscriptExists(ctx, &bossanovav1.TranscriptExistsRequest{AgentSessionId: "ses_x"})
	if err != nil || exists.Exists {
		t.Errorf("TranscriptExists = (%v, err=%v), want (false, nil)", exists.GetExists(), err)
	}

	lastUser, err := s.LastTurnIsUser(ctx, &bossanovav1.LastTurnIsUserRequest{AgentSessionId: "ses_x"})
	if err != nil || lastUser.IsUser {
		t.Errorf("LastTurnIsUser = (%v, err=%v), want (false, nil)", lastUser.GetIsUser(), err)
	}

	resolved, err := s.ResolveInteractiveSessionID(ctx, &bossanovav1.ResolveInteractiveSessionIDRequest{WorkDir: "/tmp/x"})
	if err != nil || resolved.Found {
		t.Errorf("ResolveInteractiveSessionID = (found=%v, err=%v), want (false, nil)", resolved.GetFound(), err)
	}
}

// TestConstantRPCs pins the small remaining RPC surface: an empty (non-nil)
// dirty-files set, unsupported hook config, and a conservative no-question.
func TestConstantRPCs(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()

	dirty, err := s.ListIgnoredDirtyFiles(ctx, &bossanovav1.ListIgnoredDirtyFilesRequest{})
	if err != nil {
		t.Fatalf("ListIgnoredDirtyFiles: %v", err)
	}
	if dirty.Paths == nil {
		t.Fatal("ListIgnoredDirtyFiles.Paths = nil, want non-nil slice")
	}
	// The injected BOS-486 question hook is bossd-written, not agent-authored:
	// it MUST be filtered out of finalize's `git status` read or a run that
	// changed nothing looks like it produced an untracked file. Fatal, not
	// Error: the path assertion below indexes the slice.
	const wantIgnored = ".opencode/plugins/bossd-question.js"
	if !slices.Contains(dirty.Paths, wantIgnored) {
		t.Fatalf("ListIgnoredDirtyFiles.Paths = %v, want to contain %q", dirty.Paths, wantIgnored)
	}
	// The path must match what installQuestionHook actually writes, expressed
	// relative to the worktree — a drift here silently un-ignores the file.
	if got := questionHookPath("/wt"); got != "/wt/"+wantIgnored {
		t.Errorf("ignored path %q does not match the injected path %q", wantIgnored, got)
	}

	fin, err := s.ConfigureFinalizeHook(ctx, &bossanovav1.ConfigureFinalizeHookRequest{})
	if err != nil {
		t.Fatalf("ConfigureFinalizeHook: %v", err)
	}
	if fin.IsSupported {
		t.Error("ConfigureFinalizeHook.IsSupported = true, want false")
	}

	// RemoveAgentRunHook now reports supported: BOS-486 gave opencode a real
	// run-scoped hook to remove (the injected .opencode/plugins asset). Its
	// IsSupported is NOT a bossd routing flag — unlike ConfigureFinalizeHook's,
	// which is pinned false by TestConfigureFinalizeHookStaysUnsupported. It is
	// exercised against a real worktree in TestRemoveAgentRunHookDeletesAsset.
	rm, err := s.RemoveAgentRunHook(ctx, &bossanovav1.RemoveAgentRunHookRequest{})
	if err != nil {
		t.Fatalf("RemoveAgentRunHook: %v", err)
	}
	if !rm.IsSupported {
		t.Error("RemoveAgentRunHook.IsSupported = false, want true")
	}

	// HasQuestionPrompt stays false as a DELIBERATE decision rather than an
	// unimplemented stub: opencode is headless, so the pane-regex fallback this
	// RPC backs has nothing to scrape. The BOS-486 question signal reaches bossd
	// out-of-band, over the loopback receiver, not through here. Flipping this
	// to true means that has changed — re-read
	// docs/solutions/logic-errors/spike-opencode-question-signal-events-unreachable.md
	// before doing so.
	q, err := s.HasQuestionPrompt(ctx, &bossanovav1.HasQuestionPromptRequest{})
	if err != nil {
		t.Fatalf("HasQuestionPrompt: %v", err)
	}
	if q.HasPrompt {
		t.Error("HasQuestionPrompt.HasPrompt = true, want false")
	}
}
