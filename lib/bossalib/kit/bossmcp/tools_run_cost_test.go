package bossmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type runCostFakeBackend struct {
	*fakeBackend
	resp *pb.GetRunCostResponse
	reqs []*pb.GetRunCostRequest
}

func (r *runCostFakeBackend) GetAgentRunCost(_ context.Context, req *pb.GetRunCostRequest) (*pb.GetRunCostResponse, error) {
	r.reqs = append(r.reqs, req)
	return r.resp, nil
}

func int64Ptr(v int64) *int64 { return &v }

func runCostGroupsFixture() []*pb.RunCostUsageGroup {
	return []*pb.RunCostUsageGroup{
		{Model: "claude-opus-5-5", IsModelResolved: true, ChatRole: pb.ChatRole_CHAT_ROLE_BUILD, RunCount: 1, SpanCount: 1, ModelCallCount: 3,
			InputTokenCount: int64Ptr(3), CacheReadTokenCount: int64Ptr(300), CacheCreationTokenCount: int64Ptr(50), OutputTokenCount: int64Ptr(35)},
		{Model: "claude-sonnet-5", IsModelResolved: true, ChatRole: pb.ChatRole_CHAT_ROLE_BUILD, IsSubagent: true, RunCount: 1, SpanCount: 1, ModelCallCount: 2,
			InputTokenCount: int64Ptr(7), CacheReadTokenCount: int64Ptr(50), CacheCreationTokenCount: int64Ptr(20), OutputTokenCount: int64Ptr(15)},
		{Model: "sonnet", RunCount: 1, SpanCount: 1, ModelCallCount: 4, OutputTokenCount: int64Ptr(4)},
	}
}

func TestAgentRunCostArgsRequest(t *testing.T) {
	t.Parallel()
	req, err := AgentRunCostArgs{
		SessionID: "sess-1", Agent: "claude", Repo: "bossanova",
		Since: "2026-12-01", Until: "2026-12-15T09:30:00+09:00",
		IncludeOpen: true, IncludeAll: true, IncludeBackfilled: true,
		GroupBy: []string{"model,stage", " Model ", "cron"},
	}.Request()
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	wantDims := []pb.RunCostGroupDimension{
		pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_STAGE,
		pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_CRON_JOB,
		pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_MODEL,
	}
	if !slices.Equal(req.GetGroupBy(), wantDims) {
		t.Fatalf("group_by = %v, want %v", req.GetGroupBy(), wantDims)
	}
	if !req.GetSince().AsTime().Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("since = %v, want 2026-12-01 UTC", req.GetSince().AsTime())
	}
	if !req.GetUntil().AsTime().Equal(time.Date(2026, 12, 15, 0, 30, 0, 0, time.UTC)) {
		t.Fatalf("until = %v, want 2026-12-15T00:30Z", req.GetUntil().AsTime())
	}
	if req.GetSessionId() != "sess-1" || req.GetAgentName() != "claude" || req.GetRepoDisplayName() != "bossanova" ||
		!req.GetShouldIncludeOpen() || !req.GetShouldIncludeAll() || !req.GetShouldIncludeBackfilled() || req.GetShouldBackfill() {
		t.Fatalf("request = %v, want every filter forwarded and no backfill", req)
	}

	empty, err := AgentRunCostArgs{}.Request()
	if err != nil || empty.GetGroupBy() != nil || empty.GetSince() != nil || empty.GetUntil() != nil {
		t.Fatalf("empty args = %v, %v; want no dimensions and no window", empty, err)
	}
	for _, bad := range []AgentRunCostArgs{{GroupBy: []string{"repo"}}, {Since: "yesterday"}, {Until: "12/15/2026"}} {
		if _, err := bad.Request(); err == nil {
			t.Fatalf("Request(%+v) accepted an invalid value", bad)
		}
	}
}

