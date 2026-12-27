package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/rs/zerolog"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

const (
	chatID = "11111111-2222-4333-8444-555555555555"
	// fakeEnv makes the test binary act as an ACP agent.
	fakeEnv = "ACP_TEST_AGENT"
)

// TestMain lets the test binary stand in for the two others a chat needs: the
// client, which the plugin starts by its own path, and the agent.
func TestMain(m *testing.M) {
	switch {
	case os.Getenv(fakeEnv) != "" && len(os.Args) > 1 && os.Args[1] == "agent":
		os.Exit(serveFakeAgent())
	case len(os.Args) > 1 && (os.Args[1] == modeRun || os.Args[1] == modeProbe):
		if err := runClient(context.Background(), os.Args[1], os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func serveFakeAgent() int {
	a := &fakeAgent{}
	a.conn = acp.NewAgentSideConnection(a, os.Stdout, os.Stdin)
	<-a.conn.Done()
	return 0
}

// fakeAgent answers a prompt with what the prompt asks for.
type fakeAgent struct {
	acp.Agent
	conn *acp.AgentSideConnection
}

func (*fakeAgent) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{ProtocolVersion: acp.ProtocolVersionNumber, AgentCapabilities: acp.AgentCapabilities{LoadSession: false}}, nil
}

func fakeOptions() []acp.SessionConfigOption {
	option := func(id string, category acp.SessionConfigOptionCategory, values ...string) acp.SessionConfigOption {
		var choices acp.SessionConfigSelectOptionsUngrouped
		for _, v := range values {
			choices = append(choices, acp.SessionConfigSelectOption{Value: acp.SessionConfigValueId(v), Name: strings.ToUpper(v)})
		}
		return acp.SessionConfigOption{Select: &acp.SessionConfigOptionSelect{
			Id: acp.SessionConfigId(id), Name: id, Category: acp.Ptr(category), Type: "select",
			CurrentValue: acp.SessionConfigValueId(values[0]), Options: acp.SessionConfigSelectOptions{Ungrouped: &choices},
		}}
	}
	return []acp.SessionConfigOption{
		option("model", acp.SessionConfigOptionCategoryModel, "swift", "deep"),
		option("effort", acp.SessionConfigOptionCategoryThoughtLevel, "low", "high"),
	}
}

func (*fakeAgent) NewSession(context.Context, acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	if os.Getenv(fakeEnv) == "signed-out" {
		return acp.NewSessionResponse{}, acp.NewAuthRequired(nil)
	}
	return acp.NewSessionResponse{SessionId: "agents-own-id", ConfigOptions: fakeOptions()}, nil
}

func (a *fakeAgent) SetSessionConfigOption(ctx context.Context, p acp.SetSessionConfigOptionRequest) (acp.SetSessionConfigOptionResponse, error) {
	a.say(ctx, "", string(p.ValueId.ConfigId)+"="+string(p.ValueId.Value)+"\n")
	return acp.SetSessionConfigOptionResponse{ConfigOptions: fakeOptions()}, nil
}

func (a *fakeAgent) say(ctx context.Context, id, text string) {
	update := acp.UpdateAgentMessageText(text)
	if id != "" {
		update.AgentMessageChunk.MessageId = acp.Ptr(acp.MessageId(id))
	}
	_ = a.conn.SessionUpdate(ctx, acp.SessionNotification{SessionId: "agents-own-id", Update: update})
}

func (a *fakeAgent) Prompt(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
	text := p.Prompt[0].Text.Text
	switch {
	case strings.HasPrefix(text, "limit"):
		return acp.PromptResponse{}, &acp.RequestError{Code: -32003, Message: "Out of credit", Data: json.RawMessage(`{"resetsAt":"2026-12-28T09:00:00Z"}`)}
	case strings.HasPrefix(text, "run "):
		command := strings.TrimPrefix(text, "run ")
		raw, _ := json.Marshal(map[string]string{"command": command})
		call := acp.ToolCallUpdate{ToolCallId: "t1", Title: acp.PatchSet(command), Kind: acp.PatchSet(acp.ToolKindExecute), RawInput: acp.PatchSet(json.RawMessage(raw))}
		resp, err := a.conn.RequestPermission(ctx, acp.RequestPermissionRequest{SessionId: p.SessionId, ToolCall: call, Options: []acp.PermissionOption{
			{OptionId: "yes", Name: "Yes", Kind: acp.PermissionOptionKindAllowOnce},
			{OptionId: "no", Name: "No", Kind: acp.PermissionOptionKindRejectOnce},
		}})
		if err != nil {
			return acp.PromptResponse{}, err
		}
		answer := "cancelled"
		if resp.Outcome.Selected != nil {
			answer = string(resp.Outcome.Selected.OptionId)
		}
		a.say(ctx, "m1", answer)
	default:
		a.say(ctx, "m1", "You said: ")
		a.say(ctx, "m1", text)
	}
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn, Usage: &acp.Usage{InputTokens: 10, OutputTokens: 7, TotalTokens: 17}}, nil
}

func (*fakeAgent) CloseSession(context.Context, acp.CloseSessionRequest) (acp.CloseSessionResponse, error) {
	return acp.CloseSessionResponse{}, errors.ErrUnsupported
}

// newTestServer serves an agent that is this test binary. behaviour picks how
// it acts.
func newTestServer(t *testing.T, behaviour string) *Server {
	t.Helper()
	dir := t.TempDir()
	cfg := config{
		agent: state.Agent{Name: "fake-acp", DisplayName: "Fake Agent", Command: os.Args[0], Args: []string{"agent"}, Env: map[string]string{fakeEnv: behaviour}},
		dir:   state.Dir(dir),
	}
	if err := cfg.dir.SaveAgent(cfg.agent); err != nil {
		t.Fatal(err)
	}
	return newServer(zerolog.New(io.Discard), cfg)
}

// runTurn starts a run and waits for it to end.
func runTurn(t *testing.T, s *Server, req *bossanovav1.StartAgentRunRequest) *bossanovav1.AgentExitStatusResponse {
	t.Helper()
	req.WorkDir, req.LogPath, req.SessionId = t.TempDir(), filepath.Join(t.TempDir(), "run.log"), chatID
	resp, err := s.StartAgentRun(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	_ = s.runner.Wait(ctx, s.runner.runKey(resp.GetSessionId()))
	exit, err := s.ExitStatus(ctx, &bossanovav1.AgentExitStatusRequest{SessionId: resp.GetSessionId()})
	if err != nil || !exit.GetIsComplete() {
		t.Fatalf("exit = %v, %v", exit, err)
	}
	return exit
}

func paneCapture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "panes", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}
