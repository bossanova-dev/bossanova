package bossmcp

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// TestAccountTools drives each account tool, asserting args are forwarded to the
// Backend and the result is returned.
func TestAccountTools(t *testing.T) {
	cases := []struct {
		tool     string
		args     map[string]any
		backend  *fakeBackend
		sentinel string
	}{
		{
			tool: "list_accounts",
			args: map[string]any{"provider": "claude", "refresh": true},
			backend: &fakeBackend{listAccounts: func(_ context.Context, provider string, refresh bool) ([]*pb.AgentAccount, error) {
				if provider != "claude" {
					t.Errorf("list_accounts provider not forwarded: %q", provider)
				}
				if !refresh {
					t.Errorf("list_accounts refresh not forwarded")
				}
				return []*pb.AgentAccount{{Id: "acct-la", Usage: &pb.UsageSnapshot{Util_5H: 0.75, Status: "limited"}}}, nil
			}},
			sentinel: "util_5h",
		},
		{
			tool: "add_account",
			args: map[string]any{"provider": "claude", "label": "primary", "priority": 5},
			backend: &fakeBackend{addAccount: func(_ context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
				if req.GetProvider() != "claude" || req.GetLabel() != "primary" || req.GetPriority() != 5 {
					t.Errorf("add_account args not forwarded: %+v", req)
				}
				return &pb.AgentAccount{Id: "acct-aa"}, nil
			}},
			sentinel: "acct-aa",
		},
		{
			tool: "refresh_account",
			args: map[string]any{"id": "acct-1", "credential": "new-token", "test_after_save": true},
			backend: &fakeBackend{refreshAccount: func(_ context.Context, req *pb.RefreshAgentAccountRequest) (*pb.RefreshAgentAccountResponse, error) {
				if req.GetId() != "acct-1" || string(req.GetCredential()) != "new-token" || !req.GetTestAfterSave() {
					t.Errorf("refresh_account args not forwarded: %+v", req)
				}
				return &pb.RefreshAgentAccountResponse{Account: &pb.AgentAccount{Id: "acct-ra"}, Detail: "credential test passed"}, nil
			}},
			sentinel: "acct-ra",
		},
		{
			tool: "update_account",
			args: map[string]any{"id": "acct-1", "label": "renamed", "status": "disabled", "priority": 9, "allowed_models": []any{"opus", "sonnet"}},
			backend: &fakeBackend{updateAccount: func(_ context.Context, req *pb.UpdateAgentAccountRequest) (*pb.AgentAccount, error) {
				if req.GetId() != "acct-1" || req.GetLabel() != "renamed" || req.GetStatus() != "disabled" || req.GetPriority() != 9 {
					t.Errorf("update_account args not forwarded: %+v", req)
				}
				if len(req.GetAllowedModels()) != 2 || req.GetAllowedModels()[0] != "opus" {
					t.Errorf("update_account allowed_models not forwarded: %+v", req.GetAllowedModels())
				}
				return &pb.AgentAccount{Id: "acct-ua"}, nil
			}},
			sentinel: "acct-ua",
		},
		{
			tool: "test_account",
			args: map[string]any{"id": "acct-1"},
			backend: &fakeBackend{testAccount: func(_ context.Context, id string) (*pb.TestAgentAccountResponse, error) {
				if id != "acct-1" {
					t.Errorf("test_account id not forwarded: %q", id)
				}
				return &pb.TestAgentAccountResponse{Account: &pb.AgentAccount{Id: "acct-ta"}, Detail: "validated"}, nil
			}},
			sentinel: "acct-ta",
		},
		{
			tool: "remove_account",
			args: map[string]any{"id": "acct-1", "confirm": true},
			backend: &fakeBackend{removeAccount: func(_ context.Context, id string) error {
				if id != "acct-1" {
					t.Errorf("remove_account id not forwarded: %q", id)
				}
				return nil
			}},
			sentinel: "removed_account",
		},
	}

	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			cs := newConnectedClient(t, tc.backend, Options{})
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
			if err != nil {
				t.Fatalf("call %s: %v", tc.tool, err)
			}
			if res.IsError {
				t.Fatalf("%s returned error result: %s", tc.tool, textOf(t, res))
			}
			if got := textOf(t, res); !strings.Contains(got, tc.sentinel) {
				t.Errorf("%s result missing sentinel %q: %s", tc.tool, tc.sentinel, got)
			}
		})
	}
}