func TestNewRunCostReportUsesStableSchema(t *testing.T) {
	t.Parallel()
	started := time.Date(2026, 8, 26, 1, 0, 0, 123, time.UTC)
	resp := &pb.GetRunCostResponse{
		Runs: []*pb.AgentRunCost{{
			Id: "run-1", SessionId: "sess-1", AgentName: "claude", Model: "opus", ResolvedModel: "claude-opus-5-5",
			StartedAt: timestamppb.New(started), StoppedAt: timestamppb.New(started.Add(time.Minute)),
			Parallelism: 1.5, HasParallelism: true,
			OutputTokenCount: int64Ptr(10), CacheReadTokenCount: int64Ptr(900),
			ChatRole: pb.ChatRole_CHAT_ROLE_VERIFY, CronJobName: "verify",
			ReviewerDispatchCount: 4, TerminalState: "REVIEW_READY",
		}},
		Aggregate: &pb.RunCostAggregate{
			RunCount: 1, SessionCount: 1,
			TerminalStateMix:            map[string]int64{"REVIEW_READY": 1},
			MedianReviewerDispatchCount: int64Ptr(4),
		},
		BackfillSummary: &pb.RunCostBackfillSummary{InsertedCount: 2, SkippedCount: 3},
	}

	got := decodeJSONObject(t, NewAgentRunCostReport(resp, 0))
	run := got["runs"].([]any)[0].(map[string]any)
	want := map[string]any{
		"started_at":             started.Format(time.RFC3339Nano),
		"stopped_at":             started.Add(time.Minute).Format(time.RFC3339Nano),
		"resolved_model":         "claude-opus-5-5",
		"chat_role":              "verify",
		"cron_job_name":          "verify",
		"parallelism":            1.5,
		"child_coverage":         nil,
		"cache_read_token_count": float64(900),
		"input_token_count":      nil,
		"terminal_state":         "REVIEW_READY",
	}
	for key, value := range want {
		if run[key] != value {
			t.Fatalf("run[%q] = %#v, want %#v", key, run[key], value)
		}
	}
	if got["backfill_summary"].(map[string]any)["inserted_count"] != float64(2) {
		t.Fatalf("backfill_summary = %#v, want inserted_count 2", got["backfill_summary"])
	}
	agg := got["aggregate"].(map[string]any)
	if agg["terminal_state_mix"].(map[string]any)["REVIEW_READY"] != float64(1) || agg["median_reviewer_dispatch_count"] != float64(4) {
		t.Fatalf("aggregate = %#v, want the terminal state mix and dispatch median", agg)
	}
	if _, ok := got["usage_groups"]; ok {
		t.Fatalf("ungrouped report = %#v, want no usage_groups key", got)
	}

	grouped := decodeJSONObject(t, NewAgentRunCostReport(&pb.GetRunCostResponse{UsageGroups: runCostGroupsFixture()}, 0))
	groups := grouped["usage_groups"].([]any)
	sub := groups[1].(map[string]any)
	if sub["is_subagent"] != true || sub["model"] != "claude-sonnet-5" || sub["chat_role"] != "build" || sub["cache_creation_token_count"] != float64(20) {
		t.Fatalf("subagent group = %v, want build claude-sonnet-5 subagent with 20 cache-creation tokens", sub)
	}
	if unresolved := groups[2].(map[string]any); unresolved["input_token_count"] != nil || unresolved["is_model_resolved"] != false {
		t.Fatalf("requested-model group = %v, want null input and is_model_resolved false", unresolved)
	}
	if runs, ok := grouped["runs"].([]any); !ok || len(runs) != 0 {
		t.Fatalf("runs = %#v, want an empty list, never null", grouped["runs"])
	}
}

