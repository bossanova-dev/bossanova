package upstream

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	sealKeyA    = bytes.Repeat([]byte{0xa}, 32)
	sealKeyB    = bytes.Repeat([]byte{0xb}, 32)
	sealKeyUser = bytes.Repeat([]byte{0xc}, 32)
)

type commandKeys struct {
	userID string
	orgs   map[string]string
	keys   map[string][]byte
	opens  *atomic.Int32
}

func (k commandKeys) SessionScope(org, origin string) (contentkeys.SessionScope, bool) {
	if org == "" {
		org = k.orgs[origin]
	}
	if org == "" {
		return contentkeys.SessionScope{}, false
	}
	scope := contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: org}
	if k.userID != "" && org == k.userID {
		scope = contentkeys.Scope{Kind: contentkey.ScopeUser, ID: k.userID}
	}
	return contentkeys.SessionScope{OrganizationID: org, OwnerUserID: "owner", Scope: scope}, true
}
func (k commandKeys) PersonalScope() (contentkeys.SessionScope, bool) {
	scope, ok := k.UserScope()
	return contentkeys.SessionScope{OrganizationID: "personal", OwnerUserID: k.userID, Scope: scope}, ok
}
func (k commandKeys) UserScope() (contentkeys.Scope, bool) {
	if k.userID == "" {
		return contentkeys.Scope{}, false
	}
	return contentkeys.Scope{Kind: contentkey.ScopeUser, ID: k.userID}, true
}
func (k commandKeys) SealingKey(s contentkeys.Scope) ([]byte, contentkey.KeyRef, bool) {
	key, ok := k.keys[s.ID]
	return key, contentkey.KeyRef{ScopeKind: s.Kind, ScopeID: s.ID, Version: 1}, ok
}
func (k commandKeys) Key(ref contentkey.KeyRef) ([]byte, bool) {
	k.opens.Add(1)
	key, ok := k.keys[ref.ScopeID]
	return bytes.Clone(key), ok && ref.Version == 1
}
func (k commandKeys) AllowsPlaintext(contentkeys.Scope) bool { return false }
func (k commandKeys) AllowsUnscopedPlaintext() bool          { return false }
func (k commandKeys) Reopened() uint64                       { return 0 }

func sealingClient() (*StreamClient, *fakeCommandHandler, commandKeys) {
	handler := &fakeCommandHandler{session: &pb.Session{Id: "sa"}, sendResult: &pb.SendChatMessageResponse{Delivered: true}}
	targets := &targetFixture{objects: map[targetKey]CommandTargetObject{
		{"repo", "a"}: {RepoID: "a", OriginURL: "https://github.com/acme/a"}, {"repo", "b"}: {RepoID: "b", OriginURL: "https://github.com/acme/b"},
		{"session", "sa"}: {RepoID: "a"}, {"session", "sb"}: {RepoID: "b"},
		{"chat", "ca"}: {RepoID: "a", SessionID: "sa"}, {"chat", "ca2"}: {RepoID: "a", SessionID: "sa"}, {"chat", "cb"}: {RepoID: "b", SessionID: "sb"},
		{"cron", "ja"}: {RepoID: "a"}, {"repo-name", "acme/a"}: {RepoID: "a"},
	}}
	client := NewStreamClient(StreamClientConfig{Logger: zerolog.Nop(), CommandHandler: handler, TargetObjects: targets,
		CloudControl: switchOffPolicy(targetPolicy{machine: config.CloudControlReadOnly, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})})
	keys := commandKeys{
		userID: "user-1",
		orgs:   map[string]string{"https://github.com/acme/a": "org-a", "https://github.com/acme/b": "org-b"},
		keys:   map[string][]byte{"org-a": sealKeyA, "org-b": sealKeyB, "user-1": sealKeyUser},
		opens:  &atomic.Int32{},
	}
	client.contentKeys = keys
	return client, handler, keys
}

func sealRequest[T any, M envelope.Message[T]](t *testing.T, req M, org string, key []byte, fields []string) *pb.SealedBody {
	t.Helper()
	ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: org, KeyVersion: 1}
	sealed, err := envelope.Seal(req, ref, fields, cloudBodySealer{key: key})
	if err != nil {
		t.Fatal(err)
	}
	reflected := M(sealed).ProtoReflect()
	body, _ := reflected.Get(reflected.Descriptor().Fields().ByName(envelope.SealedBodyFieldName)).Message().Interface().(*pb.SealedBody)
	return body
}

func sendCommand(agent string, body *pb.SealedBody) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{CommandId: "cmd-" + agent, Cmd: &pb.OrchestratorCommand_SendChatMessage{SendChatMessage: &pb.SendChatMessageCommand{AgentSessionId: agent, Submit: true, SealedBody: body}}}
}

func dispatchResult(t *testing.T, c *StreamClient, cmd *pb.OrchestratorCommand) *pb.CommandResult {
	t.Helper()
	out := make(chan *pb.DaemonEvent, 4)
	ev := c.dispatchCommand(t.Context(), cmd, out)
	if ev == nil {
		ev = recvEvent(t, out)
	}
	redactor := c.newCloudRedactor()
	redactor.scope, redactor.sealedScope, redactor.keepErrorText = c.takeResultScope(ev)
	ev = proto.CloneOf(ev)
	redactor.redactForCloud(t.Context(), ev)
	return ev.GetResult()
}

func TestOpensSealedCommandArm(t *testing.T) {
	const secret = "deploy the secret plan"
	t.Run("opens under the repository's organization", func(t *testing.T) {
		c, handler, _ := sealingClient()
		body := sealRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "ca", Message: secret}, "org-a", sealKeyA, []string{"agent_session_id"})
		result := dispatchResult(t, c, sendCommand("ca", body))
		if !result.GetOk() || handler.sendMessage != secret || handler.sendAgentID != "ca" {
			t.Fatalf("result %v, handler got %q for %q", result, handler.sendMessage, handler.sendAgentID)
		}
	})
	t.Run("opens a sealed cron create into its arm", func(t *testing.T) {
		c, handler, _ := sealingClient()
		handler.createCronResult = &pb.CreateCronJobResponse{CronJob: &pb.CronJob{Id: "new", RepoId: "a"}}
		body := sealRequest(t, &pb.ProxyCreateCronJobRequest{RepoId: "a", Prompt: secret, GateCommand: "make gate"}, "org-a", sealKeyA, []string{"repo_id"})
		result := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "cron", Cmd: &pb.OrchestratorCommand_CreateCronJob{CreateCronJob: &pb.CreateCronJobCommand{RepoId: "a", Name: "nightly", SealedBody: body}}})
		got := handler.createCronCmd
		if !result.GetOk() || got.GetPrompt() != secret || got.GetGateCommand() != "make gate" || got.GetName() != "nightly" || got.GetSealedBody() != nil {
			t.Fatalf("result %v, handler got %v", result, got)
		}
	})
	for name, body := range map[string]func(t *testing.T) *pb.SealedBody{
		"sealed under another organization": func(t *testing.T) *pb.SealedBody {
			return sealRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "ca", Message: secret}, "org-b", sealKeyB, []string{"agent_session_id"})
		},
		"sealed for another chat": func(t *testing.T) *pb.SealedBody {
			return sealRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "ca2", Message: secret}, "org-a", sealKeyA, []string{"agent_session_id"})
		},
		"sealed as another request": func(t *testing.T) *pb.SealedBody {
			return sealRequest(t, &pb.ProxyCreateSessionRequest{Title: secret}, "org-a", sealKeyA, nil)
		},
	} {
		t.Run("refuses a body "+name, func(t *testing.T) {
			c, handler, _ := sealingClient()
			result := dispatchResult(t, c, sendCommand("ca", body(t)))
			if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
				t.Fatalf("result = %v, want a FAILED_PRECONDITION refusal", result)
			}
			if result.GetError() != sealedCommandRefusal || strings.Contains(result.String(), secret) {
				t.Fatalf("refusal exposes content or changed text: %v", result)
			}
			if handler.sendMessage != "" || handler.sendAgentID != "" {
				t.Fatal("refused command reached the handler")
			}
		})
	}
}

