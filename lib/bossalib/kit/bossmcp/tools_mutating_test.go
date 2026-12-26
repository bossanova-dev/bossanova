package bossmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// TestMutatingTools drives every non-destructive mutating tool, asserting it
// forwards args to the configured Backend method and returns its result.
func TestMutatingTools(t *testing.T) {
	cases := []struct {
		tool     string
		args     map[string]any
		backend  *fakeBackend
		sentinel string
	}{
		{
			tool: "register_repo",
			args: map[string]any{"local_path": "/code/x", "name": "X", "setup_script": "make", "default_base_branch": "main"},
			backend: &fakeBackend{registerRepo: func(_ context.Context, req *pb.RegisterRepoRequest) (*pb.Repo, error) {
				if req.GetLocalPath() != "/code/x" || req.GetDisplayName() != "X" || req.GetSetupScript() != "make" || req.GetDefaultBaseBranch() != "main" {
					t.Errorf("register_repo args not forwarded: %+v", req)
				}
				return &pb.Repo{Id: "repo-rr"}, nil
			}},
			sentinel: "repo-rr",
		},
		{
			tool: "clone_and_register_repo",
			args: map[string]any{"clone_url": "git@host:x.git", "local_path": "/code/x", "name": "X", "default_base_branch": "main", "setup_script": "make"},
			backend: &fakeBackend{cloneAndRegisterRepo: func(_ context.Context, req *pb.CloneAndRegisterRepoRequest) (*pb.Repo, error) {
				if req.GetCloneUrl() != "git@host:x.git" || req.GetLocalPath() != "/code/x" || req.GetDisplayName() != "X" || req.GetDefaultBaseBranch() != "main" || req.GetSetupScript() != "make" {
					t.Errorf("clone_and_register_repo args not forwarded: %+v", req)
				}
				return &pb.Repo{Id: "repo-crr"}, nil
			}},
			sentinel: "repo-crr",
		},
		{
			tool: "update_repo",
			args: map[string]any{"id": "r1", "name": "newname", "merge_strategy": "squash", "worktree_base_dir": "/abs/worktrees"},
			backend: &fakeBackend{updateRepo: func(_ context.Context, req *pb.UpdateRepoRequest) (*pb.Repo, error) {
				if req.GetId() != "r1" || req.GetDisplayName() != "newname" || req.GetMergeStrategy() != "squash" {
					t.Errorf("update_repo args not forwarded: %+v", req)
				}
				// BOS-1344: the in-place repair for an empty repo worktree base.
				if req.WorktreeBaseDir == nil || req.GetWorktreeBaseDir() != "/abs/worktrees" {
					t.Errorf("update_repo worktree_base_dir not forwarded: %+v", req)
				}
				return &pb.Repo{Id: "repo-ur"}, nil
			}},
			sentinel: "repo-ur",
		},
		{
			tool: "create_session",
			args: map[string]any{"repo_id": "r1", "prompt": "do it", "title": "Do the thing", "agent": "claude"},
			backend: &fakeBackend{createSession: func(_ context.Context, req *pb.CreateSessionRequest) (*CreateSessionResult, error) {
				if req.GetRepoId() != "r1" || req.GetPlan() != "do it" || req.GetTitle() != "Do the thing" || req.GetAgentName() != "claude" {
					t.Errorf("create_session args not forwarded: %+v", req)
				}
				return &CreateSessionResult{Session: &pb.Session{Id: "sess-cs"}}, nil
			}},
			sentinel: "sess-cs",
		},
		{
			tool: "create_session",
			args: map[string]any{"repo_id": "r1", "prompt": "do it", "title": "Do the thing", "account": "a1"},
			backend: &fakeBackend{createSession: func(_ context.Context, req *pb.CreateSessionRequest) (*CreateSessionResult, error) {
				// BOS-99 parity: the account arg forwards to CreateSessionRequest.AccountId.
				if req.GetAccountId() != "a1" {
					t.Errorf("create_session did not forward account: %q", req.GetAccountId())
				}
				return &CreateSessionResult{Session: &pb.Session{Id: "sess-cs-acct"}}, nil
			}},
			sentinel: "sess-cs-acct",
		},
		{
			// A present-empty "account" is an explicit account-0 opt-out: it must
			// forward a present-empty AccountId (skips the default-account policy),
			// NOT get dropped.
			tool: "create_session",
			args: map[string]any{"repo_id": "r1", "prompt": "do it", "title": "T", "account": ""},
			backend: &fakeBackend{createSession: func(_ context.Context, req *pb.CreateSessionRequest) (*CreateSessionResult, error) {
				if req.AccountId == nil {
					t.Error("create_session dropped present-empty account: AccountId nil, want present-empty")
				} else if *req.AccountId != "" {
					t.Errorf("create_session present-empty account = %q, want \"\"", *req.AccountId)
				}
				return &CreateSessionResult{Session: &pb.Session{Id: "sess-cs-acct0"}}, nil
			}},
			sentinel: "sess-cs-acct0",
		},
		{
			// An omitted "account" leaves AccountId unset so the daemon applies its
			// default-account policy.
			tool: "create_session",
			args: map[string]any{"repo_id": "r1", "prompt": "do it", "title": "T"},
			backend: &fakeBackend{createSession: func(_ context.Context, req *pb.CreateSessionRequest) (*CreateSessionResult, error) {
				if req.AccountId != nil {
					t.Errorf("create_session omitted account = %v, want nil (unset)", req.AccountId)
				}
				return &CreateSessionResult{Session: &pb.Session{Id: "sess-cs-noacct"}}, nil
			}},
			sentinel: "sess-cs-noacct",
		},
		{
			tool: "create_session",
			args: map[string]any{"repo_id": "r1", "prompt": "Add avatar upload\nto the profile page"},
			backend: &fakeBackend{createSession: func(_ context.Context, req *pb.CreateSessionRequest) (*CreateSessionResult, error) {
				// Title omitted -> derived from the first line of the prompt so
				// bossd's "title is required" guard is satisfied.
				if req.GetTitle() != "Add avatar upload" {
					t.Errorf("create_session did not derive title from prompt: %q", req.GetTitle())
				}
				return &CreateSessionResult{Session: &pb.Session{Id: "sess-cs-derived"}}, nil
			}},
			sentinel: "sess-cs-derived",
		},
		{
			tool: "stop_session",
			args: map[string]any{"id": "s1"},
			backend: &fakeBackend{stopSession: func(_ context.Context, id string) (*pb.Session, error) {
				return &pb.Session{Id: "sess-stop-" + id}, nil
			}},
			sentinel: "sess-stop-s1",
		},
		{
			tool: "pause_session",
			args: map[string]any{"id": "s1"},
			backend: &fakeBackend{pauseSession: func(_ context.Context, id string) (*pb.Session, error) {
				return &pb.Session{Id: "sess-pause-" + id}, nil
			}},
			sentinel: "sess-pause-s1",
		},
		{
			tool: "resume_session",
			args: map[string]any{"id": "s1"},
			backend: &fakeBackend{resumeSession: func(_ context.Context, id string) (*pb.Session, error) {
				return &pb.Session{Id: "sess-resume-" + id}, nil
			}},
			sentinel: "sess-resume-s1",
		},
		{
			tool: "retry_session",
			args: map[string]any{"id": "s1"},
			backend: &fakeBackend{retrySession: func(_ context.Context, id string) (*pb.Session, error) {
				return &pb.Session{Id: "sess-retry-" + id}, nil
			}},
			sentinel: "sess-retry-s1",
		},
		{
			tool: "update_session",
			args: map[string]any{"id": "s1", "title": "newtitle"},
			backend: &fakeBackend{updateSession: func(_ context.Context, req *pb.UpdateSessionRequest) (*pb.Session, error) {
				if req.GetId() != "s1" || req.GetTitle() != "newtitle" {
					t.Errorf("update_session args not forwarded: %+v", req)
				}
				return &pb.Session{Id: "sess-us"}, nil
			}},
			sentinel: "sess-us",
		},
		{
			tool: "update_session",
			args: map[string]any{"id": "s1", "tracker_url": "https://linear.app/x/issue/BOS-9", "tracker_id": "BOS-9"},
			backend: &fakeBackend{updateSession: func(_ context.Context, req *pb.UpdateSessionRequest) (*pb.Session, error) {
				if req.GetId() != "s1" || req.GetTrackerUrl() != "https://linear.app/x/issue/BOS-9" || req.GetTrackerId() != "BOS-9" {
					t.Errorf("update_session tracker args not forwarded: %+v", req)
				}
				if req.Title != nil {
					t.Errorf("update_session title should be nil when omitted, got %q", req.GetTitle())
				}
				return &pb.Session{Id: "sess-us-tracker"}, nil
			}},
			sentinel: "sess-us-tracker",
		},
		{
			tool: "link_session_pr",
			args: map[string]any{"session_id": "s1", "pr": "42"},
			backend: &fakeBackend{linkSessionPR: func(_ context.Context, id, pr string) (*pb.Session, error) {
				if id != "s1" || pr != "42" {
					t.Errorf("link_session_pr args not forwarded: %q %q", id, pr)
				}
				return &pb.Session{Id: "sess-lsp"}, nil
			}},
			sentinel: "sess-lsp",
		},
		{
			tool: "refresh_session_pr",
			args: map[string]any{"session_id": "s1", "pr_number": 42},
			backend: &fakeBackend{refreshSessionPR: func(_ context.Context, req *pb.RefreshSessionPRRequest) (*pb.Session, error) {
				if req.GetId() != "s1" || req.GetPrNumber() != 42 {
					t.Errorf("refresh_session_pr args not forwarded: %+v", req)
				}
				return &pb.Session{Id: "sess-rsp"}, nil
			}},
			sentinel: "sess-rsp",
		},
		{
			tool: "record_chat",
			args: map[string]any{"session_id": "s1", "agent_session_id": "a1", "title": "T", "agent_name": "claude", "resume": true},
			backend: &fakeBackend{recordChat: func(_ context.Context, req *pb.RecordChatRequest) (*pb.AgentChat, error) {
				if req.GetSessionId() != "s1" || req.GetAgentSessionId() != "a1" || req.GetTitle() != "T" || req.GetAgentName() != "claude" || !req.GetResume() {
					t.Errorf("record_chat args not forwarded: %+v", req)
				}
				return &pb.AgentChat{Id: "chat-rc"}, nil
			}},
			sentinel: "chat-rc",
		},
		{
			tool: "switch_account",
			args: map[string]any{"session_id": "s1", "account_id": "acct-9", "agent_session_id": "a1", "force": true},
			backend: &fakeBackend{switchSessionAccount: func(_ context.Context, req *pb.SwitchSessionAgentAccountRequest) (*pb.SwitchSessionAgentAccountResponse, error) {
				if req.GetSessionId() != "s1" || req.GetAccountId() != "acct-9" || req.GetAgentSessionId() != "a1" || !req.GetForce() {
					t.Errorf("switch_account args not forwarded: %+v", req)
				}
				return &pb.SwitchSessionAgentAccountResponse{Resumed: true, TargetLabel: "work", NoticeText: "switched to work — resumed"}, nil
			}},
			sentinel: "switched to work",
		},
		{
			tool: "switch_account",
			args: map[string]any{"session_id": "s2", "account_id": ""},
			backend: &fakeBackend{switchSessionAccount: func(_ context.Context, req *pb.SwitchSessionAgentAccountRequest) (*pb.SwitchSessionAgentAccountResponse, error) {
				if req.GetSessionId() != "s2" || req.GetAccountId() != "" || req.AgentSessionId != nil || req.GetForce() {
					t.Errorf("switch_account default args not forwarded: %+v", req)
				}
				return &pb.SwitchSessionAgentAccountResponse{TargetLabel: "system default", NoticeText: "switched to system default — started fresh"}, nil
			}},
			sentinel: "started fresh",
		},
		{
			tool: "update_chat_title",
			args: map[string]any{"agent_session_id": "a1", "title": "newtitle"},
			backend: &fakeBackend{updateChatTitle: func(_ context.Context, aid, title string) error {
				if aid != "a1" || title != "newtitle" {
					t.Errorf("update_chat_title args not forwarded: %q %q", aid, title)
				}
				return nil
			}},
			sentinel: "a1",
		},
		{
			tool: "wake_chat",
			args: map[string]any{"session_id": "s1", "agent_session_id": "a1", "force_fresh": true},
			backend: &fakeBackend{wakeChat: func(_ context.Context, sid, aid string, fresh bool) (*pb.WakeChatResponse, error) {
				if sid != "s1" || aid != "a1" || !fresh {
					t.Errorf("wake_chat args not forwarded: %q %q %v", sid, aid, fresh)
				}
				return &pb.WakeChatResponse{TmuxSessionName: "tmux-wc"}, nil
			}},
			sentinel: "tmux-wc",
		},
		{
			tool: "report_chat_status",
			args: map[string]any{"agent_session_id": "a1", "status": "CHAT_STATUS_WORKING"},
			backend: &fakeBackend{reportChatStatus: func(_ context.Context, statuses []*pb.ChatStatusReport) error {
				if len(statuses) != 1 || statuses[0].GetAgentSessionId() != "a1" || statuses[0].GetStatus() != pb.ChatStatus_CHAT_STATUS_WORKING {
					t.Errorf("report_chat_status args not forwarded: %+v", statuses)
				}
				return nil
			}},
			sentinel: "a1",
		},
		{
			tool: "create_cron_job",
			args: map[string]any{"repo_id": "r1", "name": "nightly", "prompt": "p", "schedule": "0 0 * * *", "enabled": true, "effort": "low"},
			backend: &fakeBackend{createCronJob: func(_ context.Context, req *pb.CreateCronJobRequest) (*pb.CronJob, error) {
				if req.GetRepoId() != "r1" || req.GetName() != "nightly" || req.GetSchedule() != "0 0 * * *" || !req.GetIsEnabled() || req.GetEffort() != "low" {
					t.Errorf("create_cron_job args not forwarded: %+v", req)
				}
				return &pb.CronJob{Id: "cron-ccj"}, nil
			}},
			sentinel: "cron-ccj",
		},
		{
			tool: "update_cron_job",
			args: map[string]any{"id": "c1", "name": "renamed", "enabled": false, "effort": ""},
			backend: &fakeBackend{updateCronJob: func(_ context.Context, req *pb.UpdateCronJobRequest) (*pb.CronJob, error) {
				if req.GetId() != "c1" || req.GetName() != "renamed" || req.GetIsEnabled() || req.Effort == nil || req.GetEffort() != "" {
					t.Errorf("update_cron_job args not forwarded: %+v", req)
				}
				return &pb.CronJob{Id: "cron-ucj"}, nil
			}},
			sentinel: "cron-ucj",
		},
		{
			tool: "run_cron_job_now",
			args: map[string]any{"id": "c1"},
			backend: &fakeBackend{runCronJobNow: func(_ context.Context, id string) (*pb.RunCronJobNowResponse, error) {
				if id != "c1" {
					t.Errorf("run_cron_job_now id not forwarded: %q", id)
				}
				return &pb.RunCronJobNowResponse{SkippedReason: "skipped-rcjn"}, nil
			}},
			sentinel: "skipped-rcjn",
		},
		{
			tool: "send_chat_message",
			args: map[string]any{"agent_session_id": "agent-scm", "message": "hello bot", "wake_if_asleep": true},
			backend: &fakeBackend{sendChatMessage: func(_ context.Context, req *pb.SendChatMessageRequest) (*pb.SendChatMessageResponse, error) {
				if req.GetAgentSessionId() != "agent-scm" || req.GetMessage() != "hello bot" || !req.GetWakeIfAsleep() {
					t.Errorf("send_chat_message args not forwarded: %+v", req)
				}
				return &pb.SendChatMessageResponse{TmuxSessionName: "tmux-scm", Delivered: true}, nil
			}},
			sentinel: "tmux-scm",
		},
		{
			tool: "send_chat_message",
			args: map[string]any{"agent_session_id": "agent-default", "message": "wake me"},
			backend: &fakeBackend{sendChatMessage: func(_ context.Context, req *pb.SendChatMessageRequest) (*pb.SendChatMessageResponse, error) {
				if req.GetAgentSessionId() != "agent-default" || req.GetMessage() != "wake me" || !req.GetWakeIfAsleep() {
					t.Errorf("send_chat_message default wake_if_asleep not forwarded: %+v", req)
				}
				return &pb.SendChatMessageResponse{TmuxSessionName: "tmux-default", Delivered: true}, nil
			}},
			sentinel: "tmux-default",
		},
		{
			tool: "send_chat_message",
			args: map[string]any{"agent_session_id": "agent-no-wake", "message": "do not wake", "wake_if_asleep": false},
			backend: &fakeBackend{sendChatMessage: func(_ context.Context, req *pb.SendChatMessageRequest) (*pb.SendChatMessageResponse, error) {
				if req.GetAgentSessionId() != "agent-no-wake" || req.GetMessage() != "do not wake" || req.GetWakeIfAsleep() {
					t.Errorf("send_chat_message explicit false wake_if_asleep not forwarded: %+v", req)
				}
				return &pb.SendChatMessageResponse{TmuxSessionName: "tmux-no-wake", Delivered: true}, nil
			}},
			sentinel: "tmux-no-wake",
		},
		{
			tool: "create_cron_job",
			args: map[string]any{"repo_id": "r1", "name": "nightly", "prompt": "p", "schedule": "0 0 * * *", "model": "opus", "gate_command": "node gate.mjs", "run_setup_command": true},
			backend: &fakeBackend{createCronJob: func(_ context.Context, req *pb.CreateCronJobRequest) (*pb.CronJob, error) {
				if req.GetModel() != "opus" || req.GetGateCommand() != "node gate.mjs" || !req.GetShouldRunSetupCommand() {
					t.Errorf("create_cron_job new fields not forwarded: %+v", req)
				}
				return &pb.CronJob{Id: "cron-ccj-full"}, nil
			}},
			sentinel: "cron-ccj-full",
		},
		{
			tool: "update_cron_job",
			args: map[string]any{"id": "c1", "model": "sonnet", "gate_command": "g", "run_setup_command": false},
			backend: &fakeBackend{updateCronJob: func(_ context.Context, req *pb.UpdateCronJobRequest) (*pb.CronJob, error) {
				if req.GetModel() != "sonnet" || req.GetGateCommand() != "g" || req.ShouldRunSetupCommand == nil || req.GetShouldRunSetupCommand() {
					t.Errorf("update_cron_job new fields not forwarded: %+v", req)
				}
				return &pb.CronJob{Id: "cron-ucj-full"}, nil
			}},
			sentinel: "cron-ucj-full",
		},
		{
			tool: "update_repo",
			args: map[string]any{"id": "r1", "linear_api_key": "lin_secret", "sentry_api_key": "sen_secret", "sentry_org": "myorg", "default_subagent_pool": "", "mark_color": "pink", "mark_icon": ""},
			backend: &fakeBackend{updateRepo: func(_ context.Context, req *pb.UpdateRepoRequest) (*pb.Repo, error) {
				if req.GetLinearApiKey() != "lin_secret" || req.GetSentryApiKey() != "sen_secret" || req.GetSentryOrg() != "myorg" {
					t.Errorf("update_repo secrets not forwarded: %+v", req)
				}
				if req.WorktreeBaseDir != nil {
					t.Errorf("update_repo set worktree_base_dir without the argument: %q", req.GetWorktreeBaseDir())
				}
				if req.DefaultSubagentPool == nil || req.GetDefaultSubagentPool() != "" {
					t.Errorf("update_repo default_subagent_pool must arrive present and empty to clear: %v", req.DefaultSubagentPool)
				}
				if req.GetMarkColor() != "pink" || req.MarkIcon == nil || req.GetMarkIcon() != "" {
					t.Errorf("update_repo mark not forwarded: %v / %v", req.MarkColor, req.MarkIcon)
				}
				return &pb.Repo{Id: "repo-ur-secrets"}, nil
			}},
			sentinel: "repo-ur-secrets",
		},
		{
			tool: "create_session",
			args: map[string]any{
				"repo_id": "r1", "prompt": "do it", "title": "T",
				"base_branch": "develop", "branch_name": "feat/x", "force_branch": true,
				"quick_chat": true, "pr_number": 42, "detach": true, "model": "claude-opus-4-8", "effort": "high",
				"tracker_id": "BOS-1", "tracker_url": "https://linear.app/x", "tracker_source": "linear",
				"defer_pr": true, "policy_ref": "config/trial",
			},
			backend: &fakeBackend{createSession: func(_ context.Context, req *pb.CreateSessionRequest) (*CreateSessionResult, error) {
				if req.GetBaseBranch() != "develop" || req.GetBranchName() != "feat/x" || !req.GetForceBranch() ||
					!req.GetIsQuickChat() || req.GetPrNumber() != 42 || req.GetTrackerId() != "BOS-1" ||
					req.GetTrackerUrl() != "https://linear.app/x" || req.GetTrackerSource() != "linear" ||
					!req.GetDetach() || req.GetModel() != "claude-opus-4-8" || req.GetEffort() != "high" || !req.GetDeferPr() ||
					!req.GetIsVerifyOnly() || req.GetPolicyRef() != "config/trial" {
					t.Errorf("create_session full field set not forwarded: %+v", req)
				}
				return &CreateSessionResult{Session: &pb.Session{Id: "sess-cs-full", IsVerifyOnly: true, PolicyRef: "config/trial"}}, nil
			}},
			sentinel: "sess-cs-full",
		},
		{
			tool: "start_repair_workflow",
			args: map[string]any{},
			backend: &fakeBackend{startRepairWorkflow: func(_ context.Context) (*pb.StartRepairWorkflowResponse, error) {
				return &pb.StartRepairWorkflowResponse{AlreadyRunning: true, Detail: "detail-srw"}, nil
			}},
			sentinel: "detail-srw",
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
				t.Fatalf("%s result missing sentinel %q: %s", tc.tool, tc.sentinel, got)
			}
		})
	}
}