// TestRemoveAccountRequiresConfirm asserts remove_account refuses to run without
// confirm:true, like every other destructive tool.
func TestRemoveAccountRequiresConfirm(t *testing.T) {
	called := false
	backend := &fakeBackend{removeAccount: func(_ context.Context, _ string) error {
		called = true
		return nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "remove_account", Arguments: map[string]any{"id": "acct-1"}})
	if err != nil {
		t.Fatalf("call remove_account: %v", err)
	}
	if !res.IsError {
		t.Fatalf("expected error result when confirm omitted")
	}
	if called {
		t.Errorf("backend.RemoveAgentAccount must not be called without confirm:true")
	}
}

// TestAddAccountNeverEchoesCredential asserts the add_account response carries
// only metadata — never the inbound credential blob.
func TestAddAccountNeverEchoesCredential(t *testing.T) {
	secret := "super-secret-token-value"
	backend := &fakeBackend{addAccount: func(_ context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
		if string(req.GetCredential()) != secret {
			t.Errorf("add_account did not forward the credential to the backend")
		}
		return &pb.AgentAccount{Id: "acct-secure", Provider: "claude", Label: "primary"}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "add_account",
		Arguments: map[string]any{"provider": "claude", "label": "primary", "credential": secret},
	})
	if err != nil {
		t.Fatalf("call add_account: %v", err)
	}
	if res.IsError {
		t.Fatalf("add_account returned error: %s", textOf(t, res))
	}
	if got := textOf(t, res); strings.Contains(got, secret) {
		t.Fatalf("add_account response echoed the credential blob: %s", got)
	}
}

func TestRefreshAccountNeverEchoesCredential(t *testing.T) {
	secret := "super-secret-refresh-token"
	backend := &fakeBackend{refreshAccount: func(_ context.Context, req *pb.RefreshAgentAccountRequest) (*pb.RefreshAgentAccountResponse, error) {
		if string(req.GetCredential()) != secret {
			t.Errorf("refresh_account did not forward the credential to the backend")
		}
		return &pb.RefreshAgentAccountResponse{
			Account:      &pb.AgentAccount{Id: "acct-secure", Provider: "claude", Label: "primary"},
			LiveSmokeRan: true,
			Detail:       "credential test passed",
		}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "refresh_account",
		Arguments: map[string]any{"id": "acct-secure", "credential": secret, "test_after_save": true},
	})
	if err != nil {
		t.Fatalf("call refresh_account: %v", err)
	}
	if res.IsError {
		t.Fatalf("refresh_account returned error: %s", textOf(t, res))
	}
	if got := textOf(t, res); strings.Contains(got, secret) {
		t.Fatalf("refresh_account response echoed the credential blob: %s", got)
	}
}