func TestRefusedCommandIsNotOpened(t *testing.T) {
	c, handler, keys := sealingClient()
	body := sealRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "cb", Message: "private words"}, "org-b", sealKeyB, []string{"agent_session_id"})
	result := dispatchResult(t, c, sendCommand("cb", body))
	if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
		t.Fatalf("result = %v, want a cloud control refusal", result)
	}
	cronBody := sealRequest(t, &pb.ProxyCreateCronJobRequest{RepoId: "b", Prompt: "private prompt"}, "org-b", sealKeyB, []string{"repo_id"})
	result = dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "cron", Cmd: &pb.OrchestratorCommand_CreateCronJob{CreateCronJob: &pb.CreateCronJobCommand{RepoId: "b", SealedBody: cronBody}}})
	if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
		t.Fatalf("cron result = %v, want a cloud control refusal", result)
	}
	if n := keys.opens.Load(); n != 0 {
		t.Fatalf("a refused command read a content key %d time(s)", n)
	}
	if handler.sendMessage != "" || handler.createCronCmd != nil {
		t.Fatal("a refused command reached the handler")
	}
}

func openResult[T any, M envelope.Message[T]](t *testing.T, msg M, fields []string) M {
	t.Helper()
	opened, err := envelope.Open(msg, fields, cloudBodySealer{key: sealKeyA})
	if err != nil {
		t.Fatalf("open %T: %v", msg, err)
	}
	return M(opened)
}

func TestSealsContentResults(t *testing.T) {
	c, handler, _ := sealingClient()
	handler.transcript = &pb.GetChatTranscriptResponse{Exists: true, FinalAssistantText: "transcript secret", Messages: []*pb.ChatMessage{{Text: "message secret"}}, Reason: "reason secret"}
	handler.issues = &pb.ListTrackerIssuesResponse{Issues: []*pb.TrackerIssue{{ExternalId: "ENG-1", Url: "https://t/ENG-1", Title: "Issue", Description: "issue secret"}}}
	handler.getCronJobResult = &pb.GetCronJobResponse{CronJob: &pb.CronJob{Id: "ja", RepoId: "a", Name: "nightly", Prompt: "cron secret", GateCommand: "gate secret"}}
	handler.createGithubCallbackResult = &pb.CreateGitHubCallbackResponse{GithubCallback: &pb.GitHubCallback{Id: "cb-1", TargetChatId: "ca", Message: "callback secret"}}

	transcript := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "tr", Cmd: &pb.OrchestratorCommand_GetChatTranscript{GetChatTranscript: &pb.GetChatTranscriptCommand{SessionId: "sa", AgentSessionId: "ca"}}}).GetGetChatTranscript()
	if !transcript.GetExists() || len(transcript.GetMessages()) != 0 || transcript.GetFinalAssistantText() != "" || transcript.GetReason() != "" || transcript.GetSealedBody() == nil {
		t.Fatalf("transcript left bossd in plaintext or dropped header: %v", transcript)
	}
	if got := openResult(t, transcript, transcriptIdentityFields); got.GetFinalAssistantText() != "transcript secret" || len(got.GetMessages()) != 1 || got.GetMessages()[0].GetText() != "message secret" || got.GetReason() != "reason secret" {
		t.Fatalf("opened transcript = %v", got)
	}
	privClient, _, _ := sealingClient()
	privClient.cloudControl = fixedCloudControl("private")
	privRedactor := privClient.newCloudRedactor()
	privRedactor.scope = []string{"a"}
	privTranscript := &pb.GetChatTranscriptResponse{Exists: true, FinalAssistantText: "private secret", Messages: []*pb.ChatMessage{{Text: "private message"}}, Reason: "private reason"}
	privRedactor.redactForCloud(t.Context(), privTranscript)
	if !privTranscript.GetExists() || len(privTranscript.GetMessages()) != 0 || privTranscript.GetFinalAssistantText() != "" || privTranscript.GetReason() != "" || privTranscript.GetSealedBody() != nil {
		t.Fatalf("private transcript leaked or sealed: %v", privTranscript)
	}

	listResp := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "issues", Cmd: &pb.OrchestratorCommand_ListTrackerIssues{ListTrackerIssues: &pb.ListTrackerIssuesCommand{RepoId: "a"}}}).GetListTrackerIssues()
	issue := listResp.GetIssues()[0]
	t.Logf("redacted ProxyListTrackerIssuesResponse: %s", protojson.Format(&pb.ProxyListTrackerIssuesResponse{Issues: listResp.GetIssues()}))
	if issue.GetDescription() != "" || issue.GetTitle() != "" || issue.GetUrl() != "" || issue.GetExternalId() != "ENG-1" || issue.GetSealedBody() == nil {
		t.Fatalf("tracker issue left bossd in plaintext or dropped header: %v", issue)
	}
	if got := openResult(t, issue, []string{"external_id"}); got.GetDescription() != "issue secret" || got.GetTitle() != "Issue" || got.GetUrl() != "https://t/ENG-1" {
		t.Fatalf("opened tracker issue = %v", got)
	}

	job := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "job", Cmd: &pb.OrchestratorCommand_GetCronJob{GetCronJob: &pb.GetCronJobCommand{Id: "ja"}}}).GetGetCronJob().GetCronJob()
	if job.GetPrompt() != "" || job.GetGateCommand() != "" || job.GetSealedBody() == nil || job.GetName() != "nightly" {
		t.Fatalf("cron job left bossd in plaintext or dropped header: %v", job)
	}
	if got := openResult(t, job, cronJobIdentityFields); got.GetPrompt() != "cron secret" || got.GetGateCommand() != "gate secret" {
		t.Fatalf("opened cron job = %v", got)
	}

	callback := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "cb", Cmd: &pb.OrchestratorCommand_CreateGithubCallback{CreateGithubCallback: &pb.CreateGitHubCallbackCommand{TargetChatId: "ca", RepoOwner: "acme", RepoName: "a", Message: "callback secret"}}}).GetCreateGithubCallback().GetGithubCallback()
	if callback.GetMessage() != "" || callback.GetSealedBody() == nil {
		t.Fatalf("callback left bossd in plaintext: %v", callback)
	}
	if got := openResult(t, callback, callbackIdentityFields); got.GetMessage() != "callback secret" {
		t.Fatalf("opened callback = %v", got)
	}

	handler.returnErr = errors.New("send failed: error secret")
	body := sealRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "ca", Message: "hello"}, "org-a", sealKeyA, []string{"agent_session_id"})
	failed := dispatchResult(t, c, sendCommand("ca", body))
	if failed.GetOk() || failed.GetError() != "" || failed.GetSealedError() == nil {
		t.Fatalf("sealed command's error left bossd in plaintext: %v", failed)
	}
	if got := openResult(t, failed.GetSealedError(), commandErrorIdentityFields); !strings.Contains(got.GetError(), "error secret") || got.GetCommandId() != failed.GetCommandId() {
		t.Fatalf("opened error = %v", got)
	}
}