func TestGetRunCostTool(t *testing.T) {
	t.Parallel()

	t.Run("is a read-only tool", func(t *testing.T) {
		if !slices.Contains(ReadOnlyToolNames(), "get_run_cost") {
			t.Fatal("get_run_cost missing from ReadOnlyToolNames()")
		}
		cs := newConnectedClient(t, &fakeBackend{}, Options{ReadOnly: true})
		res, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
		if err != nil {
			t.Fatalf("ListTools: %v", err)
		}
		i := slices.IndexFunc(res.Tools, func(tool *mcp.Tool) bool { return tool.Name == "get_run_cost" })
		if i < 0 || res.Tools[i].Annotations == nil || !res.Tools[i].Annotations.ReadOnlyHint {
			t.Fatal("get_run_cost not registered read-only under Options{ReadOnly: true}")
		}
	})

	t.Run("forwards the filters and returns the boss cost --json report", func(t *testing.T) {
		resp := &pb.GetRunCostResponse{
			Runs:        []*pb.AgentRunCost{{Id: "run-1", Model: "opus", ResolvedModel: "claude-opus-5-5", OutputTokenCount: int64Ptr(35)}},
			Aggregate:   &pb.RunCostAggregate{RunCount: 1, SessionCount: 1},
			UsageGroups: runCostGroupsFixture(),
		}
		backend := &runCostFakeBackend{fakeBackend: sessionsBackend("sess-1"), resp: resp}
		cs := newConnectedClient(t, backend, Options{ReadOnly: true})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "get_run_cost",
			Arguments: map[string]any{
				"session_id": "sess-1", "agent": "claude", "since": "2026-12-01",
				"include_open": true, "group_by": []string{"model", "stage"},
			},
		})
		if err != nil || res.IsError {
			t.Fatalf("get_run_cost = %v, %v", textOf(t, res), err)
		}
		if len(backend.reqs) != 1 {
			t.Fatalf("backend calls = %d, want 1", len(backend.reqs))
		}
		req := backend.reqs[0]
		wantDims := []pb.RunCostGroupDimension{
			pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_STAGE,
			pb.RunCostGroupDimension_RUN_COST_GROUP_DIMENSION_MODEL,
		}
		if req.GetSessionId() != "sess-1" || req.GetAgentName() != "claude" || req.GetSince() == nil ||
			!req.GetShouldIncludeOpen() || req.GetShouldBackfill() || !slices.Equal(req.GetGroupBy(), wantDims) {
			t.Fatalf("forwarded request = %v", req)
		}
		want, err := json.MarshalIndent(NewAgentRunCostReport(resp, defaultRunCostRunLimit), "", "  ")
		if err != nil {
			t.Fatalf("MarshalIndent: %v", err)
		}
		if got := textOf(t, res); got != string(want) {
			t.Fatalf("result =\n%s\nwant the boss cost --json report\n%s", got, want)
		}
	})

	t.Run("rejects an unknown group before calling the daemon", func(t *testing.T) {
		backend := &runCostFakeBackend{fakeBackend: &fakeBackend{}, resp: &pb.GetRunCostResponse{}}
		cs := newConnectedClient(t, backend, Options{ReadOnly: true})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "get_run_cost",
			Arguments: map[string]any{"group_by": []string{"repo"}},
		})
		if err != nil || !res.IsError || !strings.Contains(textOf(t, res), `unknown group "repo"`) {
			t.Fatalf("unknown group = %v, %v; want an unknown group error", textOf(t, res), err)
		}
		if len(backend.reqs) != 0 {
			t.Fatal("backend called despite an invalid group_by")
		}
	})

	t.Run("names the host when the backend has no run cost telemetry", func(t *testing.T) {
		cs := newConnectedClient(t, &fakeBackend{}, Options{ReadOnly: true})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_run_cost", Arguments: map[string]any{}})
		if err != nil || !res.IsError || !strings.Contains(textOf(t, res), "boss cost") {
			t.Fatalf("unsupported backend = %v, %v; want an error naming boss cost", textOf(t, res), err)
		}
	})
}

// A busy daemon holds hundreds of runs; the tool must still answer within an
// MCP client's output cap and keep the summary ahead of the runs.
func TestGetRunCostToolBoundsALargeReport(t *testing.T) {
	t.Parallel()
	const total = 500
	started := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	resp := &pb.GetRunCostResponse{
		Aggregate:   &pb.RunCostAggregate{RunCount: total, SessionCount: 90},
		UsageGroups: runCostGroupsFixture(),
	}
	for i := range total {
		resp.Runs = append(resp.Runs, &pb.AgentRunCost{
			Id: fmt.Sprintf("run-%03d", i), SessionId: "sess-1", AgentSessionId: "agent-session", AgentName: "claude",
			RepoDisplayName: "bossanova", Model: "opus", ResolvedModel: "claude-opus-5-5", Effort: "high",
			StartedAt: timestamppb.New(started), StoppedAt: timestamppb.New(started.Add(time.Hour)), StopReason: "completed",
			OutputTokenCount: int64Ptr(700000), InputTokenCount: int64Ptr(3000), CacheReadTokenCount: int64Ptr(90000000),
			ChatRole: pb.ChatRole_CHAT_ROLE_BUILD, CronJobName: "build", TerminalState: "REVIEW_READY",
		})
	}
	call := func(t *testing.T, args map[string]any) (string, map[string]any) {
		t.Helper()
		cs := newConnectedClient(t, &runCostFakeBackend{fakeBackend: &fakeBackend{}, resp: resp}, Options{ReadOnly: true})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_run_cost", Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("get_run_cost(%v) = %v, %v", args, textOf(t, res), err)
		}
		text := textOf(t, res)
		var report map[string]any
		if err := json.Unmarshal([]byte(text), &report); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		return text, report
	}

	text, report := call(t, map[string]any{"group_by": []string{"model"}})
	if len(text) > 25_000 {
		t.Fatalf("default response is %d bytes, want it far below an MCP client's output cap", len(text))
	}
	runs := report["runs"].([]any)
	if len(runs) != defaultRunCostRunLimit || runs[0].(map[string]any)["id"] != "run-000" {
		t.Fatalf("runs = %d starting %v, want the %d newest", len(runs), runs[0], defaultRunCostRunLimit)
	}
	wantLimit := map[string]any{"limit": float64(defaultRunCostRunLimit), "matched_run_count": float64(total), "is_truncated": true}
	if fmt.Sprint(report["run_limit"]) != fmt.Sprint(wantLimit) {
		t.Fatalf("run_limit = %v, want %v", report["run_limit"], wantLimit)
	}
	if report["aggregate"].(map[string]any)["run_count"] != float64(total) || len(report["usage_groups"].([]any)) != 3 {
		t.Fatalf("report = aggregate %v, usage_groups %v; want both intact", report["aggregate"], report["usage_groups"])
	}
	if cut, _, found := strings.Cut(text, `"runs"`); !found || !strings.Contains(cut, `"aggregate"`) || !strings.Contains(cut, `"usage_groups"`) {
		t.Fatal("aggregate and usage_groups must precede runs, so a truncated read keeps them")
	}

	if _, capped := call(t, map[string]any{"limit": 10_000}); len(capped["runs"].([]any)) != maxRunCostRunLimit {
		t.Fatalf("limit 10000 listed %d runs, want the %d cap", len(capped["runs"].([]any)), maxRunCostRunLimit)
	}
	if _, few := call(t, map[string]any{"limit": 3}); len(few["runs"].([]any)) != 3 {
		t.Fatalf("limit 3 listed %d runs", len(few["runs"].([]any)))
	}
}