// TestStartRepairWorkflowToolEncodesResponse proves the start_repair_workflow
// write tool forwards to the backend and JSON-encodes already_running + detail.
func TestStartRepairWorkflowToolEncodesResponse(t *testing.T) {
	backend := &fakeBackend{startRepairWorkflow: func(_ context.Context) (*pb.StartRepairWorkflowResponse, error) {
		return &pb.StartRepairWorkflowResponse{AlreadyRunning: true, Detail: "auto-repair already armed"}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "start_repair_workflow", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("call start_repair_workflow: %v", err)
	}
	if res.IsError {
		t.Fatalf("start_repair_workflow returned error result: %s", textOf(t, res))
	}
	out := textOf(t, res)
	if !strings.Contains(out, `"already_running": true`) {
		t.Errorf("start_repair_workflow result missing already_running=true: %s", out)
	}
	if !strings.Contains(out, "auto-repair already armed") {
		t.Errorf("start_repair_workflow result missing detail: %s", out)
	}
}

// TestUpdateCronJobOmitRunSetupLeavesUnset proves that omitting run_setup_command
// leaves the proto optional field nil (not an explicit false), so a present-only
// update never clobbers the daemon's stored value.
func TestUpdateCronJobOmitRunSetupLeavesUnset(t *testing.T) {
	var captured *pb.UpdateCronJobRequest
	backend := &fakeBackend{updateCronJob: func(_ context.Context, req *pb.UpdateCronJobRequest) (*pb.CronJob, error) {
		captured = req
		return &pb.CronJob{Id: "c1"}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "update_cron_job", Arguments: map[string]any{"id": "c1", "name": "x"}})
	if err != nil {
		t.Fatalf("call update_cron_job: %v", err)
	}
	if res.IsError {
		t.Fatalf("update_cron_job error: %s", textOf(t, res))
	}
	if captured.ShouldRunSetupCommand != nil {
		t.Errorf("omitted run_setup_command should leave proto field nil, got %v", *captured.ShouldRunSetupCommand)
	}
}

// TestCreateCronJobOmitRunSetupLeavesUnset is the create-side analogue: omitting
// run_setup_command leaves the optional proto field nil so the server applies its
// own default rather than seeing an explicit false.
func TestCreateCronJobOmitRunSetupLeavesUnset(t *testing.T) {
	var captured *pb.CreateCronJobRequest
	backend := &fakeBackend{createCronJob: func(_ context.Context, req *pb.CreateCronJobRequest) (*pb.CronJob, error) {
		captured = req
		return &pb.CronJob{Id: "c1"}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "create_cron_job", Arguments: map[string]any{"repo_id": "r1", "name": "n", "prompt": "p", "schedule": "0 0 * * *"}})
	if err != nil {
		t.Fatalf("call create_cron_job: %v", err)
	}
	if res.IsError {
		t.Fatalf("create_cron_job error: %s", textOf(t, res))
	}
	if captured.ShouldRunSetupCommand != nil {
		t.Errorf("omitted run_setup_command should leave proto field nil, got %v", *captured.ShouldRunSetupCommand)
	}
}

// TestUpdateRepoRedactsSecretsInResult proves update_repo never echoes a repo's
// raw API keys back in its result, while still returning non-secret fields.
func TestUpdateRepoRedactsSecretsInResult(t *testing.T) {
	backend := &fakeBackend{updateRepo: func(_ context.Context, _ *pb.UpdateRepoRequest) (*pb.Repo, error) {
		return &pb.Repo{Id: "r1", LinearApiKey: "lin_topsecret", SentryApiKey: "sen_topsecret", SentryOrg: "acme"}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "update_repo", Arguments: map[string]any{"id": "r1"}})
	if err != nil {
		t.Fatalf("call update_repo: %v", err)
	}
	out := textOf(t, res)
	if strings.Contains(out, "lin_topsecret") || strings.Contains(out, "sen_topsecret") {
		t.Errorf("update_repo leaked a raw API key in its result: %s", out)
	}
	if !strings.Contains(out, "acme") {
		t.Errorf("update_repo should still return non-secret sentry_org; got: %s", out)
	}
}

// TestListReposRedactsSecretsInResult proves the list_repos read tool never echoes
// a repo's raw API keys.
func TestListReposRedactsSecretsInResult(t *testing.T) {
	backend := &fakeBackend{listRepos: func(_ context.Context) ([]*pb.Repo, error) {
		return []*pb.Repo{{Id: "r1", LinearApiKey: "lin_topsecret", SentryApiKey: "sen_topsecret", SentryOrg: "acme"}}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_repos", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("call list_repos: %v", err)
	}
	out := textOf(t, res)
	if strings.Contains(out, "lin_topsecret") || strings.Contains(out, "sen_topsecret") {
		t.Errorf("list_repos leaked a raw API key in its result: %s", out)
	}
}

// TestResolveContextRedactsSecretsInResult proves the resolve_context read tool,
// which returns a response embedding a *pb.Repo, never echoes the repo's raw API
// keys.
func TestResolveContextRedactsSecretsInResult(t *testing.T) {
	backend := &fakeBackend{resolveContext: func(_ context.Context, _ string) (*pb.ResolveContextResponse, error) {
		return &pb.ResolveContextResponse{
			Repo: &pb.Repo{Id: "r1", LinearApiKey: "lin_topsecret", SentryApiKey: "sen_topsecret", SentryOrg: "acme"},
		}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "resolve_context", Arguments: map[string]any{"working_dir": "/code/x"}})
	if err != nil {
		t.Fatalf("call resolve_context: %v", err)
	}
	out := textOf(t, res)
	if strings.Contains(out, "lin_topsecret") || strings.Contains(out, "sen_topsecret") {
		t.Errorf("resolve_context leaked a raw API key in its result: %s", out)
	}
	if !strings.Contains(out, "acme") {
		t.Errorf("resolve_context should still return non-secret sentry_org; got: %s", out)
	}
}

// TestRedactRepoDoesNotMutateSource proves redactRepo clears only the secret
// fields, preserves the rest, and returns a copy without mutating its input.
func TestRedactRepoDoesNotMutateSource(t *testing.T) {
	src := &pb.Repo{Id: "r1", LinearApiKey: "lin", SentryApiKey: "sen", SentryOrg: "org"}
	got := redactRepo(src)
	if src.GetLinearApiKey() != "lin" || src.GetSentryApiKey() != "sen" {
		t.Errorf("redactRepo mutated its source: %+v", src)
	}
	if got.GetLinearApiKey() != "" || got.GetSentryApiKey() != "" {
		t.Errorf("redactRepo did not clear secrets: %+v", got)
	}
	if got.GetSentryOrg() != "org" || got.GetId() != "r1" {
		t.Errorf("redactRepo dropped non-secret fields: %+v", got)
	}
	if redactRepo(nil) != nil {
		t.Error("redactRepo(nil) should return nil")
	}
}

// TestCreateSessionToolAttachedExisting proves the create_session tool surfaces
// the attached_existing flag in its structured result and, when true, appends a
// note telling the caller the supplied prompt was NOT run and to send it to the
// existing session via send_chat_message. The genuine-create case reports false
// and carries no note.
func TestCreateSessionToolAttachedExisting(t *testing.T) {
	agentID := "agent-uuid-1"

	t.Run("attached", func(t *testing.T) {
		backend := &fakeBackend{createSession: func(_ context.Context, _ *pb.CreateSessionRequest) (*CreateSessionResult, error) {
			return &CreateSessionResult{
				Session:          &pb.Session{Id: "sess-att", AgentSessionId: &agentID},
				AttachedExisting: true,
			}, nil
		}}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "create_session",
			Arguments: map[string]any{"repo_id": "r1", "prompt": "do it", "pr_number": 42},
		})
		if err != nil {
			t.Fatalf("call create_session: %v", err)
		}
		if res.IsError {
			t.Fatalf("create_session returned error result: %s", textOf(t, res))
		}
		out := textOf(t, res)
		if !strings.Contains(out, `"attached_existing": true`) {
			t.Errorf("attached create_session result missing attached_existing=true: %s", out)
		}
		if !strings.Contains(out, "send_chat_message") {
			t.Errorf("attached create_session result missing the prompt-not-run note: %s", out)
		}
		// The session (and its agent_session_id) must still be reachable so the
		// caller can address the existing session.
		if !strings.Contains(out, "sess-att") || !strings.Contains(out, agentID) {
			t.Errorf("attached create_session result must still expose the session: %s", out)
		}
		// BOS-498: the dedup-attach launched nothing and did NOT run the prompt,
		// so agent_launched must read false even though the pre-existing session
		// already has an agent_session_id — the Note (not this field) carries the
		// reachable id. A false "your prompt is running" signal here would defeat
		// the whole point of the loud signal.
		if !strings.Contains(out, `"agent_launched": false`) {
			t.Errorf("attached create_session must report agent_launched=false: %s", out)
		}
		// next_action is reserved for the genuine-create idle path; the attach
		// path speaks through its Note.
		if strings.Contains(out, "next_action") {
			t.Errorf("attached create_session must not carry a next_action hint: %s", out)
		}
	})

	t.Run("created", func(t *testing.T) {
		backend := &fakeBackend{createSession: func(_ context.Context, _ *pb.CreateSessionRequest) (*CreateSessionResult, error) {
			return &CreateSessionResult{
				Session:          &pb.Session{Id: "sess-new", AgentSessionId: &agentID},
				AttachedExisting: false,
			}, nil
		}}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "create_session",
			Arguments: map[string]any{"repo_id": "r1", "prompt": "do it"},
		})
		if err != nil {
			t.Fatalf("call create_session: %v", err)
		}
		if res.IsError {
			t.Fatalf("create_session returned error result: %s", textOf(t, res))
		}
		out := textOf(t, res)
		if !strings.Contains(out, `"attached_existing": false`) {
			t.Errorf("created create_session result missing attached_existing=false: %s", out)
		}
		if strings.Contains(out, "send_chat_message") {
			t.Errorf("genuine create_session result must not carry the prompt-not-run note: %s", out)
		}
		// A genuine (non-attach) create that produced an agent_session_id did
		// launch an agent: agent_launched must read true.
		if !strings.Contains(out, `"agent_launched": true`) {
			t.Errorf("genuine launched create_session must report agent_launched=true: %s", out)
		}
	})

	t.Run("attached without agent chat", func(t *testing.T) {
		// An interactive session deduped before its first attach has no
		// agent_session_id; the note must not tell the caller to use a
		// send_chat_message id that does not exist.
		backend := &fakeBackend{createSession: func(_ context.Context, _ *pb.CreateSessionRequest) (*CreateSessionResult, error) {
			return &CreateSessionResult{
				Session:          &pb.Session{Id: "sess-idle"},
				AttachedExisting: true,
			}, nil
		}}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "create_session",
			Arguments: map[string]any{"repo_id": "r1", "prompt": "do it", "pr_number": 42},
		})
		if err != nil {
			t.Fatalf("call create_session: %v", err)
		}
		if res.IsError {
			t.Fatalf("create_session returned error result: %s", textOf(t, res))
		}
		out := textOf(t, res)
		if !strings.Contains(out, `"attached_existing": true`) {
			t.Errorf("attached create_session result missing attached_existing=true: %s", out)
		}
		// The fallback note must warn the chat is not yet reachable rather than
		// pointing at an absent agent_session_id.
		if !strings.Contains(out, "has not started its agent chat yet") {
			t.Errorf("idle-attach result missing the no-agent-chat fallback note: %s", out)
		}
	})
}