func TestCronJobResultSealing_ScheduledJobs_AC293701(t *testing.T) {
	for _, tc := range []struct {
		name     string
		repo     string
		mode     string
		required bool
		sealed   bool
	}{
		{name: "key ready seals under id and repo_id", repo: "a", sealed: true},
		{name: "key ready seals under the encryption switch", repo: "a", required: true, sealed: true},
		{name: "private repo stays blank without a sealed body", repo: "a", mode: "private"},
		{name: "unknown scope without plaintext leaves the header only", repo: "unmapped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := sealingClient()
			c.targetObjects.(*targetFixture).objects[targetKey{"repo", "unmapped"}] = CommandTargetObject{RepoID: "unmapped", OriginURL: "https://github.com/acme/unmapped"}
			policy := targetPolicy{machine: config.CloudControlReadOnly, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}}
			switch {
			case tc.mode != "":
				c.cloudControl = switchOffPolicy(fixedCloudControl(tc.mode))
			case tc.required:
				c.cloudControl = switchOnPolicy(policy)
			}
			job := &pb.CronJob{Id: "ja", RepoId: tc.repo, Name: "nightly", Schedule: "@daily", Prompt: "cron secret", GateCommand: "gate secret"}
			c.newCloudRedactor().redactForCloud(t.Context(), job)
			if job.GetPrompt() != "" || job.GetGateCommand() != "" {
				t.Fatalf("cron job body left bossd in plaintext: %v", job)
			}
			if job.GetId() != "ja" || job.GetRepoId() != tc.repo || job.GetName() != "nightly" || job.GetSchedule() != "@daily" {
				t.Fatalf("cron job header changed: %v", job)
			}
			if !tc.sealed {
				if job.GetSealedBody() != nil {
					t.Fatalf("cron job carries a sealed body: %v", job)
				}
				return
			}
			if job.GetSealedBody() == nil {
				t.Fatalf("cron job not sealed: %v", job)
			}
			if got := openResult(t, job, []string{"id", "repo_id"}); got.GetPrompt() != "cron secret" || got.GetGateCommand() != "gate secret" {
				t.Fatalf("opened cron job = %v", got)
			}
			moved := proto.CloneOf(job)
			moved.RepoId = "b"
			if _, err := envelope.Open(moved, []string{"id", "repo_id"}, cloudBodySealer{key: sealKeyA}); err == nil {
				t.Fatal("sealed cron job opened under another repository")
			}
		})
	}
}

