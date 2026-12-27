package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// acpReply plays grok's ACP server: it reads one request line per reply line.
func acpReply(t *testing.T, replies string) Option {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("BOSS_TEST_ACP", filepath.Join(dir, "replies"))
	writeFile(t, filepath.Join(dir, "replies"), replies)
	return WithCommandFactory(fakeGrok(`while IFS= read -r reply <&3 && IFS= read -r _; do printf '%s\n' "$reply"; done 3< "$BOSS_TEST_ACP"`))
}

const acpInitialize = `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"_meta":{"modelState":{"currentModelId":"grok-4.6","availableModels":[` +
	`{"modelId":"grok-4.6","name":"Grok 4.6","description":"Best for coding","_meta":{"reasoningEffort":"high","reasoningEfforts":[{"value":"xhigh"},{"value":"high"},{"value":"low"}]}},` +
	`{"modelId":"grok-4.5","name":"Grok 4.5"}]}}}}` + "\n"

func TestListModels(t *testing.T) {
	s, _ := newTestServer(t, acpReply(t, acpInitialize))
	resp, err := s.ListModels(t.Context(), &bossanovav1.ListModelsRequest{})
	if err != nil || len(resp.GetModels()) != 2 {
		t.Fatalf("models = %v, %v; want two", resp.GetModels(), err)
	}
	want := &bossanovav1.AgentModel{
		Id: "grok-4.6", DisplayName: "Grok 4.6", Description: "Best for coding",
		SupportedEfforts: []string{"low", "high", "xhigh"}, DefaultEffort: "high", IsDefault: true,
	}
	if got := resp.GetModels()[0]; got.String() != want.String() {
		t.Errorf("model = %v\nwant %v", got, want)
	}
}

func TestProbeRateLimit(t *testing.T) {
	billing := `{"jsonrpc":"2.0","id":2,"result":{"result":{"config":{"creditUsagePercent":100,"currentPeriod":{"type":"USAGE_PERIOD_TYPE_WEEKLY","end":"2027-01-03T00:00:00Z"},` +
		`"onDemandCap":{"val":0},"onDemandUsed":{"val":0},"prepaidBalance":{"val":0}},"subscription_tier":"SuperGrok"}}}` + "\n"
	s, _ := newTestServer(t, acpReply(t, acpInitialize+billing))
	resp, err := s.ProbeRateLimit(t.Context(), &bossanovav1.ProbeRateLimitRequest{CredentialEnv: map[string]string{"GROK_AUTH_PATH": "/a"}})
	if err != nil {
		t.Fatal(err)
	}
	st := resp.GetStatus()
	if !st.GetLimited() || st.GetUtil_7D() != 1 || !st.GetReset_7D().AsTime().Equal(time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC)) || st.GetPlanTier() != "SuperGrok" {
		t.Errorf("status = %v; want a spent week", st)
	}
}

func TestProbeRateLimitFailsSafe(t *testing.T) {
	s, _ := newTestServer(t, WithCommandFactory(fakeGrok(`exit 1`)))
	resp, err := s.ProbeRateLimit(t.Context(), &bossanovav1.ProbeRateLimitRequest{CredentialEnv: map[string]string{"GROK_AUTH_PATH": "/a"}})
	if err != nil || resp.GetStatus().GetLimited() || resp.GetStatus().GetStatus() != bossanovav1.RateLimitPlanStatus_RATE_LIMIT_PLAN_STATUS_UNSUPPORTED {
		t.Errorf("status = %v, %v; want unsupported and not limited", resp.GetStatus(), err)
	}
}

func TestCheckLogin(t *testing.T) {
	in, out, unknown := bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_IN, bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_OUT, bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_UNKNOWN
	for line, want := range map[string]bossanovav1.AgentLoginStatus{
		"You are logged in with SuperGrok.":                     in,
		"You are using XAI_API_KEY.":                            in,
		"You are authenticated via deployment key.":             in,
		"You are not authenticated. Run grok login to sign in.": out,
		"Something new": unknown,
	} {
		s, _ := newTestServer(t, WithCommandFactory(fakeGrok(`echo '`+line+`'`)))
		resp, err := s.CheckLogin(t.Context(), &bossanovav1.CheckLoginRequest{})
		if err != nil || resp.GetStatus() != want || (resp.GetRemedy() != "") != (want == out) {
			t.Errorf("%q: %v, %v; want %v", line, resp, err, want)
		}
	}
}

func TestDescribeMCPSurface(t *testing.T) {
	script := `case "$2" in doctor) echo '{"servers":[
		{"name":"demo","source":".mcp.json","healthy":true,"checks":[]},
		{"name":"broken","source":"config","healthy":false,"checks":[{"label":"spawn failed","passed":false}]}]}'; exit 1;;
		list-tools) printf 'Tools for demo (2):\n- beta ()\n- alpha (Say it)\n';; esac`
	s, _ := newTestServer(t, WithCommandFactory(fakeGrok(script)))
	resp, err := s.DescribeMCPSurface(t.Context(), &bossanovav1.DescribeMCPSurfaceRequest{WorkDir: t.TempDir()})
	if err != nil || resp.GetProbeError() != "" || len(resp.GetServers()) != 2 {
		t.Fatalf("surface = %v, %v; want two servers", resp, err)
	}
	demo, broken := resp.GetServers()[0], resp.GetServers()[1]
	if got := demo.GetToolNames(); len(got) != 2 || got[0] != "demo__alpha" || demo.GetSource() != bossanovav1.MCPServerSource_MCP_SERVER_SOURCE_REPO_FILE {
		t.Errorf("demo = %v; want its two tools", demo)
	}
	if !broken.GetIsDeclared() || broken.GetToolCount() != 0 || broken.GetAuthStatus() != "spawn failed" {
		t.Errorf("broken = %v; want it declared with its failure", broken)
	}
}

func TestListRecentWorkDirs(t *testing.T) {
	s, home := newTestServer(t)
	at := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	for i, id := range []string{sessionA, sessionB} {
		summary := filepath.Join(installSession(t, home, id, ""), summaryFile)
		writeFile(t, summary, `{"info":{"cwd":"/src/app"}}`)
		if err := os.Chtimes(summary, at, at.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	resp, err := s.ListRecentWorkDirs(t.Context(), &bossanovav1.ListRecentWorkDirsRequest{})
	if err != nil || len(resp.GetWorkDirs()) != 1 {
		t.Fatalf("work dirs = %v, %v; want one", resp, err)
	}
	if got := resp.GetWorkDirs()[0]; got.GetPath() != "/src/app" || got.GetSessionCount() != 2 || !got.GetLastUsedAt().AsTime().Equal(at.Add(time.Hour)) {
		t.Errorf("work dir = %v; want /src/app with two sessions", got)
	}
}