// TestCreateSessionSafeDefaultDetach proves the MCP handler mirrors the CLI's
// implicit --detach (BOS-498): a prompt-carrying create with no attended opt-in
// and no explicit detach/tmux is defaulted to headless so the agent actually
// runs, while attended:true and a prompt-less create both stay idle.
func TestCreateSessionSafeDefaultDetach(t *testing.T) {
	cases := []struct {
		name       string
		args       map[string]any
		wantDetach bool
	}{
		{
			name:       "prompt no flags defaults to headless",
			args:       map[string]any{"repo_id": "r1", "prompt": "do it", "title": "T"},
			wantDetach: true,
		},
		{
			name:       "attended opts into idle",
			args:       map[string]any{"repo_id": "r1", "prompt": "do it", "title": "T", "attended": true},
			wantDetach: false,
		},
		{
			name:       "prompt-less create stays idle",
			args:       map[string]any{"repo_id": "r1", "prompt": "", "title": "T"},
			wantDetach: false,
		},
		{
			name:       "explicit tmux_unattended is not overridden",
			args:       map[string]any{"repo_id": "r1", "prompt": "do it", "title": "T", "tmux_unattended": true},
			wantDetach: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var captured *pb.CreateSessionRequest
			backend := &fakeBackend{createSession: func(_ context.Context, req *pb.CreateSessionRequest) (*CreateSessionResult, error) {
				captured = req
				return &CreateSessionResult{Session: &pb.Session{Id: "sess-def"}}, nil
			}}
			cs := newConnectedClient(t, backend, Options{})
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "create_session", Arguments: tc.args})
			if err != nil {
				t.Fatalf("call create_session: %v", err)
			}
			if res.IsError {
				t.Fatalf("create_session error: %s", textOf(t, res))
			}
			if captured.GetDetach() != tc.wantDetach {
				t.Errorf("create_session Detach = %v, want %v", captured.GetDetach(), tc.wantDetach)
			}
		})
	}
}