func TestCommandErrorSealing_TerminalEncryption_AC297501(t *testing.T) {
	const secretErr = "send failed: /Users/dave/secret/path"

	t.Run("seals_plaintext_and_sealed_command_errors_with_switch_off", func(t *testing.T) {
		for _, sealedCmd := range []bool{false, true} {
			name := "plaintext_command"
			if sealedCmd {
				name = "sealed_command"
			}
			t.Run(name, func(t *testing.T) {
				c, handler, _ := sealingClient()
				handler.returnErr = errors.New(secretErr)
				var body *pb.SealedBody
				if sealedCmd {
					body = sealRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "ca", Message: "hello"}, "org-a", sealKeyA, []string{"agent_session_id"})
				}
				failed := dispatchResult(t, c, sendCommand("ca", body))
				if failed.GetOk() || failed.GetError() != "" || failed.GetSealedError().GetSealedBody() == nil {
					t.Fatalf("error = %v, want sealed_error with empty plaintext", failed)
				}
				if got := openResult(t, failed.GetSealedError(), commandErrorIdentityFields); got.GetError() != secretErr || got.GetCommandId() != failed.GetCommandId() {
					t.Fatalf("opened error = %v, want %q", got, secretErr)
				}
			})
		}
	})

	t.Run("seals_command_errors_with_switch_on", func(t *testing.T) {
		c, _, _ := sealingClient()
		c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlFull, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})
		res := &pb.CommandResult{CommandId: "cmd-on", Error: secretErr, ErrorCode: pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION}
		r := c.newCloudRedactor()
		r.scope = []string{"a"}
		r.redactForCloud(t.Context(), res)
		if res.GetError() != "" || res.GetSealedError().GetSealedBody() == nil {
			t.Fatalf("switch-on error = %v, want sealed_error", res)
		}
		if got := openResult(t, res.GetSealedError(), commandErrorIdentityFields); got.GetError() != secretErr {
			t.Fatalf("opened error = %q, want %q", got.GetError(), secretErr)
		}
	})

	t.Run("exempt_codes_keep_text_in_every_mode", func(t *testing.T) {
		exempt := []struct {
			name string
			code pb.CommandResult_ErrorCode
			text string
		}{
			{"cloud_control_disabled", pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED, "cloud control disabled on mac-mini"},
			{"unimplemented", pb.CommandResult_ERROR_CODE_UNIMPLEMENTED, "command unsupported on mac-mini"},
			{"device_verification_required", pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED, daemoncaps.DeviceVerificationRequiredText("mac-mini")},
		}
		for _, encRequired := range []bool{false, true} {
			for _, tc := range exempt {
				c, _, _ := sealingClient()
				if encRequired {
					c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlFull, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})
				}
				res := &pb.CommandResult{CommandId: "cmd-exempt", Error: tc.text, ErrorCode: tc.code}
				r := c.newCloudRedactor()
				r.scope = []string{"a"}
				r.redactForCloud(t.Context(), res)
				if res.GetError() != tc.text || res.GetErrorCode() != tc.code || res.GetSealedError() != nil {
					t.Fatalf("encRequired=%v %s: got %v, want preserved plaintext and code", encRequired, tc.name, res)
				}
			}
		}
	})

	t.Run("real_admission_and_sealed_body_refusals_keep_plaintext", func(t *testing.T) {
		now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
		ownerPub, ownerKey := viewerCommandTestKeyPair(0x41)
		identityKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x55}, ed25519.SeedSize))
		pr := 12
		wrongOrgSend := sealRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "ca", Message: "secret"}, "org-b", sealKeyB, []string{"agent_session_id"})
		wrongOrgUsage := sealRequest(t, &pb.AgentAccountUsageReport{LocalAgentAccountId: "local-a"}, "org-b", sealKeyB, nil)

		for _, encRequired := range []bool{false, true} {
			setup := func() (*StreamClient, *sharedUsageCapture) {
				c, _, _ := sealingClient()
				c.hostname = "mac-mini"
				c.daemonID = "daemon"
				c.deviceRoster = stubEnrolledRoster{hasOther: true}
				approvals := &viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{
					"owner": {ViewerDeviceID: "owner", SigningPublicKey: ownerPub},
				}}
				c.viewerCommands = NewViewerCommandVerifier(approvals, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
				capture := &sharedUsageCapture{}
				c.usageShare, c.usageRecorder = capture, capture
				c.proofPageKeys = ProofPageKeyConfig{
					IdentityKey: identityKey,
					Sessions:    proofKeySessionStub{"sa": {ID: "sa", RepoID: "a", PRNumber: &pr}},
					Links:       proofKeyLinkStub{},
					SealingKeys: approvals,
				}
				policy := targetPolicy{machine: config.CloudControlFull, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull, "b": config.CloudControlReadOnly}}
				if encRequired {
					c.cloudControl = switchOnPolicy(policy)
				} else {
					c.cloudControl = switchOffPolicy(policy)
				}
				return c, capture
			}

			c, _ := setup()
			ccRes := dispatchResult(t, c, sendCommand("cb", nil))
			wantCCCode := pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED
			if encRequired {
				wantCCCode = pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED
			}
			if ccRes.GetOk() || ccRes.GetErrorCode() != wantCCCode || ccRes.GetError() == "" || ccRes.GetSealedError() != nil {
				t.Fatalf("encRequired=%v admission refusal = %v, want plaintext %v", encRequired, ccRes, wantCCCode)
			}

			c, _ = setup()
			relayed := sendCommand("ca", wrongOrgSend)
			if encRequired {
				signed := proto.CloneOf(relayed)
				signed.CommandId = ""
				relayed = signTestViewerCommand(t, ownerKey, "daemon", "owner", bytes.Repeat([]byte{6}, streamseal.ViewerCommandNonceSize), now, signed, relayed)
			}
			bodyRes := dispatchResult(t, c, relayed)
			wantBodyCode := pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION
			wantBodyErr := sealedCommandRefusal
			if encRequired {
				wantBodyCode = pb.CommandResult_ERROR_CODE_DEVICE_VERIFICATION_REQUIRED
				wantBodyErr = daemoncaps.DeviceVerificationRequiredText("mac-mini")
			}
			if bodyRes.GetOk() || bodyRes.GetErrorCode() != wantBodyCode || bodyRes.GetError() != wantBodyErr || bodyRes.GetSealedError() != nil {
				t.Fatalf("encRequired=%v sealed-body refusal = %v, want (%v, %q)", encRequired, bodyRes, wantBodyCode, wantBodyErr)
			}

			c, capture := setup()
			usageRes := dispatchResult(t, c, &pb.OrchestratorCommand{
				CommandId: "cmd-usage-bad",
				Cmd: &pb.OrchestratorCommand_ApplyAgentAccountUsage{ApplyAgentAccountUsage: &pb.ApplyAgentAccountUsageCommand{
					LocalAgentAccountId: "local-a",
					IsUsagePoller:       true,
					SealedBody:          wrongOrgUsage,
				}},
			})
			if usageRes.GetOk() || usageRes.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION || usageRes.GetError() != sealedCommandRefusal || usageRes.GetSealedError() != nil {
				t.Fatalf("encRequired=%v deferred usage sealed-body refusal = %v, want plaintext %q", encRequired, usageRes, sealedCommandRefusal)
			}
			if !capture.poller || capture.calls != 0 {
				t.Fatalf("encRequired=%v usage refusal capture = (poller=%v calls=%d), want (true, 0)", encRequired, capture.poller, capture.calls)
			}

			c, _ = setup()
			proofRes := dispatchResult(t, c, &pb.OrchestratorCommand{
				CommandId: "cmd-proof-unsigned",
				Cmd:       &pb.OrchestratorCommand_GetProofPageKey{GetProofPageKey: &pb.GetProofPageKeyCommand{SessionId: "sa", HeadSha: proofKeyHead}},
			})
			if proofRes.GetOk() || proofRes.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION || proofRes.GetError() != proofPageKeyNotSigned || proofRes.GetSealedError() != nil {
				t.Fatalf("encRequired=%v proof-page-key signature refusal = %v, want plaintext %q", encRequired, proofRes, proofPageKeyNotSigned)
			}
		}
	})

	t.Run("trigger_arms_keep_plaintext_error", func(t *testing.T) {
		const triggerOrigin = "https://github.com/acme/a"
		triggerCmds := map[string]*pb.OrchestratorCommand{
			"launch_trigger_session": {
				CommandId: "cmd-trig-launch",
				Cmd: &pb.OrchestratorCommand_LaunchTriggerSession{LaunchTriggerSession: &pb.LaunchTriggerSessionCommand{
					InvocationId:  "inv-1",
					RepoOriginUrl: triggerOrigin,
					SealedBody:    &pb.SealedBody{},
				}},
			},
			"run_trigger_gate": {
				CommandId: "cmd-trig-gate",
				Cmd: &pb.OrchestratorCommand_RunTriggerGate{RunTriggerGate: &pb.RunTriggerGateCommand{
					InvocationId:  "inv-2",
					TriggerId:     "trig-1",
					RepoOriginUrl: triggerOrigin,
					SealedBody:    &pb.SealedBody{},
				}},
			},
		}
		for _, encRequired := range []bool{false, true} {
			for name, cmd := range triggerCmds {
				c, handler, _ := sealingClient()
				c.targetObjects.(*targetFixture).objects[targetKey{"trigger", triggerOrigin}] = CommandTargetObject{RepoID: "a", OriginURL: triggerOrigin}
				if encRequired {
					c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlFull, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})
				}
				handler.returnErr = errors.New("trigger failed: worktree missing")
				res := dispatchResult(t, c, proto.CloneOf(cmd))
				if res.GetOk() || res.GetError() != "trigger failed: worktree missing" || res.GetSealedError() != nil {
					t.Fatalf("encRequired=%v %s: got %v, want plaintext trigger error", encRequired, name, res)
				}

				ev := commandErr(cmd.GetCommandId()+"-unbound", "trigger unbound failure")
				c.bindResultScope(markTriggerErrors(t.Context(), cmd), ev)
				r := c.newCloudRedactor()
				r.scope, r.sealedScope, r.keepErrorText = c.takeResultScope(ev)
				r.redactForCloud(t.Context(), ev)
				if got := ev.GetResult(); got.GetError() != "trigger unbound failure" || got.GetSealedError() != nil {
					t.Fatalf("encRequired=%v %s (no bound repos): got %v, want plaintext trigger error", encRequired, name, got)
				}
			}
		}
	})

	t.Run("untyped_not_found_prefix_sets_error_code_not_found_when_sealed", func(t *testing.T) {
		for _, encRequired := range []bool{false, true} {
			c, handler, _ := sealingClient()
			if encRequired {
				c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlFull, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})
				res := &pb.CommandResult{CommandId: "cmd-nf", Error: "not found: chat ca missing"}
				r := c.newCloudRedactor()
				r.scope = []string{"a"}
				r.redactForCloud(t.Context(), res)
				if res.GetError() != "" || res.GetSealedError().GetSealedBody() == nil || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_NOT_FOUND {
					t.Fatalf("encRequired=true: got %v, want sealed_error + ERROR_CODE_NOT_FOUND", res)
				}
				if got := openResult(t, res.GetSealedError(), commandErrorIdentityFields); got.GetError() != "not found: chat ca missing" {
					t.Fatalf("opened error = %q", got.GetError())
				}
				continue
			}
			handler.returnErr = errors.New("not found: chat ca missing")
			res := dispatchResult(t, c, sendCommand("ca", nil))
			if res.GetOk() || res.GetError() != "" || res.GetSealedError().GetSealedBody() == nil {
				t.Fatalf("encRequired=false: got %v, want sealed_error", res)
			}
			if res.GetErrorCode() != pb.CommandResult_ERROR_CODE_NOT_FOUND {
				t.Fatalf("error code = %v, want ERROR_CODE_NOT_FOUND", res.GetErrorCode())
			}
			if got := openResult(t, res.GetSealedError(), commandErrorIdentityFields); got.GetError() != "not found: chat ca missing" {
				t.Fatalf("opened error = %q", got.GetError())
			}
		}
	})

	t.Run("unbound_result_keeps_text_with_switch_off_and_redacts_with_switch_on", func(t *testing.T) {
		c, _, _ := sealingClient()
		c.hostname = "mac-mini"
		resOff := &pb.CommandResult{CommandId: "cmd-unbound-off", Error: secretErr}
		c.newCloudRedactor().redactForCloud(t.Context(), resOff)
		if resOff.GetError() != secretErr || resOff.GetSealedError() != nil {
			t.Fatalf("switch-off unbound = %v, want plaintext", resOff)
		}

		c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlFull})
		resOn := &pb.CommandResult{CommandId: "cmd-unbound-on", Error: secretErr}
		c.newCloudRedactor().redactForCloud(t.Context(), resOn)
		wantFixed := redactedCommandErrorText("mac-mini")
		if resOn.GetError() != wantFixed || resOn.GetSealedError() != nil {
			t.Fatalf("switch-on unbound = %v, want %q", resOn, wantFixed)
		}
	})

	t.Run("bound_unresolved_or_multi_org_scope_fails_closed_with_switch_off", func(t *testing.T) {
		c, handler, keys := sealingClient()
		c.hostname = "mac-mini"
		c.cloudControl = switchOffPolicy(fixedCloudControl("full"))
		wantFixed := redactedCommandErrorText("mac-mini")
		handler.returnErr = errors.New("not found: " + secretErr)
		multiOrg := dispatchResult(t, c, &pb.OrchestratorCommand{
			CommandId: "cmd-multi-org",
			Cmd:       &pb.OrchestratorCommand_ListCronJobs{ListCronJobs: &pb.ListCronJobsCommand{}},
		})
		if multiOrg.GetOk() || multiOrg.GetError() != wantFixed || multiOrg.GetSealedError() != nil || multiOrg.GetErrorCode() != pb.CommandResult_ERROR_CODE_NOT_FOUND {
			t.Fatalf("multi-org fanout error = %v, want %q with NOT_FOUND", multiOrg, wantFixed)
		}

		c.targetObjects.(*targetFixture).objects[targetKey{"repo", "unplaced"}] = CommandTargetObject{RepoID: "unplaced", OriginURL: "https://github.com/acme/unplaced"}
		c.targetObjects.(*targetFixture).objects[targetKey{"session", "s-unplaced"}] = CommandTargetObject{RepoID: "unplaced"}
		c.targetObjects.(*targetFixture).objects[targetKey{"chat", "c-unplaced"}] = CommandTargetObject{RepoID: "unplaced", SessionID: "s-unplaced"}
		handler.returnErr = errors.New(secretErr)
		unresolved := dispatchResult(t, c, sendCommand("c-unplaced", nil))
		if unresolved.GetOk() || unresolved.GetError() != wantFixed || unresolved.GetSealedError() != nil {
			t.Fatalf("unresolved repo-bound error = %v, want %q", unresolved, wantFixed)
		}

		c.contentKeys = commandKeys{userID: keys.userID, orgs: keys.orgs, keys: map[string][]byte{}, opens: keys.opens}
		closedGate := dispatchResult(t, c, sendCommand("ca", nil))
		if closedGate.GetOk() || closedGate.GetError() != wantFixed || closedGate.GetSealedError() != nil {
			t.Fatalf("closed egress gate bound error = %v, want %q", closedGate, wantFixed)
		}

		c.contentKeys = nil
		legacy := dispatchResult(t, c, sendCommand("c-unplaced", nil))
		if legacy.GetOk() || legacy.GetError() != secretErr || legacy.GetSealedError() != nil {
			t.Fatalf("legacy keyless bound error = %v, want plaintext", legacy)
		}
	})
}

