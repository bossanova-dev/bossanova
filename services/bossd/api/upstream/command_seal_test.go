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
	"google.golang.org/protobuf/proto"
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
	redactor.scope, redactor.sealedCommand, redactor.sealedScope = c.takeResultScope(ev)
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

	issue := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "issues", Cmd: &pb.OrchestratorCommand_ListTrackerIssues{ListTrackerIssues: &pb.ListTrackerIssuesCommand{RepoId: "a"}}}).GetListTrackerIssues().GetIssues()[0]
	if issue.GetDescription() != "issue secret" || issue.GetSealedBody() != nil {
		t.Fatalf("tracker issue = %v, want it readable", issue)
	}

	job := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "job", Cmd: &pb.OrchestratorCommand_GetCronJob{GetCronJob: &pb.GetCronJobCommand{Id: "ja"}}}).GetGetCronJob().GetCronJob()
	if job.GetPrompt() != "cron secret" || job.GetGateCommand() != "gate secret" || job.GetSealedBody() != nil {
		t.Fatalf("cron job = %v, want it readable", job)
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

// No client opens sealed_error yet, so a plaintext command's failure keeps
// the text web, CLI and MCP show, even on a daemon holding the key.
func TestPlaintextCommandErrorKeepsItsText(t *testing.T) {
	c, handler, _ := sealingClient()
	handler.returnErr = errors.New("send failed: readable reason")
	failed := dispatchResult(t, c, sendCommand("ca", nil))
	if failed.GetOk() || !strings.Contains(failed.GetError(), "readable reason") || failed.GetSealedError() != nil {
		t.Fatalf("plaintext command's error = %v, want its daemon text", failed)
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
	if got := creator.lastCmd.GetTrackerIssue().GetDescription(); got != "issue body" {
		t.Fatalf("create got tracker issue description %q, want the listed body", got)
	}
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
			c.cloudControl = targetPolicy{machine: config.CloudControlSigned}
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
	for _, want := range []string{daemoncaps.SealedCommandBodies, daemoncaps.SealedUserCommands} {
		if !slices.Contains(snap.GetCapabilities(), want) {
			t.Fatalf("snapshot capabilities = %v, want %q", snap.GetCapabilities(), want)
		}
	}
}