// TestCreateSessionAgentLaunchedSignal proves the create_session result carries
// a loud agent_launched signal (BOS-498): true with no hint when the create
// started an agent (non-empty agent_session_id), false with a next_action hint
// on the idle path (attended, no agent chat).
func TestCreateSessionAgentLaunchedSignal(t *testing.T) {
	t.Run("launched", func(t *testing.T) {
		agentID := "agent-uuid-launched"
		backend := &fakeBackend{createSession: func(_ context.Context, _ *pb.CreateSessionRequest) (*CreateSessionResult, error) {
			return &CreateSessionResult{Session: &pb.Session{Id: "sess-launched", AgentSessionId: &agentID}}, nil
		}}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "create_session",
			Arguments: map[string]any{"repo_id": "r1", "prompt": "do it", "title": "T"},
		})
		if err != nil {
			t.Fatalf("call create_session: %v", err)
		}
		out := textOf(t, res)
		if !strings.Contains(out, `"agent_launched": true`) {
			t.Errorf("launched create result missing agent_launched=true: %s", out)
		}
		if strings.Contains(out, "next_action") {
			t.Errorf("launched create result must not carry a next_action hint: %s", out)
		}
	})

	t.Run("idle attended", func(t *testing.T) {
		backend := &fakeBackend{createSession: func(_ context.Context, _ *pb.CreateSessionRequest) (*CreateSessionResult, error) {
			// Attended create leaves the session idle: no agent chat yet.
			return &CreateSessionResult{Session: &pb.Session{Id: "sess-idle"}}, nil
		}}
		cs := newConnectedClient(t, backend, Options{})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "create_session",
			Arguments: map[string]any{"repo_id": "r1", "prompt": "do it", "title": "T", "attended": true},
		})
		if err != nil {
			t.Fatalf("call create_session: %v", err)
		}
		out := textOf(t, res)
		if !strings.Contains(out, `"agent_launched": false`) {
			t.Errorf("idle create result missing agent_launched=false: %s", out)
		}
		if !strings.Contains(out, "next_action") {
			t.Errorf("idle create result missing next_action hint: %s", out)
		}
		if !strings.Contains(out, "start_chat") {
			t.Errorf("idle create next_action should mention start_chat: %s", out)
		}
	})
}