// A client seals to the owner's key for a repository no organization claims, so
// a session whose repository has no origin takes a reply under that key alone.
func TestRepositoryWithoutOriginUsesTheOwnersKey(t *testing.T) {
	c, handler, _ := sealingClient()
	c.cloudControl = switchOffPolicy(fixedCloudControl("full"))
	objects := c.targetObjects.(*targetFixture).objects
	objects[targetKey{"repo", "local"}] = CommandTargetObject{RepoID: "local"}
	objects[targetKey{"session", "sl"}] = CommandTargetObject{RepoID: "local"}
	objects[targetKey{"chat", "cl"}] = CommandTargetObject{RepoID: "local", SessionID: "sl"}
	request := &pb.ProxySendChatMessageRequest{AgentSessionId: "cl", Message: "marker-message", Submit: proto.Bool(true)}
	fields := []string{"agent_session_id"}

	refused := dispatchResult(t, c, sendCommand("cl", sealRequest(t, request, "org-a", sealKeyA, fields)))
	if refused.GetOk() || handler.sendMessage != "" {
		t.Fatalf("a message under an organization's key was accepted: %v", refused)
	}

	ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER, ScopeId: "user-1", KeyVersion: 1}
	sealed, err := envelope.Seal(request, ref, fields, cloudBodySealer{key: sealKeyUser})
	if err != nil {
		t.Fatal(err)
	}
	if res := dispatchResult(t, c, sendCommand("cl", sealed.GetSealedBody())); !res.GetOk() || handler.sendMessage != "marker-message" {
		t.Fatalf("result = %v, delivered %q", res, handler.sendMessage)
	}

	handler.returnErr = errors.New("marker-error")
	failed := dispatchResult(t, c, sendCommand("cl", sealed.GetSealedBody()))
	if got := failed.GetSealedError().GetSealedBody().GetKeyRef(); failed.GetError() != "" || got.GetScopeId() != "user-1" {
		t.Fatalf("error left as %v, want it sealed under the owner's key", failed)
	}
}

// The composer sends a listed issue back unchanged in a create, so the
// session's plan must still carry the description a keyed daemon listed.
func TestListedTrackerIssueKeepsItsDescriptionIntoCreate(t *testing.T) {
	c, handler, _ := sealingClient()
	handler.issues = &pb.ListTrackerIssuesResponse{Issues: []*pb.TrackerIssue{{ExternalId: "ENG-1", Url: "https://t/ENG-1", Title: "Issue", Description: "issue body"}}}
	issue := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "issues", Cmd: &pb.OrchestratorCommand_ListTrackerIssues{ListTrackerIssues: &pb.ListTrackerIssuesCommand{RepoId: "a"}}}).GetListTrackerIssues().GetIssues()[0]
	creator := &fakeCreator{chunks: []*pb.SessionCreateChunk{{CommandId: "create", Body: &pb.SessionCreateChunk_Created{Created: &pb.Session{Id: "new"}}}}}
	c.creator = creator
	c.dispatchCommand(t.Context(), &pb.OrchestratorCommand{CommandId: "create", Cmd: &pb.OrchestratorCommand_CreateSession{CreateSession: &pb.CreateSessionCommand{
		RepoId: "a", BaseBranch: "main", TrackerIssue: issue,
	}}}, make(chan *pb.DaemonEvent, 4))
	if got := creator.lastCmd.GetTrackerIssue(); got.GetDescription() != "issue body" || got.GetTitle() != "Issue" || got.GetUrl() != "https://t/ENG-1" {
		t.Fatalf("create got tracker issue %v, want the listed content", got)
	}
}