func TestGetRunCostToolResolvesSessionIDs(t *testing.T) {
	t.Parallel()
	call := func(t *testing.T, sessionID string) (*runCostFakeBackend, *mcp.CallToolResult) {
		t.Helper()
		backend := &runCostFakeBackend{
			fakeBackend: sessionsBackend("6f1c2a00-0000-4000-8000-000000000001", "6f1c2a00-0000-4000-8000-000000000002", "9b7e0000-0000-4000-8000-000000000003"),
			resp:        &pb.GetRunCostResponse{},
		}
		cs := newConnectedClient(t, backend, Options{ReadOnly: true})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_run_cost", Arguments: map[string]any{"session_id": sessionID}})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		return backend, res
	}

	backend, res := call(t, "9b7e")
	if res.IsError || len(backend.reqs) != 1 || backend.reqs[0].GetSessionId() != "9b7e0000-0000-4000-8000-000000000003" {
		t.Fatalf("prefix 9b7e = %v, requests %v; want the full id forwarded", textOf(t, res), backend.reqs)
	}
	backend, res = call(t, "6f1c2a00-0000-4000-8000-000000000002")
	if res.IsError || backend.reqs[0].GetSessionId() != "6f1c2a00-0000-4000-8000-000000000002" {
		t.Fatalf("full id = %v, requests %v; want it forwarded", textOf(t, res), backend.reqs)
	}
	for prefix, want := range map[string]string{"ffff": "no session found", "6f1c": "ambiguous"} {
		backend, res := call(t, prefix)
		if !res.IsError || !strings.Contains(textOf(t, res), want) || len(backend.reqs) != 0 {
			t.Fatalf("session_id %q = %v, requests %v; want a %q error before any cost query", prefix, textOf(t, res), backend.reqs, want)
		}
	}
}

func TestNewAgentRunCostReportSkipsNilEntries(t *testing.T) {
	t.Parallel()
	report := NewAgentRunCostReport(&pb.GetRunCostResponse{
		Runs:        []*pb.AgentRunCost{nil, {Id: "run-1", OutputTokenCount: int64Ptr(5)}, nil},
		UsageGroups: []*pb.RunCostUsageGroup{nil, {Model: "sonnet", OutputTokenCount: int64Ptr(4)}},
	}, 1)
	if len(report.Runs) != 1 || report.Runs[0].ID != "run-1" || len(report.UsageGroups) != 1 || report.UsageGroups[0].Model != "sonnet" {
		t.Fatalf("report = %+v, want the one real run and group", report)
	}
	if report.RunLimit.MatchedRunCount != 1 || report.RunLimit.IsTruncated {
		t.Fatalf("run_limit = %+v, want nil entries uncounted", report.RunLimit)
	}
}

func sessionsBackend(ids ...string) *fakeBackend {
	return &fakeBackend{listSessions: func(_ context.Context, req *pb.ListSessionsRequest) ([]*pb.Session, error) {
		if !req.GetIncludeArchived() {
			return nil, fmt.Errorf("archived sessions keep their runs; list them too")
		}
		var out []*pb.Session
		for _, id := range ids {
			out = append(out, &pb.Session{Id: id})
		}
		return out, nil
	}}
}

func decodeJSONObject(t *testing.T, v any) map[string]any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	return got
}