// TestCreateSessionToolDescriptionDocumentsAttendedDefault proves the tool
// Description tells callers the default now launches headless when a prompt is
// supplied and that attended:true opts into the idle-until-attach behavior.
func TestCreateSessionToolDescriptionDocumentsAttendedDefault(t *testing.T) {
	cs := newConnectedClient(t, &fakeBackend{}, Options{})
	res, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	var desc string
	for _, tool := range res.Tools {
		if tool.Name == "create_session" {
			desc = tool.Description
			break
		}
	}
	if desc == "" {
		t.Fatal("create_session tool not registered")
	}
	for _, want := range []string{"attended", "headless"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("create_session description missing %q: %s", want, desc)
		}
	}
}

func TestCreateSessionToolDescriptionWarnsPlanningOnlyCallers(t *testing.T) {
	cs := newConnectedClient(t, &fakeBackend{}, Options{})
	res, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}

	var desc string
	for _, tool := range res.Tools {
		if tool.Name == "create_session" {
			desc = tool.Description
			break
		}
	}
	if desc == "" {
		t.Fatal("create_session tool not registered")
	}
	lowerDesc := strings.ToLower(desc)
	for _, want := range []string{
		"planning-only",
		"subagent",
	} {
		if !strings.Contains(lowerDesc, want) {
			t.Fatalf("create_session description missing %q: %s", want, desc)
		}
	}
	for _, want := range []string{
		"quick_chat",
		"tmux_unattended",
	} {
		if !strings.Contains(desc, want) {
			t.Fatalf("create_session description missing %q: %s", want, desc)
		}
	}
}