func TestTrackerIssueResultSealing(t *testing.T) {
	t.Run("full-mode repo seals under its organization key", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			required bool
		}{
			{name: "switch off"},
			{name: "switch on", required: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c, handler, _ := sealingClient()
				var issue *pb.TrackerIssue
				if tc.required {
					c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlReadOnly, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})
					r := c.newCloudRedactor()
					r.scope = []string{"a"}
					issue = &pb.TrackerIssue{
						ExternalId:  "ENG-1",
						Title:       "Issue",
						Description: "issue secret",
						Url:         "https://t/ENG-1",
					}
					r.redactForCloud(t.Context(), issue)
				} else {
					handler.issues = &pb.ListTrackerIssuesResponse{Issues: []*pb.TrackerIssue{{
						ExternalId:  "ENG-1",
						Title:       "Issue",
						Description: "issue secret",
						Url:         "https://t/ENG-1",
					}}}
					result := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "issues", Cmd: &pb.OrchestratorCommand_ListTrackerIssues{ListTrackerIssues: &pb.ListTrackerIssuesCommand{RepoId: "a"}}})
					if !result.GetOk() {
						t.Fatalf("list tracker issues failed: %v", result)
					}
					issue = result.GetListTrackerIssues().GetIssues()[0]
				}
				if issue.GetDescription() != "" || issue.GetTitle() != "" || issue.GetUrl() != "" || issue.GetExternalId() != "ENG-1" {
					t.Fatalf("tracker issue left bossd in plaintext or dropped header: %v", issue)
				}
				body := issue.GetSealedBody()
				if body == nil || body.GetSealedType() != "bossanova.v1.TrackerIssue" || body.GetKeyRef().GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION || body.GetKeyRef().GetScopeId() != "org-a" {
					t.Fatalf("sealed_body = %v, want org-a bossanova.v1.TrackerIssue", body)
				}
				if got := openResult(t, issue, []string{"external_id"}); got.GetDescription() != "issue secret" || got.GetTitle() != "Issue" || got.GetUrl() != "https://t/ENG-1" {
					t.Fatalf("opened tracker issue = %v", got)
				}
				moved := proto.CloneOf(issue)
				moved.ExternalId = "ENG-2"
				if _, err := envelope.Open(moved, []string{"external_id"}, cloudBodySealer{key: sealKeyA}); err == nil {
					t.Fatal("sealed tracker issue opened under another external_id")
				}
			})
		}
	})

	t.Run("registered non-private unmapped repo leaves header only", func(t *testing.T) {
		c, handler, _ := sealingClient()
		c.targetObjects.(*targetFixture).objects[targetKey{"repo", "c"}] = CommandTargetObject{RepoID: "c", OriginURL: "https://github.com/acme/c"}
		handler.issues = &pb.ListTrackerIssuesResponse{Issues: []*pb.TrackerIssue{{
			ExternalId:  "ENG-1",
			Title:       "Issue",
			Description: "issue secret",
			Url:         "https://t/ENG-1",
		}}}
		result := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "issues-c", Cmd: &pb.OrchestratorCommand_ListTrackerIssues{ListTrackerIssues: &pb.ListTrackerIssuesCommand{RepoId: "c"}}})
		if !result.GetOk() {
			t.Fatalf("list tracker issues for repo c failed: %v", result)
		}
		issue := result.GetListTrackerIssues().GetIssues()[0]
		if issue.GetExternalId() != "ENG-1" || issue.GetTitle() != "" || issue.GetUrl() != "" || issue.GetDescription() != "" || issue.GetSealedBody() != nil {
			t.Fatalf("unmapped repo tracker issue = %v, want header-only with no sealed_body", issue)
		}
	})

	t.Run("private scope empties the content without sealing", func(t *testing.T) {
		c, _, _ := sealingClient()
		c.cloudControl = switchOffPolicy(fixedCloudControl("private"))
		r := c.newCloudRedactor()
		r.scope = []string{"a"}
		issue := &pb.TrackerIssue{ExternalId: "ENG-1", Title: "Issue", Description: "private secret", Url: "https://t/ENG-1"}
		r.redactForCloud(t.Context(), issue)
		if issue.GetExternalId() != "ENG-1" || issue.GetTitle() != "" || issue.GetUrl() != "" || issue.GetDescription() != "" || issue.GetSealedBody() != nil {
			t.Fatalf("private tracker issue leaked or sealed: %v", issue)
		}
	})
}

func TestNestedSealedTrackerIssueRefusals(t *testing.T) {
	const secret = "nested issue secret"
	sealIssue := func(t *testing.T, issue *pb.TrackerIssue, org string, key []byte) *pb.TrackerIssue {
		t.Helper()
		ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: org, KeyVersion: 1}
		sealed, err := envelope.Seal(issue, ref, []string{"external_id"}, cloudBodySealer{key: key})
		if err != nil {
			t.Fatal(err)
		}
		return sealed
	}

	for name, build := range map[string]func(t *testing.T, c *StreamClient) *pb.TrackerIssue{
		"sealed under another organization": func(t *testing.T, _ *StreamClient) *pb.TrackerIssue {
			return sealIssue(t, &pb.TrackerIssue{ExternalId: "ENG-1", Title: "Issue", Description: secret}, "org-b", sealKeyB)
		},
		"external_id changed after sealing": func(t *testing.T, _ *StreamClient) *pb.TrackerIssue {
			sealed := sealIssue(t, &pb.TrackerIssue{ExternalId: "ENG-1", Title: "Issue", Description: secret}, "org-a", sealKeyA)
			sealed.ExternalId = "ENG-2"
			return sealed
		},
		"client has no content keys": func(t *testing.T, c *StreamClient) *pb.TrackerIssue {
			c.contentKeys = nil
			return sealIssue(t, &pb.TrackerIssue{ExternalId: "ENG-1", Title: "Issue", Description: secret}, "org-a", sealKeyA)
		},
	} {
		t.Run("refuses nested issue "+name, func(t *testing.T) {
			c, _, _ := sealingClient()
			creator := &fakeCreator{chunks: []*pb.SessionCreateChunk{{CommandId: "create", Body: &pb.SessionCreateChunk_Created{Created: &pb.Session{Id: "new"}}}}}
			c.creator = creator
			cmd := &pb.OrchestratorCommand{CommandId: "create", Cmd: &pb.OrchestratorCommand_CreateSession{CreateSession: &pb.CreateSessionCommand{
				RepoId: "a", BaseBranch: "main", TrackerIssue: build(t, c),
			}}}
			result := dispatchResult(t, c, cmd)
			if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
				t.Fatalf("result = %v, want a FAILED_PRECONDITION refusal", result)
			}
			if result.GetError() != sealedCommandRefusal || strings.Contains(result.String(), secret) {
				t.Fatalf("refusal exposes content or changed text: %v", result)
			}
			if creator.lastCmd != nil {
				t.Fatal("refused create reached the session creator")
			}
		})
	}

	t.Run("does not mutate input command when opening nested issue", func(t *testing.T) {
		c, _, _ := sealingClient()
		creator := &fakeCreator{chunks: []*pb.SessionCreateChunk{{CommandId: "create", Body: &pb.SessionCreateChunk_Created{Created: &pb.Session{Id: "new"}}}}}
		c.creator = creator
		sealed := sealIssue(t, &pb.TrackerIssue{ExternalId: "ENG-1", Title: "Issue", Description: secret}, "org-a", sealKeyA)
		cmd := &pb.OrchestratorCommand{CommandId: "create", Cmd: &pb.OrchestratorCommand_CreateSession{CreateSession: &pb.CreateSessionCommand{
			RepoId: "a", BaseBranch: "main", TrackerIssue: sealed,
		}}}
		c.dispatchCommand(t.Context(), cmd, make(chan *pb.DaemonEvent, 4))
		if creator.lastCmd.GetTrackerIssue().GetDescription() != secret || creator.lastCmd.GetTrackerIssue().GetSealedBody() != nil {
			t.Fatalf("creator got %v, want opened description and nil sealed_body", creator.lastCmd.GetTrackerIssue())
		}
		if cmd.GetCreateSession().GetTrackerIssue().GetDescription() != "" || cmd.GetCreateSession().GetTrackerIssue().GetSealedBody() == nil {
			t.Fatalf("input command was mutated in place: %v", cmd.GetCreateSession().GetTrackerIssue())
		}
	})

	t.Run("cloud-control-refused create reads no key", func(t *testing.T) {
		c, _, keys := sealingClient()
		creator := &fakeCreator{chunks: []*pb.SessionCreateChunk{{CommandId: "create-b", Body: &pb.SessionCreateChunk_Created{Created: &pb.Session{Id: "new"}}}}}
		c.creator = creator
		sealed := sealIssue(t, &pb.TrackerIssue{ExternalId: "ENG-1", Title: "Issue", Description: secret}, "org-b", sealKeyB)
		cmd := &pb.OrchestratorCommand{CommandId: "create-b", Cmd: &pb.OrchestratorCommand_CreateSession{CreateSession: &pb.CreateSessionCommand{
			RepoId: "b", BaseBranch: "main", TrackerIssue: sealed,
		}}}
		result := dispatchResult(t, c, cmd)
		if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
			t.Fatalf("result = %v, want a cloud control refusal", result)
		}
		if n := keys.opens.Load(); n != 0 {
			t.Fatalf("a refused create read a content key %d time(s)", n)
		}
		if creator.lastCmd != nil {
			t.Fatal("a refused create reached the session creator")
		}
	})
}

