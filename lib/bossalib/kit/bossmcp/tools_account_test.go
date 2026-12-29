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
			backend: &fakeBackend{removeAccount: func(_ context.Context, id string, _ pb.SyncedAgentAccountRemovalScope) error {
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
	backend := &fakeBackend{removeAccount: func(_ context.Context, _ string, _ pb.SyncedAgentAccountRemovalScope) error {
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

func TestRemoveAccountScope_Accounts_AC304703(t *testing.T) {
	t.Run("valid scopes forward matching proto enum and echo scope in JSON", func(t *testing.T) {
		cases := []struct {
			name      string
			args      map[string]any
			wantProto pb.SyncedAgentAccountRemovalScope
			wantScope string
		}{
			{
				name:      "omitted defaults to this_machine",
				args:      map[string]any{"id": "acct-1", "confirm": true},
				wantProto: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
				wantScope: "this_machine",
			},
			{
				name:      "explicit this_machine",
				args:      map[string]any{"id": "acct-1", "confirm": true, "scope": "this_machine"},
				wantProto: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_THIS_DAEMON,
				wantScope: "this_machine",
			},
			{
				name:      "explicit everywhere",
				args:      map[string]any{"id": "acct-1", "confirm": true, "scope": "everywhere"},
				wantProto: pb.SyncedAgentAccountRemovalScope_SYNCED_AGENT_ACCOUNT_REMOVAL_SCOPE_EVERYWHERE,
				wantScope: "everywhere",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				backend := &fakeBackend{
					removeAccount: func(_ context.Context, _ string, _ pb.SyncedAgentAccountRemovalScope) error {
						return nil
					},
				}
				cs := newConnectedClient(t, backend, Options{})
				res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
					Name:      "remove_account",
					Arguments: tc.args,
				})
				if err != nil {
					t.Fatalf("call remove_account: %v", err)
				}
				if res.IsError {
					t.Fatalf("remove_account returned error: %s", textOf(t, res))
				}
				if backend.removeAccountCalls != 1 || backend.removeAccountID != "acct-1" || backend.removeAccountScope != tc.wantProto {
					t.Fatalf("backend got calls=%d id=%q scope=%v, want 1 acct-1 %v",
						backend.removeAccountCalls, backend.removeAccountID, backend.removeAccountScope, tc.wantProto)
				}
				var payload map[string]string
				if err := json.Unmarshal([]byte(textOf(t, res)), &payload); err != nil {
					t.Fatalf("unmarshal result %q: %v", textOf(t, res), err)
				}
				if payload["removed_account"] != "acct-1" || payload["scope"] != tc.wantScope {
					t.Errorf("result = %v, want removed_account=acct-1 scope=%q", payload, tc.wantScope)
				}
			})
		}
	})

	t.Run("unknown scope returns tool error without calling backend", func(t *testing.T) {
		for _, bad := range []string{"local", "all"} {
			t.Run(bad, func(t *testing.T) {
				backend := &fakeBackend{
					removeAccount: func(_ context.Context, _ string, _ pb.SyncedAgentAccountRemovalScope) error {
						return nil
					},
				}
				cs := newConnectedClient(t, backend, Options{})
				res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
					Name:      "remove_account",
					Arguments: map[string]any{"id": "acct-1", "confirm": true, "scope": bad},
				})
				if err != nil {
					t.Fatalf("call remove_account: %v", err)
				}
				if !res.IsError {
					t.Fatalf("expected tool error for scope %q, got %s", bad, textOf(t, res))
				}
				if backend.removeAccountCalls != 0 {
					t.Errorf("backend.RemoveAgentAccount called %d times for invalid scope %q, want 0", backend.removeAccountCalls, bad)
				}
			})
		}
	})

	t.Run("missing confirm still rejected even with valid scope", func(t *testing.T) {
		backend := &fakeBackend{
			removeAccount: func(_ context.Context, _ string, _ pb.SyncedAgentAccountRemovalScope) error {
				return nil
			},
		}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "remove_account",
			Arguments: map[string]any{"id": "acct-1", "scope": "everywhere"},
		})
		if err != nil {
			t.Fatalf("call remove_account: %v", err)
		}
		if !res.IsError {
			t.Fatalf("expected tool error when confirm is omitted")
		}
		if backend.removeAccountCalls != 0 {
			t.Errorf("backend.RemoveAgentAccount called %d times without confirm, want 0", backend.removeAccountCalls)
		}
	})

	t.Run("tool description names both scope options", func(t *testing.T) {
		descs := listedToolDescriptions(t, Options{})
		desc := descs["remove_account"]
		for _, want := range []string{"this_machine", "everywhere"} {
			if !strings.Contains(desc, want) {
				t.Errorf("remove_account description %q missing %q", desc, want)
			}
		}
	})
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
		// personal are proto fields that only a person may set.
		personal []string
	}{
		{"add_account", reflect.TypeOf(AddAgentAccountArgs{}), reflect.TypeOf(pb.AddAgentAccountRequest{}), []string{"auth_scheme", "base_url", "model", "model_map", "new_pool", "preset", "upstream"}, nil},
		{"refresh_account", reflect.TypeOf(RefreshAgentAccountArgs{}), reflect.TypeOf(pb.RefreshAgentAccountRequest{}), nil, nil},
		{"update_account", reflect.TypeOf(UpdateAgentAccountArgs{}), reflect.TypeOf(pb.UpdateAgentAccountRequest{}), nil, []string{"plan_left_answer"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			argFields := append(jsonFieldNames(tc.args), tc.personal...)
			sort.Strings(argFields)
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

func TestListAccountsReportsWhyAVendorAccountIsNotSynced_Accounts_AC301505(t *testing.T) {
	const reason = "Not synced to your other machines: laptop is offline or runs an older boss; it syncs once every machine is updated and online."
	backend := &fakeBackend{listAccounts: func(context.Context, string, bool) ([]*pb.AgentAccount, error) {
		return []*pb.AgentAccount{
			{Id: "held", Provider: "claude", Label: "zai", UpstreamName: "zai", CredentialSyncHoldReason: reason},
			{Id: "plain", Provider: "claude", Label: "work"},
		}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_accounts"})
	if err != nil || res.IsError {
		t.Fatalf("list_accounts: %v %v", err, res)
	}
	var out struct {
		Accounts []struct {
			ID     string `json:"id"`
			Reason string `json:"credential_sync_hold_reason"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(textOf(t, res)), &out); err != nil {
		t.Fatalf("list_accounts result is not JSON: %v", err)
	}
	if len(out.Accounts) != 2 || out.Accounts[0].Reason != reason || out.Accounts[1].Reason != "" {
		t.Fatalf("list_accounts accounts = %+v, want the hold reason on the held account only", out.Accounts)
	}
}