// TestCreateSessionToolDescriptionIsolatesTheZeroChangeGuidance proves the
// zero-change options are FINDABLE, not merely present.
//
// The sibling
// TestCreateSessionToolDescriptionWarnsPlanningOnlyCallers asserts substrings
// anywhere in the description, so it passed while both sentences sat buried
// mid-paragraph in ~2,000 characters covering dedup, attach semantics, tracker
// collisions and eight other flags — which is exactly the state that let agents
// dispatch planning runs as ordinary worktree-and-PR sessions. This test asserts
// STRUCTURE instead: the guidance is its own newline-delimited segment,
// introduced by a literal label, and short enough to read at a glance. Join the
// segment back into the paragraph, or label the whole paragraph, and this fails.
func TestCreateSessionToolDescriptionIsolatesTheZeroChangeGuidance(t *testing.T) {
	cs := newConnectedClient(t, &fakeBackend{}, Options{})
	res, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	var desc string
	for _, tool := range res.Tools {
		if tool.Name == "create_session" {
			desc = tool.Description
			break
		}
	}
	if desc == "" {
		t.Fatal("create_session tool not registered")
	}

	const label = "ZERO-CHANGE SESSIONS:"
	var segment string
	for _, line := range strings.Split(desc, "\n") {
		if strings.HasPrefix(line, label) {
			segment = line
			break
		}
	}
	if segment == "" {
		t.Fatalf("create_session description has no %q segment on its own line; the zero-change guidance must not be buried mid-paragraph: %s", label, desc)
	}

	// Without a bound, labelling the entire description would satisfy the
	// assertions below while restoring exactly the unfindability this fixes.
	const maxSegmentBytes = 400
	if got := len(segment); got > maxSegmentBytes {
		t.Fatalf("the %q segment is %d bytes; keep it <= %d so it stays scannable: %s", label, got, maxSegmentBytes, segment)
	}

	for _, want := range []string{"quick_chat", "defer_pr"} {
		if !strings.Contains(segment, want) {
			t.Fatalf("the %q segment must name %q inside the segment, not elsewhere in the description: %s", label, want, segment)
		}
	}
}

// TestStartChatToolMintsUUIDAndCallsRecordChat proves the start_chat handler
// mints a fresh valid UUID for the new chat's agent_session_id, invokes
// RecordChat with resume=false (spawning a live agent), and threads
// session_id/title/agent_name through unchanged.
func TestStartChatToolMintsUUIDAndCallsRecordChat(t *testing.T) {
	var gotSID, gotAID, gotTitle, gotAgent, gotModel, gotEffort string
	var gotResume bool
	backend := &fakeBackend{recordChat: func(_ context.Context, req *pb.RecordChatRequest) (*pb.AgentChat, error) {
		gotSID, gotAID, gotTitle, gotAgent, gotResume = req.GetSessionId(), req.GetAgentSessionId(), req.GetTitle(), req.GetAgentName(), req.GetResume()
		gotModel, gotEffort = req.GetModel(), req.GetEffort()
		// A live spawn populates tmux_session_name; start_chat requires it.
		return &pb.AgentChat{Id: "chat-sc", AgentSessionId: gotAID, TmuxSessionName: "boss-chat-" + gotAID}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})

	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "start_chat",
		Arguments: map[string]any{"session_id": "s1", "title": "Second opinion", "agent_name": "codex", "model": "gpt-5.5", "effort": "low"},
	})
	if err != nil {
		t.Fatalf("call start_chat: %v", err)
	}
	if res.IsError {
		t.Fatalf("start_chat returned error result: %s", textOf(t, res))
	}

	if gotSID != "s1" || gotTitle != "Second opinion" || gotAgent != "codex" || gotModel != "gpt-5.5" || gotEffort != "low" {
		t.Errorf("start_chat did not forward args: session_id=%q title=%q agent_name=%q model=%q effort=%q", gotSID, gotTitle, gotAgent, gotModel, gotEffort)
	}
	if gotResume {
		t.Error("start_chat must call RecordChat with resume=false (a fresh live spawn), got resume=true")
	}
	if _, err := uuid.Parse(gotAID); err != nil {
		t.Errorf("start_chat must mint a valid UUID agent_session_id, got %q: %v", gotAID, err)
	}
	// The minted id must surface in the returned chat so the caller can address it.
	if !strings.Contains(textOf(t, res), gotAID) {
		t.Errorf("start_chat result must expose the minted agent_session_id %q: %s", gotAID, textOf(t, res))
	}
}

// TestStartChatToolRejectsWhenNoLiveTmux proves start_chat fails instead of
// returning a misleading agent_session_id when RecordChat records a chat but no
// live agent was spawned (tmux unavailable on the daemon host → empty
// tmux_session_name). Otherwise a caller would be told to send_chat_message to a
// chat with no pane behind it.
func TestStartChatToolRejectsWhenNoLiveTmux(t *testing.T) {
	backend := &fakeBackend{recordChat: func(_ context.Context, req *pb.RecordChatRequest) (*pb.AgentChat, error) {
		// No TmuxSessionName: the daemon's spawn step no-oped (no tmux).
		return &pb.AgentChat{Id: "chat-sc", AgentSessionId: req.GetAgentSessionId()}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})

	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "start_chat",
		Arguments: map[string]any{"session_id": "s1"},
	})
	if err != nil {
		t.Fatalf("call start_chat: %v", err)
	}
	if !res.IsError {
		t.Fatalf("start_chat must return an error result when no live tmux chat was created, got: %s", textOf(t, res))
	}
}

// TestStartChatToolSchema asserts start_chat advertises session_id as required
// and title/agent_name as optional in its input schema over tools/list.
func TestStartChatToolSchema(t *testing.T) {
	cs := newConnectedClient(t, &fakeBackend{}, Options{})
	res, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	var tool *mcp.Tool
	for _, tl := range res.Tools {
		if tl.Name == "start_chat" {
			tool = tl
			break
		}
	}
	if tool == nil {
		t.Fatal("start_chat tool not registered")
	}

	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatalf("marshal start_chat input schema: %v", err)
	}
	var parsed struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal start_chat input schema: %v", err)
	}
	for _, field := range []string{"session_id", "title", "agent_name"} {
		if _, ok := parsed.Properties[field]; !ok {
			t.Errorf("start_chat schema missing property %q", field)
		}
	}
	reqSet := map[string]bool{}
	for _, r := range parsed.Required {
		reqSet[r] = true
	}
	if !reqSet["session_id"] {
		t.Errorf("start_chat schema must mark session_id required; required=%v", parsed.Required)
	}
	if reqSet["title"] || reqSet["agent_name"] {
		t.Errorf("start_chat schema must leave title/agent_name optional; required=%v", parsed.Required)
	}
}

func TestDeriveSessionTitle(t *testing.T) {
	long := strings.Repeat("a", 100)
	cases := []struct {
		name   string
		title  string
		prompt string
		want   string
	}{
		{"explicit title wins", "My Title", "ignored prompt", "My Title"},
		{"explicit title trimmed", "  spaced  ", "x", "spaced"},
		{"derive first line", "", "First line\nsecond line", "First line"},
		{"derive trims whitespace", "", "  hello world  \nmore", "hello world"},
		{"derive skips leading blank lines", "", "\n\n  real title\nbody", "real title"},
		{"derive truncates long line", "", long, strings.Repeat("a", maxDerivedTitleLen)},
		{"empty prompt yields empty", "", "   ", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := deriveSessionTitle(tc.title, tc.prompt); got != tc.want {
				t.Errorf("deriveSessionTitle(%q, %q) = %q, want %q", tc.title, tc.prompt, got, tc.want)
			}
		})
	}
}

// --- BOS-565: zero_output on create_cron_job / update_cron_job ---

// TestCreateCronJobForwardsZeroOutput proves an explicit zero_output=true
// reaches the create request as a set pointer.
func TestCreateCronJobForwardsZeroOutput(t *testing.T) {
	var captured *pb.CreateCronJobRequest
	backend := &fakeBackend{createCronJob: func(_ context.Context, req *pb.CreateCronJobRequest) (*pb.CronJob, error) {
		captured = req
		return &pb.CronJob{Id: "c1"}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "create_cron_job",
		Arguments: map[string]any{"repo_id": "r1", "name": "n", "prompt": "p", "schedule": "0 0 * * *", "zero_output": true},
	})
	if err != nil {
		t.Fatalf("call create_cron_job: %v", err)
	}
	if res.IsError {
		t.Fatalf("create_cron_job error: %s", textOf(t, res))
	}
	if captured.IsZeroOutput == nil {
		t.Fatal("zero_output=true should set the proto field, got nil")
	}
	if !captured.GetIsZeroOutput() {
		t.Errorf("zero_output=true not forwarded, got %v", captured.GetIsZeroOutput())
	}
}