func TestTeammateScopeAppliesToOpenedSealedCommand(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	ownerPub, ownerKey := viewerCommandTestKeyPair(0x31)
	matePub, mateKey := viewerCommandTestKeyPair(0x32)
	for name, tc := range map[string]struct {
		device, message string
		key             ed25519.PrivateKey
		allowed         bool
	}{
		"teammate switch is refused":  {"teammate", "/boss switch work", mateKey, false},
		"teammate message is refused": {"teammate", "hello", mateKey, false},
		"owner switch runs":           {"owner", "/boss switch work", ownerKey, true},
	} {
		t.Run(name, func(t *testing.T) {
			c, handler, _ := sealingClient()
			c.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
			c.deviceRoster = stubEnrolledRoster{hasOther: true}
			c.viewerCommands = NewViewerCommandVerifier(&viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{
				"owner":    {ViewerDeviceID: "owner", SigningPublicKey: ownerPub},
				"teammate": {ViewerDeviceID: "teammate", SigningPublicKey: matePub, IsTeammate: true},
			}}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
			body := sealRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "ca", Message: tc.message}, "org-a", sealKeyA, []string{"agent_session_id"})
			relayed := sendCommand("ca", body)
			signed := proto.CloneOf(relayed)
			signed.CommandId = ""
			cmd := signTestViewerCommand(t, tc.key, "daemon", tc.device, bytes.Repeat([]byte{5}, streamseal.ViewerCommandNonceSize), now, signed, relayed)
			result := dispatchResult(t, c, cmd)
			if tc.allowed {
				if !result.GetOk() || handler.sendMessage != tc.message {
					t.Fatalf("result %v, handler got %q", result, handler.sendMessage)
				}
				return
			}
			if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED || !strings.Contains(result.GetError(), "teammate scope") {
				t.Fatalf("result = %v, want a teammate scope refusal", result)
			}
			if handler.sendMessage != "" || handler.sendAgentID != "" {
				t.Fatal("refused command reached the handler")
			}
		})
	}
}

func TestAdvertisesSealedCommandBodies(t *testing.T) {
	c, _, _ := sealingClient()
	snap, err := c.buildSnapshot(t.Context())
	if err != nil {
		t.Fatalf("buildSnapshot: %v", err)
	}
	for _, want := range []string{daemoncaps.SealedCommandBodies, daemoncaps.SealedUserCommands, daemoncaps.SealedNoteCommands, daemoncaps.SessionPools, daemoncaps.AgentAccountUpstreamPool} {
		if !slices.Contains(snap.GetCapabilities(), want) {
			t.Fatalf("snapshot capabilities = %v, want %q", snap.GetCapabilities(), want)
		}
	}
}

func TestPRSummariesAreSealed(t *testing.T) {
	created := timestamppb.New(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	updated := timestamppb.New(time.Date(2026, 12, 2, 11, 0, 0, 0, time.UTC))
	samplePR := func() *pb.PRSummary {
		return &pb.PRSummary{
			Number:     42,
			Title:      "Secret PR title",
			HeadBranch: "feat/seal-pr",
			State:      pb.PRState_PR_STATE_OPEN,
			Author:     "alice",
			HeadSha:    "deadbeef0123456789",
			CommitAuthors: []*pb.PRCommitAuthor{
				{Login: "alice", Email: "alice@secret.example"},
				{Login: "bob", Email: "bob@secret.example"},
			},
			HasAllCommitAuthors:  true,
			IsConflicted:         true,
			IsDraft:              true,
			BaseBranch:           "main",
			CreatedAt:            proto.CloneOf(created),
			UpdatedAt:            proto.CloneOf(updated),
			SessionId:            "sa",
			SessionDisplayStatus: pb.DisplayStatus_DISPLAY_STATUS_REVIEW,
		}
	}
	assertHeadersIntact := func(t *testing.T, got *pb.PRSummary) {
		t.Helper()
		if got.GetNumber() != 42 ||
			got.GetHeadBranch() != "feat/seal-pr" ||
			got.GetState() != pb.PRState_PR_STATE_OPEN ||
			got.GetHeadSha() != "deadbeef0123456789" ||
			!got.GetHasAllCommitAuthors() ||
			!got.GetIsConflicted() ||
			!got.GetIsDraft() ||
			got.GetBaseBranch() != "main" ||
			!proto.Equal(got.GetCreatedAt(), created) ||
			!proto.Equal(got.GetUpdatedAt(), updated) ||
			got.GetSessionId() != "sa" ||
			got.GetSessionDisplayStatus() != pb.DisplayStatus_DISPLAY_STATUS_REVIEW {
			t.Fatalf("PRSummary headers changed: %v", got)
		}
	}
	assertBodyBlanked := func(t *testing.T, got *pb.PRSummary) {
		t.Helper()
		if got.GetTitle() != "" || got.GetAuthor() != "" || len(got.GetCommitAuthors()) != 0 {
			t.Fatalf("PRSummary body left bossd in plaintext: %v", got)
		}
	}
	listPRsCmd := func(repoID string) *pb.OrchestratorCommand {
		return &pb.OrchestratorCommand{
			CommandId: "list-prs-" + repoID,
			Cmd:       &pb.OrchestratorCommand_ListRepoPrs{ListRepoPrs: &pb.ListRepoPRsCommand{RepoId: repoID}},
		}
	}

	for _, tc := range []struct {
		name     string
		required bool
	}{
		{name: "switch off"},
		{name: "encryption required", required: true},
	} {
		t.Run("seals body and keeps headers ("+tc.name+")", func(t *testing.T) {
			c, handler, _ := sealingClient()
			if tc.required {
				c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlReadOnly, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})
				c.deviceRoster = stubEnrolledRoster{hasOther: true}
			}
			handler.repoPRs = &pb.ListRepoPRsResponse{PullRequests: []*pb.PRSummary{samplePR()}}

			res := dispatchResult(t, c, listPRsCmd("a"))
			if !res.GetOk() {
				t.Fatalf("list_repo_prs failed: %v", res)
			}
			prs := res.GetListRepoPrs().GetPullRequests()
			if len(prs) != 1 {
				t.Fatalf("got %d PRs, want 1", len(prs))
			}
			got := prs[0]
			assertBodyBlanked(t, got)
			assertHeadersIntact(t, got)

			body := got.GetSealedBody()
			if body == nil ||
				body.GetSealedType() != "bossanova.v1.PRSummary" ||
				body.GetKeyRef().GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION ||
				body.GetKeyRef().GetScopeId() != "org-a" {
				t.Fatalf("sealed_body = %v, want org-a bossanova.v1.PRSummary", body)
			}

			opened := openResult(t, got, []string{"number"})
			if opened.GetTitle() != "Secret PR title" || opened.GetAuthor() != "alice" {
				t.Fatalf("opened PRSummary = %v, want title and author restored", opened)
			}
			authors := opened.GetCommitAuthors()
			if len(authors) != 2 ||
				authors[0].GetLogin() != "alice" || authors[0].GetEmail() != "alice@secret.example" ||
				authors[1].GetLogin() != "bob" || authors[1].GetEmail() != "bob@secret.example" {
				t.Fatalf("opened commit_authors = %v, want alice and bob restored", authors)
			}

			rebound := proto.CloneOf(got)
			rebound.Number = 43
			if _, err := envelope.Open(rebound, []string{"number"}, cloudBodySealer{key: sealKeyA}); err == nil {
				t.Fatal("sealed PRSummary opened under another PR number")
			}
		})
	}

	t.Run("missing key under encryption required blanks body and keeps headers", func(t *testing.T) {
		for _, nilStore := range []bool{false, true} {
			name := "unready key"
			if nilStore {
				name = "nil key store"
			}
			t.Run(name, func(t *testing.T) {
				c, handler, keys := sealingClient()
				c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlReadOnly, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})
				c.deviceRoster = stubEnrolledRoster{hasOther: true}
				if nilStore {
					c.contentKeys = nil
				} else {
					c.contentKeys = commandKeys{userID: keys.userID, orgs: keys.orgs, keys: map[string][]byte{}, opens: keys.opens}
				}
				handler.repoPRs = &pb.ListRepoPRsResponse{PullRequests: []*pb.PRSummary{samplePR()}}

				res := dispatchResult(t, c, listPRsCmd("a"))
				if !res.GetOk() {
					t.Fatalf("list_repo_prs failed: %v", res)
				}
				got := res.GetListRepoPrs().GetPullRequests()[0]
				assertBodyBlanked(t, got)
				assertHeadersIntact(t, got)
				if got.GetSealedBody() != nil {
					t.Fatalf("missing key still attached sealed_body: %v", got.GetSealedBody())
				}
			})
		}
	})

	t.Run("missing scope under encryption required blanks body and keeps headers", func(t *testing.T) {
		t.Run("unmapped repo scope", func(t *testing.T) {
			c, handler, _ := sealingClient()
			c.targetObjects.(*targetFixture).objects[targetKey{"repo", "c"}] = CommandTargetObject{RepoID: "c", OriginURL: "https://github.com/acme/c"}
			c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlReadOnly, repos: map[string]config.CloudControlMode{"c": config.CloudControlFull}})
			c.deviceRoster = stubEnrolledRoster{hasOther: true}
			handler.repoPRs = &pb.ListRepoPRsResponse{PullRequests: []*pb.PRSummary{samplePR()}}

			res := dispatchResult(t, c, listPRsCmd("c"))
			if !res.GetOk() {
				t.Fatalf("list_repo_prs failed: %v", res)
			}
			got := res.GetListRepoPrs().GetPullRequests()[0]
			assertBodyBlanked(t, got)
			assertHeadersIntact(t, got)
			if got.GetSealedBody() != nil {
				t.Fatalf("unmapped scope still attached sealed_body: %v", got.GetSealedBody())
			}
		})

		t.Run("empty redactor scope", func(t *testing.T) {
			c, _, _ := sealingClient()
			c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlReadOnly, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})
			got := samplePR()
			c.newCloudRedactor().redactForCloud(t.Context(), got)
			assertBodyBlanked(t, got)
			assertHeadersIntact(t, got)
			if got.GetSealedBody() != nil {
				t.Fatalf("empty scope still attached sealed_body: %v", got.GetSealedBody())
			}
		})
	})

	t.Run("private scope blanks body without sealing", func(t *testing.T) {
		c, _, _ := sealingClient()
		c.cloudControl = switchOffPolicy(fixedCloudControl("private"))
		r := c.newCloudRedactor()
		r.scope = []string{"a"}
		got := samplePR()
		r.redactForCloud(t.Context(), got)
		assertBodyBlanked(t, got)
		assertHeadersIntact(t, got)
		if got.GetSealedBody() != nil {
			t.Fatalf("private scope attached sealed_body: %v", got.GetSealedBody())
		}
	})
}