// jsonFieldNames extracts the json field names declared on a struct type,
// skipping unexported/embedded protobuf bookkeeping fields (which carry no json
// tag).
func jsonFieldNames(t reflect.Type) []string {
	var names []string
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name == "" {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// TestAccountArgStructsMatchProto enforces the BOS-99 capability-parity lesson:
// each account tool's typed arg struct maps 1:1 onto its proto request fields.
func TestAccountArgStructsMatchProto(t *testing.T) {
	cases := []struct {
		name string
		args reflect.Type
		req  reflect.Type
		// assembled are arg fields that build the credential instead of
		// mapping onto a proto field.
		assembled []string
	}{
		{"add_account", reflect.TypeOf(AddAgentAccountArgs{}), reflect.TypeOf(pb.AddAgentAccountRequest{}), []string{"auth_scheme", "base_url", "model_map", "upstream"}},
		{"refresh_account", reflect.TypeOf(RefreshAgentAccountArgs{}), reflect.TypeOf(pb.RefreshAgentAccountRequest{}), nil},
		{"update_account", reflect.TypeOf(UpdateAgentAccountArgs{}), reflect.TypeOf(pb.UpdateAgentAccountRequest{}), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			argFields := jsonFieldNames(tc.args)
			reqFields := append(jsonFieldNames(tc.req), tc.assembled...)
			sort.Strings(reqFields)
			if !reflect.DeepEqual(argFields, reqFields) {
				t.Errorf("%s arg/proto field mismatch:\n  args: %v\n  proto: %v", tc.name, argFields, reqFields)
			}
		})
	}
}

func TestAccountToolsAntigravity(t *testing.T) {
	t.Run("list_accounts forwards antigravity provider", func(t *testing.T) {
		var gotProvider string
		var gotRefresh bool
		backend := &fakeBackend{listAccounts: func(_ context.Context, provider string, refresh bool) ([]*pb.AgentAccount, error) {
			gotProvider = provider
			gotRefresh = refresh
			return []*pb.AgentAccount{{Id: "acct-ag-1", Provider: "antigravity", Label: "work"}}, nil
		}}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "list_accounts",
			Arguments: map[string]any{"provider": "antigravity", "refresh": true},
		})
		if err != nil {
			t.Fatalf("call list_accounts: %v", err)
		}
		if res.IsError {
			t.Fatalf("list_accounts returned error: %s", textOf(t, res))
		}
		if gotProvider != "antigravity" || !gotRefresh {
			t.Errorf("list_accounts forwarded (%q, %v), want (%q, true)", gotProvider, gotRefresh, "antigravity")
		}
		if got := textOf(t, res); !strings.Contains(got, "acct-ag-1") {
			t.Errorf("list_accounts result missing account id: %s", got)
		}
	})

	t.Run("add_account forwards antigravity credential without echoing it", func(t *testing.T) {
		tokenJSON := `{"access_token":"ag-secret-access","refresh_token":"ag-secret-refresh"}`
		var gotReq *pb.AddAgentAccountRequest
		backend := &fakeBackend{addAccount: func(_ context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
			gotReq = req
			return &pb.AgentAccount{Id: "acct-ag-2", Provider: "antigravity", Label: "work"}, nil
		}}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "add_account",
			Arguments: map[string]any{
				"provider":   "antigravity",
				"label":      "work",
				"priority":   2,
				"credential": tokenJSON,
			},
		})
		if err != nil {
			t.Fatalf("call add_account: %v", err)
		}
		if res.IsError {
			t.Fatalf("add_account returned error: %s", textOf(t, res))
		}
		if gotReq == nil || gotReq.GetProvider() != "antigravity" || gotReq.GetLabel() != "work" || gotReq.GetPriority() != 2 || string(gotReq.GetCredential()) != tokenJSON {
			t.Errorf("add_account forwarded unexpected request: %+v", gotReq)
		}
		got := textOf(t, res)
		if !strings.Contains(got, "acct-ag-2") {
			t.Errorf("add_account result missing account id: %s", got)
		}
		if strings.Contains(got, "ag-secret-access") || strings.Contains(got, "ag-secret-refresh") {
			t.Fatalf("add_account response echoed the antigravity credential: %s", got)
		}
	})
}

func TestAccountToolSchemasExposeAntigravity(t *testing.T) {
	cs := newConnectedClient(t, &fakeBackend{}, Options{})
	listRes, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	byName := make(map[string]*mcp.Tool, len(listRes.Tools))
	for _, tool := range listRes.Tools {
		byName[tool.Name] = tool
	}

	for _, toolName := range []string{"add_account", "list_accounts"} {
		tool, ok := byName[toolName]
		if !ok {
			t.Fatalf("tool %q not registered", toolName)
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal %s input schema: %v", toolName, err)
		}
		var schema struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatalf("unmarshal %s input schema: %v", toolName, err)
		}
		providerProp, ok := schema.Properties["provider"]
		if !ok {
			t.Fatalf("%s schema missing provider property: %s", toolName, raw)
		}
		for _, want := range []string{"antigravity", "claude", "codex"} {
			if !strings.Contains(providerProp.Description, want) {
				t.Errorf("%s provider schema missing %q: %q", toolName, want, providerProp.Description)
			}
		}
		if toolName == "add_account" {
			credProp, ok := schema.Properties["credential"]
			if !ok {
				t.Fatalf("add_account schema missing credential property: %s", raw)
			}
			if !strings.Contains(credProp.Description, "antigravity-oauth-token") {
				t.Errorf("add_account credential schema missing antigravity-oauth-token: %q", credProp.Description)
			}
		}
	}
}