// TestCreateCronJobOmitZeroOutputLeavesUnset proves omitting zero_output leaves
// the optional proto field nil rather than sending an explicit false.
func TestCreateCronJobOmitZeroOutputLeavesUnset(t *testing.T) {
	var captured *pb.CreateCronJobRequest
	backend := &fakeBackend{createCronJob: func(_ context.Context, req *pb.CreateCronJobRequest) (*pb.CronJob, error) {
		captured = req
		return &pb.CronJob{Id: "c1"}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "create_cron_job",
		Arguments: map[string]any{"repo_id": "r1", "name": "n", "prompt": "p", "schedule": "0 0 * * *"},
	})
	if err != nil {
		t.Fatalf("call create_cron_job: %v", err)
	}
	if res.IsError {
		t.Fatalf("create_cron_job error: %s", textOf(t, res))
	}
	if captured.IsZeroOutput != nil {
		t.Errorf("omitted zero_output should leave proto field nil, got %v", *captured.IsZeroOutput)
	}
}

// TestUpdateCronJobForwardsZeroOutputFalse proves an explicit false is
// distinguishable from omission on update: it must arrive as a set pointer so a
// caller can actually turn the flag off.
func TestUpdateCronJobForwardsZeroOutputFalse(t *testing.T) {
	var captured *pb.UpdateCronJobRequest
	backend := &fakeBackend{updateCronJob: func(_ context.Context, req *pb.UpdateCronJobRequest) (*pb.CronJob, error) {
		captured = req
		return &pb.CronJob{Id: "c1"}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "update_cron_job",
		Arguments: map[string]any{"id": "c1", "zero_output": false},
	})
	if err != nil {
		t.Fatalf("call update_cron_job: %v", err)
	}
	if res.IsError {
		t.Fatalf("update_cron_job error: %s", textOf(t, res))
	}
	if captured.IsZeroOutput == nil {
		t.Fatal("zero_output=false should set the proto field, got nil")
	}
	if captured.GetIsZeroOutput() {
		t.Errorf("zero_output=false not forwarded, got true")
	}
}

// TestUpdateCronJobOmitZeroOutputLeavesUnset is the present-only half: an update
// that does not name zero_output must not clobber the stored value.
func TestUpdateCronJobOmitZeroOutputLeavesUnset(t *testing.T) {
	var captured *pb.UpdateCronJobRequest
	backend := &fakeBackend{updateCronJob: func(_ context.Context, req *pb.UpdateCronJobRequest) (*pb.CronJob, error) {
		captured = req
		return &pb.CronJob{Id: "c1"}, nil
	}}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "update_cron_job",
		Arguments: map[string]any{"id": "c1", "name": "x"},
	})
	if err != nil {
		t.Fatalf("call update_cron_job: %v", err)
	}
	if res.IsError {
		t.Fatalf("update_cron_job error: %s", textOf(t, res))
	}
	if captured.IsZeroOutput != nil {
		t.Errorf("omitted zero_output should leave proto field nil, got %v", *captured.IsZeroOutput)
	}
}

// TestCreateSessionToolDescriptionSaysACancelledCreateStillCreates pins the
// BOS-720 contract correction. The tool still waits for the settled session, so
// "drains setup and returns the final session" stays true — what changed is the
// implied promise that the DAEMON blocks. It does not, and a caller that
// cancels mid-call no longer cancels the create.
func TestCreateSessionToolDescriptionSaysACancelledCreateStillCreates(t *testing.T) {
	cs := newConnectedClient(t, &fakeBackend{}, Options{})
	res, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	var desc string
	for _, tool := range res.Tools {
		if tool.Name == "create_session" {
			desc = tool.Description
			break
		}
	}
	if desc == "" {
		t.Fatal("create_session tool not registered")
	}
	const want = "the create continues on the daemon even if this call is cancelled"
	if !strings.Contains(desc, want) {
		t.Fatalf("create_session description missing %q: %s", want, desc)
	}
}

func TestSendChatMessageObservesTurnStartForEverySubmitMode(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
	}{
		{
			name: "submit omitted",
			args: map[string]any{"agent_session_id": "agent-omitted", "message": "prefill"},
		},
		{
			name: "submit false",
			args: map[string]any{"agent_session_id": "agent-false", "message": "prefill", "submit": false},
		},
		{
			name: "submit true",
			args: map[string]any{"agent_session_id": "agent-true", "message": "run", "submit": true},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend := &fakeBackend{sendChatMessage: func(_ context.Context, req *pb.SendChatMessageRequest) (*pb.SendChatMessageResponse, error) {
				if !req.GetShouldObserveTurnStart() {
					return nil, fmt.Errorf("ShouldObserveTurnStart = false for args %+v", tc.args)
				}
				return &pb.SendChatMessageResponse{
					TmuxSessionName: "tmux-" + req.GetAgentSessionId(),
					Delivered:       true,
					TurnStartState:  pb.SendChatMessageResponse_TURN_START_STATE_UNOBSERVABLE,
				}, nil
			}}
			cs := newConnectedClient(t, backend, Options{})

			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      "send_chat_message",
				Arguments: tc.args,
			})
			if err != nil {
				t.Fatalf("call send_chat_message: %v", err)
			}
			if res.IsError {
				t.Fatalf("send_chat_message error: %s", textOf(t, res))
			}
		})
	}
}

// TestSendChatMessageSubmitDefaultsToTrue pins the BOS-1270 contract at the
// local MCP adapter: an omitted submit resolves to true (Enter + verify), not
// to the prefill it used to mean. The two explicit arms guard the flip from
// swallowing caller intent — a driver that deliberately stages a composer
// message by passing submit:false must still get a prefill.
//
// The assertion is on the resolved pb.SendChatMessageRequest the adapter hands
// the backend, because that request is where omission stops being
// representable: the daemon sees a plain bool and cannot tell "omitted" from
// "false". The default therefore has to be applied here or nowhere.
func TestSendChatMessageSubmitDefaultsToTrue(t *testing.T) {
	cases := []struct {
		name       string
		args       map[string]any
		wantSubmit bool
	}{
		{
			name:       "omitted submits and verifies",
			args:       map[string]any{"agent_session_id": "agent-1", "message": "do the thing"},
			wantSubmit: true,
		},
		{
			name:       "explicit true submits and verifies",
			args:       map[string]any{"agent_session_id": "agent-1", "message": "do the thing", "submit": true},
			wantSubmit: true,
		},
		{
			name:       "explicit false only prefills",
			args:       map[string]any{"agent_session_id": "agent-1", "message": "stage for later", "submit": false},
			wantSubmit: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got *pb.SendChatMessageRequest
			backend := &fakeBackend{sendChatMessage: func(_ context.Context, req *pb.SendChatMessageRequest) (*pb.SendChatMessageResponse, error) {
				got = req
				return &pb.SendChatMessageResponse{TmuxSessionName: "tmux-1", Delivered: true}, nil
			}}
			cs := newConnectedClient(t, backend, Options{})

			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      "send_chat_message",
				Arguments: tc.args,
			})
			if err != nil {
				t.Fatalf("call send_chat_message: %v", err)
			}
			if res.IsError {
				t.Fatalf("send_chat_message error: %s", textOf(t, res))
			}
			if got == nil {
				t.Fatal("backend.SendChatMessage was never called")
			}
			if got.GetSubmit() != tc.wantSubmit {
				t.Errorf("resolved Submit = %v, want %v (args %+v)", got.GetSubmit(), tc.wantSubmit, tc.args)
			}
		})
	}
}