func TestListRepoPRsRefusesAuthorFilterWhenProtected(t *testing.T) {
	authorCmd := func(repoID, author string) *pb.OrchestratorCommand {
		return &pb.OrchestratorCommand{
			CommandId: "list-prs-author-" + repoID,
			Cmd: &pb.OrchestratorCommand_ListRepoPrs{ListRepoPrs: &pb.ListRepoPRsCommand{
				RepoId: repoID,
				Query: &pb.PRListQuery{
					OwnerFilter: pb.PRListOwnerFilter_PR_LIST_OWNER_FILTER_ALL,
					Author:      author,
					BaseBranch:  "main",
				},
			}},
		}
	}

	t.Run("encryption required refuses query.author before running handler", func(t *testing.T) {
		for _, nilStore := range []bool{false, true} {
			name := "with keys"
			if nilStore {
				name = "without keys"
			}
			t.Run(name, func(t *testing.T) {
				c, handler, _ := sealingClient()
				c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlReadOnly, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})
				c.deviceRoster = stubEnrolledRoster{hasOther: true}
				if nilStore {
					c.contentKeys = nil
				}
				handler.repoPRs = &pb.ListRepoPRsResponse{PullRequests: []*pb.PRSummary{{Number: 42, Author: "alice"}}}

				res := dispatchResult(t, c, authorCmd("a", "alice"))
				if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
					t.Fatalf("author filter under encryption_required = %+v, want CLOUD_CONTROL_DISABLED refusal", res)
				}
				if handler.lastRepoID != "" {
					t.Fatalf("handler ran despite refusal (lastRepoID=%q)", handler.lastRepoID)
				}

				allowed := dispatchResult(t, c, authorCmd("a", ""))
				if !allowed.GetOk() {
					t.Fatalf("non-author query under encryption_required failed: %+v", allowed)
				}
			})
		}
	})

	t.Run("sealed org with switch off refuses query.author", func(t *testing.T) {
		c, handler, _ := sealingClient()
		handler.repoPRs = &pb.ListRepoPRsResponse{PullRequests: []*pb.PRSummary{{Number: 42, Author: "alice"}}}

		res := dispatchResult(t, c, authorCmd("a", "alice"))
		if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
			t.Fatalf("author filter under sealed org = %+v, want CLOUD_CONTROL_DISABLED refusal", res)
		}
		if handler.lastRepoID != "" {
			t.Fatalf("handler ran despite refusal (lastRepoID=%q)", handler.lastRepoID)
		}
	})

	t.Run("private mode refuses query.author even without content keys", func(t *testing.T) {
		c, handler, _ := sealingClient()
		c.cloudControl = switchOffPolicy(fixedCloudControl("private"))
		c.contentKeys = nil
		handler.repoPRs = &pb.ListRepoPRsResponse{PullRequests: []*pb.PRSummary{{Number: 42, Author: "alice"}}}

		res := dispatchResult(t, c, authorCmd("a", "alice"))
		if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
			t.Fatalf("author filter under private mode = %+v, want CLOUD_CONTROL_DISABLED refusal", res)
		}
		if handler.lastRepoID != "" {
			t.Fatalf("handler ran despite refusal (lastRepoID=%q)", handler.lastRepoID)
		}

		allowed := dispatchResult(t, c, authorCmd("a", ""))
		if !allowed.GetOk() {
			t.Fatalf("non-author query under private mode failed: %+v", allowed)
		}
		if got := allowed.GetListRepoPrs().GetPullRequests()[0]; got.GetAuthor() != "" {
			t.Fatalf("private mode left author %q", got.GetAuthor())
		}
	})

	t.Run("legacy plaintext repo still allows query.author", func(t *testing.T) {
		c, handler, _ := sealingClient()
		c.contentKeys = nil
		handler.repoPRs = &pb.ListRepoPRsResponse{PullRequests: []*pb.PRSummary{{Number: 42, Author: "alice"}}}

		res := dispatchResult(t, c, authorCmd("a", "alice"))
		if !res.GetOk() {
			t.Fatalf("author filter on legacy plaintext repo failed: %+v", res)
		}
		if handler.lastRepoPRsQuery.GetAuthor() != "alice" {
			t.Fatalf("forwarded query.author = %q, want alice", handler.lastRepoPRsQuery.GetAuthor())
		}
	})
}