func TestSendChatMessageResultNamesTurnStartAndDeliveryStates(t *testing.T) {
	cases := []struct {
		name      string
		turnStart pb.SendChatMessageResponse_TurnStartState
		delivery  pb.SendChatMessageResponse_DeliveryState
	}{
		{
			name:      "observed",
			turnStart: pb.SendChatMessageResponse_TURN_START_STATE_OBSERVED,
			delivery:  pb.SendChatMessageResponse_DELIVERY_STATE_SUBMITTED,
		},
		{
			name:      "not observed",
			turnStart: pb.SendChatMessageResponse_TURN_START_STATE_NOT_OBSERVED,
			delivery:  pb.SendChatMessageResponse_DELIVERY_STATE_NOT_SUBMITTED,
		},
		{
			name:      "unobservable",
			turnStart: pb.SendChatMessageResponse_TURN_START_STATE_UNOBSERVABLE,
			delivery:  pb.SendChatMessageResponse_DELIVERY_STATE_QUEUED,
		},
		{
			name:      "zero values",
			turnStart: pb.SendChatMessageResponse_TURN_START_STATE_UNSPECIFIED,
			delivery:  pb.SendChatMessageResponse_DELIVERY_STATE_UNSPECIFIED,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend := &fakeBackend{sendChatMessage: func(_ context.Context, req *pb.SendChatMessageRequest) (*pb.SendChatMessageResponse, error) {
				return &pb.SendChatMessageResponse{
					TmuxSessionName: "tmux-state",
					Delivered:       true,
					TurnStartState:  tc.turnStart,
					DeliveryState:   tc.delivery,
				}, nil
			}}
			cs := newConnectedClient(t, backend, Options{})

			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      "send_chat_message",
				Arguments: map[string]any{"agent_session_id": "agent-state", "message": "hello"},
			})
			if err != nil {
				t.Fatalf("call send_chat_message: %v", err)
			}
			if res.IsError {
				t.Fatalf("send_chat_message error: %s", textOf(t, res))
			}

			var out map[string]any
			if err := json.Unmarshal([]byte(textOf(t, res)), &out); err != nil {
				t.Fatalf("unmarshal result %q: %v", textOf(t, res), err)
			}
			if got := out["turn_start_state_name"]; got != tc.turnStart.String() || got == "" {
				t.Fatalf("turn_start_state_name = %v, want %q in %s", got, tc.turnStart.String(), textOf(t, res))
			}
			if got := out["delivery_state_name"]; got != tc.delivery.String() || got == "" {
				t.Fatalf("delivery_state_name = %v, want %q in %s", got, tc.delivery.String(), textOf(t, res))
			}
		})
	}
}

// TestRepoWorktreeBaseDirArgumentScope pins BOS-1344's schema decision: only
// update_repo carries worktree_base_dir. register_repo and clone_and_register_repo
// rely on the daemon defaulting an omitted base from global settings, so every
// schema byte there would be re-paid every turn for no capability.
func TestRepoWorktreeBaseDirArgumentScope(t *testing.T) {
	want := map[string]bool{"update_repo": true, "register_repo": false, "clone_and_register_repo": false}
	seen := map[string]bool{}
	for _, tool := range listedToolDefinitions(t, Options{}) {
		wantArg, ok := want[tool.Name]
		if !ok {
			continue
		}
		seen[tool.Name] = true
		schema, _ := tool.InputSchema.(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		if _, has := props["worktree_base_dir"]; has != wantArg {
			t.Errorf("%s schema has worktree_base_dir = %v, want %v", tool.Name, has, wantArg)
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("tool %s not listed", name)
		}
	}
}

// --- BOS-1443: concurrency_policy on create_cron_job / update_cron_job ---

// callCronTool calls a cron tool against a fake backend and returns the
// captured create and update requests plus the tool result.
func callCronTool(t *testing.T, tool string, args map[string]any) (*pb.CreateCronJobRequest, *pb.UpdateCronJobRequest, *mcp.CallToolResult) {
	t.Helper()
	var created *pb.CreateCronJobRequest
	var updated *pb.UpdateCronJobRequest
	backend := &fakeBackend{
		createCronJob: func(_ context.Context, req *pb.CreateCronJobRequest) (*pb.CronJob, error) {
			created = req
			return &pb.CronJob{Id: "c1"}, nil
		},
		updateCronJob: func(_ context.Context, req *pb.UpdateCronJobRequest) (*pb.CronJob, error) {
			updated = req
			return &pb.CronJob{Id: "c1"}, nil
		},
	}
	cs := newConnectedClient(t, backend, Options{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", tool, err)
	}
	return created, updated, res
}

func TestCronJobToolsForwardConcurrencyPolicy(t *testing.T) {
	for _, tt := range []struct {
		value string
		want  pb.CronJobConcurrencyPolicy
	}{
		{"skip", pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_SKIP},
		{"cancel_in_progress", pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_CANCEL_IN_PROGRESS},
		{"allow_concurrent", pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_ALLOW_CONCURRENT},
		// Lenient like the CLI: the hyphenated spelling and any case match too.
		{"Allow-Concurrent", pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_ALLOW_CONCURRENT},
	} {
		t.Run("create/"+tt.value, func(t *testing.T) {
			created, _, res := callCronTool(t, "create_cron_job", map[string]any{
				"repo_id": "r1", "name": "n", "prompt": "p", "schedule": "0 0 * * *", "concurrency_policy": tt.value,
			})
			if res.IsError {
				t.Fatalf("create_cron_job error: %s", textOf(t, res))
			}
			if created.ConcurrencyPolicy == nil {
				t.Fatal("concurrency_policy should set the proto field, got nil")
			}
			if got := created.GetConcurrencyPolicy(); got != tt.want {
				t.Errorf("ConcurrencyPolicy = %v, want %v", got, tt.want)
			}
		})
		t.Run("update/"+tt.value, func(t *testing.T) {
			_, updated, res := callCronTool(t, "update_cron_job", map[string]any{"id": "c1", "concurrency_policy": tt.value})
			if res.IsError {
				t.Fatalf("update_cron_job error: %s", textOf(t, res))
			}
			if updated.ConcurrencyPolicy == nil {
				t.Fatal("concurrency_policy should set the proto field, got nil")
			}
			if got := updated.GetConcurrencyPolicy(); got != tt.want {
				t.Errorf("ConcurrencyPolicy = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestCronJobToolsOmitConcurrencyPolicyLeavesUnset: omitted means nil, so create
// gets the server default (skip) and update leaves the stored value alone.
func TestCronJobToolsOmitConcurrencyPolicyLeavesUnset(t *testing.T) {
	created, _, res := callCronTool(t, "create_cron_job", map[string]any{
		"repo_id": "r1", "name": "n", "prompt": "p", "schedule": "0 0 * * *",
	})
	if res.IsError {
		t.Fatalf("create_cron_job error: %s", textOf(t, res))
	}
	if created.ConcurrencyPolicy != nil {
		t.Errorf("omitted concurrency_policy should leave the create field nil, got %v", *created.ConcurrencyPolicy)
	}

	_, updated, res := callCronTool(t, "update_cron_job", map[string]any{"id": "c1", "name": "x"})
	if res.IsError {
		t.Fatalf("update_cron_job error: %s", textOf(t, res))
	}
	if updated.ConcurrencyPolicy != nil {
		t.Errorf("omitted concurrency_policy should leave the update field nil, got %v", *updated.ConcurrencyPolicy)
	}
}

// TestCronJobToolsRejectUnknownConcurrencyPolicy: an unknown value is an error
// naming the valid values, and never reaches the backend.
func TestCronJobToolsRejectUnknownConcurrencyPolicy(t *testing.T) {
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"create_cron_job", map[string]any{"repo_id": "r1", "name": "n", "prompt": "p", "schedule": "0 0 * * *", "concurrency_policy": "queue"}},
		{"update_cron_job", map[string]any{"id": "c1", "concurrency_policy": "queue"}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			created, updated, res := callCronTool(t, tc.tool, tc.args)
			if !res.IsError {
				t.Fatalf("%s accepted concurrency_policy=queue", tc.tool)
			}
			msg := textOf(t, res)
			for _, want := range []string{"queue", "skip", "cancel_in_progress", "allow_concurrent"} {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q does not name %q", msg, want)
				}
			}
			if created != nil || updated != nil {
				t.Error("an invalid concurrency_policy must not reach the backend")
			}
		})
	}
}
