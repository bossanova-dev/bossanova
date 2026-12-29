package upstream

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type recordingAccountSync struct {
	cmd domain.ApplyAgentAccountSync
	err error
}

func (s *recordingAccountSync) Apply(_ context.Context, cmd domain.ApplyAgentAccountSync) error {
	s.cmd = cmd
	return s.err
}

func TestDispatchApplyAgentAccountSync(t *testing.T) {
	applier := &recordingAccountSync{}
	client := newDispatcherClient(&fakeCommandHandler{}, nil, nil)
	client.commandHandler = &CommandHandlerAdapter{AccountSync: applier}
	cmd := &pb.OrchestratorCommand{CommandId: "sync", Cmd: &pb.OrchestratorCommand_ApplyAgentAccountSync{ApplyAgentAccountSync: &pb.ApplyAgentAccountSyncCommand{LocalAgentAccountId: "local", SyncedAgentAccountId: "synced", Version: 7, DesiredStatus: "disabled", Priority: 12, IsQuarantined: true, ShouldVerifyAuth: true}}}
	out := make(chan *pb.DaemonEvent, 2)
	client.dispatchCommand(context.Background(), cmd, out)
	result := recvEvent(t, out).GetResult()
	if !result.GetOk() || result.GetCommandId() != "sync" {
		t.Fatalf("result=%+v", result)
	}
	want := domain.ApplyAgentAccountSync{LocalAgentAccountID: "local", SyncedAgentAccountID: "synced", Version: 7, DesiredStatus: "disabled", Priority: 12, IsQuarantined: true, ShouldVerifyAuth: true}
	if applier.cmd != want {
		t.Fatalf("cmd=%+v want=%+v", applier.cmd, want)
	}
	applier.err = errors.New("write failed")
	client.dispatchCommand(context.Background(), cmd, out)
	if recvEvent(t, out).GetResult().GetOk() {
		t.Fatal("failed apply reported success")
	}
}

type versionedUserContentKeys struct {
	userID        string
	latestVersion uint32
	versions      map[uint32][]byte
	orgKeys       map[string][]byte
	legacy        bool
	closed        bool
}

func (k *versionedUserContentKeys) SessionScope(string, string) (contentkeys.SessionScope, bool) {
	return contentkeys.SessionScope{}, false
}

func (k *versionedUserContentKeys) PersonalScope() (contentkeys.SessionScope, bool) {
	return contentkeys.SessionScope{}, false
}

func (k *versionedUserContentKeys) UserScope() (contentkeys.Scope, bool) {
	if k.userID == "" {
		return contentkeys.Scope{}, false
	}
	return contentkeys.Scope{Kind: contentkey.ScopeUser, ID: k.userID}, true
}

func (k *versionedUserContentKeys) SealingKey(s contentkeys.Scope) ([]byte, contentkey.KeyRef, bool) {
	if k.closed || s.Kind != contentkey.ScopeUser || s.ID != k.userID {
		return nil, contentkey.KeyRef{}, false
	}
	key, ok := k.versions[k.latestVersion]
	if !ok {
		return nil, contentkey.KeyRef{}, false
	}
	return bytes.Clone(key), contentkey.KeyRef{ScopeKind: s.Kind, ScopeID: s.ID, Version: k.latestVersion}, true
}

func (k *versionedUserContentKeys) Key(ref contentkey.KeyRef) ([]byte, bool) {
	if ref.ScopeKind == contentkey.ScopeUser && ref.ScopeID == k.userID {
		key, ok := k.versions[ref.Version]
		return bytes.Clone(key), ok
	}
	if ref.ScopeKind == contentkey.ScopeOrganization {
		key, ok := k.orgKeys[ref.ScopeID]
		return bytes.Clone(key), ok && ref.Version == 1
	}
	return nil, false
}

func (k *versionedUserContentKeys) AllowsPlaintext(contentkeys.Scope) bool { return k.legacy }
func (k *versionedUserContentKeys) AllowsUnscopedPlaintext() bool          { return false }
func (k *versionedUserContentKeys) Reopened() uint64                       { return 0 }

func assertSealedAccountMatches(t *testing.T, got, orig *pb.AgentAccount, key []byte, wantVersion uint32, wantHash string) {
	t.Helper()
	if got.GetLabel() != "" || got.GetLastTestError() != "" || got.GetUsage() != nil {
		t.Fatalf("wire account leaked plaintext body fields: %v", got)
	}
	if got.GetNormalizedLabelHash() != wantHash {
		t.Fatalf("normalized_label_hash = %q, want %q", got.GetNormalizedLabelHash(), wantHash)
	}
	for name, body := range map[string]*pb.SealedBody{
		"sealed_body":                got.GetSealedBody(),
		"synced_label_sealed_body":   got.GetSyncedLabelSealedBody(),
		"reported_label_sealed_body": got.GetReportedLabelSealedBody(),
	} {
		if body == nil {
			t.Fatalf("%s is nil", name)
		}
		ref := body.GetKeyRef()
		if ref.GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER || ref.GetScopeId() != "user-1" || ref.GetKeyVersion() != wantVersion {
			t.Fatalf("%s key_ref = %v, want user-1 v%d", name, ref, wantVersion)
		}
	}
	openedAcct, err := envelope.Open(got, []string{"id", "provider"}, cloudBodySealer{key: key})
	if err != nil {
		t.Fatalf("open AgentAccount: %v", err)
	}
	if openedAcct.GetLabel() != orig.GetLabel() || openedAcct.GetLastTestError() != orig.GetLastTestError() || openedAcct.GetUsage().GetPlanTier() != orig.GetUsage().GetPlanTier() {
		t.Fatalf("opened AgentAccount = %v, want label=%q err=%q tier=%q", openedAcct, orig.GetLabel(), orig.GetLastTestError(), orig.GetUsage().GetPlanTier())
	}
	syncedMsg := &pb.SyncedAgentAccount{Provider: got.GetProvider(), SealedBody: got.GetSyncedLabelSealedBody()}
	openedSynced, err := envelope.Open(syncedMsg, []string{"provider"}, cloudBodySealer{key: key})
	if err != nil || openedSynced.GetLabel() != orig.GetLabel() {
		t.Fatalf("open SyncedAgentAccount = (%v, %v), want label=%q", openedSynced, err, orig.GetLabel())
	}
	memberMsg := &pb.SyncedAgentAccountMember{LocalAgentAccountId: got.GetId(), SealedBody: got.GetReportedLabelSealedBody()}
	openedMember, err := envelope.Open(memberMsg, []string{"local_agent_account_id"}, cloudBodySealer{key: key})
	if err != nil || openedMember.GetReportedLabel() != orig.GetLabel() {
		t.Fatalf("open SyncedAgentAccountMember = (%v, %v), want reported_label=%q", openedMember, err, orig.GetLabel())
	}
}

func TestAccountSyncSealsLabels(t *testing.T) {
	v1Key := bytes.Repeat([]byte{0x11}, 32)
	v2Key := bytes.Repeat([]byte{0x22}, 32)
	fetched := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	orig := &pb.AgentAccount{
		Id:            "local-1",
		Provider:      "claude",
		Label:         "  Work   Primary  ",
		Status:        "active",
		Priority:      2,
		LastTestError: "oauth token expired",
		Usage: &pb.UsageSnapshot{
			Util_5H:   0.35,
			PlanTier:  "max",
			FetchedAt: timestamppb.New(fetched),
		},
	}
	wantHash, err := contentkey.KeyedHash(v1Key, "agent-account-label v1", agentcred.NormalizeLabel(orig.GetLabel()))
	if err != nil {
		t.Fatal(err)
	}

	keys := &versionedUserContentKeys{
		userID:        "user-1",
		latestVersion: 1,
		versions:      map[uint32][]byte{1: v1Key, 2: v2Key},
	}
	client := newTestClient(StreamStores{
		AgentAccounts: AgentAccountSnapshotReaderFunc(func(context.Context) ([]*pb.AgentAccount, error) {
			return []*pb.AgentAccount{proto.CloneOf(orig)}, nil
		}),
	})
	client.contentKeys = keys

	snapV1, err := client.buildSnapshot(t.Context())
	if err != nil || len(snapV1.GetAgentAccounts()) != 1 {
		t.Fatalf("v1 snapshot = (%v, %v)", snapV1, err)
	}
	assertSealedAccountMatches(t, snapV1.GetAgentAccounts()[0], orig, v1Key, 1, wantHash)

	keys.latestVersion = 2
	snapV2, err := client.buildSnapshot(t.Context())
	if err != nil || len(snapV2.GetAgentAccounts()) != 1 {
		t.Fatalf("v2 snapshot = (%v, %v)", snapV2, err)
	}
	assertSealedAccountMatches(t, snapV2.GetAgentAccounts()[0], orig, v2Key, 2, wantHash)
	if snapV2.GetAgentAccounts()[0].GetNormalizedLabelHash() != snapV1.GetAgentAccounts()[0].GetNormalizedLabelHash() {
		t.Fatalf("rotation changed normalized_label_hash: v1=%q v2=%q", snapV1.GetAgentAccounts()[0].GetNormalizedLabelHash(), snapV2.GetAgentAccounts()[0].GetNormalizedLabelHash())
	}

	out := make(chan *pb.DaemonEvent, 1)
	client.forwardEvent(t.Context(), StreamEvent{AgentAccounts: &AgentAccountsEvent{}}, out, nil)
	invEv := <-out
	assertSealedAccountMatches(t, invEv.GetAgentAccountInventory().GetAccounts()[0], orig, v2Key, 2, wantHash)
	client.newCloudRedactor().redactForCloud(t.Context(), invEv)
	assertSealedAccountMatches(t, invEv.GetAgentAccountInventory().GetAccounts()[0], orig, v2Key, 2, wantHash)

	for name, ev := range map[string]*pb.DaemonEvent{
		"list":    {Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{Ok: true, Payload: &pb.CommandResult_ListAccounts{ListAccounts: &pb.ListAgentAccountsResponse{Accounts: []*pb.AgentAccount{proto.CloneOf(orig)}}}}}},
		"add":     {Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{Ok: true, Payload: &pb.CommandResult_AddAccount{AddAccount: &pb.AddAgentAccountResponse{Account: proto.CloneOf(orig)}}}}},
		"update":  {Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{Ok: true, Payload: &pb.CommandResult_UpdateAccount{UpdateAccount: &pb.UpdateAgentAccountResponse{Account: proto.CloneOf(orig)}}}}},
		"refresh": {Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{Ok: true, Payload: &pb.CommandResult_RefreshAccount{RefreshAccount: &pb.RefreshAgentAccountResponse{Account: proto.CloneOf(orig)}}}}},
		"test":    {Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{Ok: true, Payload: &pb.CommandResult_TestAccount{TestAccount: &pb.TestAgentAccountResponse{Account: proto.CloneOf(orig)}}}}},
	} {
		t.Run("result_"+name, func(t *testing.T) {
			client.newCloudRedactor().redactForCloud(t.Context(), ev)
			var got *pb.AgentAccount
			switch p := ev.GetResult().GetPayload().(type) {
			case *pb.CommandResult_ListAccounts:
				got = p.ListAccounts.GetAccounts()[0]
			case *pb.CommandResult_AddAccount:
				got = p.AddAccount.GetAccount()
			case *pb.CommandResult_UpdateAccount:
				got = p.UpdateAccount.GetAccount()
			case *pb.CommandResult_RefreshAccount:
				got = p.RefreshAccount.GetAccount()
			case *pb.CommandResult_TestAccount:
				got = p.TestAccount.GetAccount()
			}
			assertSealedAccountMatches(t, got, orig, v2Key, 2, wantHash)
		})
	}

	legacyClient := newTestClient(StreamStores{})
	legacyClient.contentKeys = &versionedUserContentKeys{userID: "user-1", legacy: true}
	legacyGot := proto.CloneOf(orig)
	legacyClient.newCloudRedactor().redactForCloud(t.Context(), legacyGot)
	if !proto.Equal(legacyGot, orig) {
		t.Fatalf("legacy account mutated: got=%v want=%v", legacyGot, orig)
	}

	closedClient := newTestClient(StreamStores{})
	closedClient.contentKeys = &versionedUserContentKeys{userID: "user-1", closed: true}
	closedGot := proto.CloneOf(orig)
	closedClient.newCloudRedactor().redactForCloud(t.Context(), closedGot)
	if closedGot.GetLabel() != "" || closedGot.GetLastTestError() != "" || closedGot.GetUsage() != nil ||
		closedGot.GetSealedBody() != nil || closedGot.GetSyncedLabelSealedBody() != nil ||
		closedGot.GetReportedLabelSealedBody() != nil || closedGot.GetNormalizedLabelHash() != "" {
		t.Fatalf("fail-closed account leaked content or partial seal: %v", closedGot)
	}
	if closedGot.GetId() != orig.GetId() || closedGot.GetProvider() != orig.GetProvider() {
		t.Fatalf("fail-closed account lost header fields: %v", closedGot)
	}
}

func TestAccountUsageReportSealAndApplyRoundTrip(t *testing.T) {
	v1Key := bytes.Repeat([]byte{0x41}, 32)
	v2Key := bytes.Repeat([]byte{0x42}, 32)
	keys := &versionedUserContentKeys{
		userID:        "user-1",
		latestVersion: 2,
		versions:      map[uint32][]byte{1: v1Key, 2: v2Key},
		orgKeys:       map[string][]byte{"org-a": bytes.Repeat([]byte{0x43}, 32)},
	}
	fetched := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	reset5h := fetched.Add(2 * time.Hour)
	reset7d := fetched.Add(48 * time.Hour)
	until := fetched.Add(15 * time.Minute)
	report := &pb.AgentAccountUsageReport{
		LocalAgentAccountId: "local-a",
		ThrottledUntilAt:    timestamppb.New(until),
		Usage: &pb.UsageSnapshot{
			Util_5H:   0.45,
			Util_7D:   0.72,
			Reset_5H:  timestamppb.New(reset5h),
			Reset_7D:  timestamppb.New(reset7d),
			Status:    "active",
			PlanTier:  "max",
			FetchedAt: timestamppb.New(fetched),
			ModelWindows: []*pb.UsageModelWindow{
				{ModelName: "claude-sonnet", Util: 0.6, ResetsAt: timestamppb.New(reset7d)},
			},
		},
	}

	sender := NewStreamClient(StreamClientConfig{
		CloudControl: fixedCloudControl("full"),
		ContentKeys:  keys,
		Logger:       zerolog.Nop(),
	})
	outbound := make(chan *pb.DaemonEvent, 1)
	sender.forwardEvent(t.Context(), StreamEvent{AgentAccountUsageReport: report}, outbound, nil)
	ev := <-outbound
	sender.newCloudRedactor().redactForCloud(t.Context(), ev)
	wire := ev.GetAgentAccountUsageReport()
	if wire.GetLocalAgentAccountId() != "local-a" || !wire.GetThrottledUntilAt().AsTime().Equal(until) || !wire.GetUsage().GetFetchedAt().AsTime().Equal(fetched) {
		t.Fatalf("wire report lost header metadata: %v", wire)
	}
	if wire.GetUsage().GetUtil_5H() != 0 || wire.GetUsage().GetUtil_7D() != 0 || wire.GetUsage().GetReset_5H() != nil ||
		wire.GetUsage().GetReset_7D() != nil || wire.GetUsage().GetStatus() != "" || wire.GetUsage().GetPlanTier() != "" ||
		len(wire.GetUsage().GetModelWindows()) != 0 {
		t.Fatalf("wire usage report leaked plaintext body fields: %v", wire.GetUsage())
	}
	if wire.GetSealedBody() == nil || wire.GetSealedBody().GetSealedType() != "bossanova.v1.AgentAccountUsageReport" {
		t.Fatalf("wire report missing sealed body: %v", wire.GetSealedBody())
	}

	capture := &sharedUsageCapture{}
	receiver := NewStreamClient(StreamClientConfig{
		CloudControl:  fixedCloudControl("full"),
		ContentKeys:   keys,
		UsageShare:    capture,
		UsageRecorder: capture,
		Logger:        zerolog.Nop(),
	})
	applyCmd := &pb.ApplyAgentAccountUsageCommand{
		LocalAgentAccountId: "local-b",
		IsUsagePoller:       false,
		ThrottledUntilAt:    wire.GetThrottledUntilAt(),
		Usage:               &pb.UsageSnapshot{FetchedAt: wire.GetUsage().GetFetchedAt()},
		SealedBody:          wire.GetSealedBody(),
	}
	res := receiver.dispatchCommand(t.Context(), &pb.OrchestratorCommand{
		CommandId: "apply-sealed",
		Cmd:       &pb.OrchestratorCommand_ApplyAgentAccountUsage{ApplyAgentAccountUsage: applyCmd},
	}, nil).GetResult()
	if !res.GetOk() {
		t.Fatalf("dispatchCommand ApplyAgentAccountUsage = %v", res)
	}
	want := domain.UsageSnapshot{
		Util5h:       0.45,
		Util7d:       0.72,
		Reset5h:      &reset5h,
		Reset7d:      &reset7d,
		Status:       "active",
		PlanTier:     "max",
		FetchedAt:    &fetched,
		ModelWindows: []domain.UsageModelWindow{{ModelName: "claude-sonnet", Util: 0.6, ResetsAt: &reset7d}},
	}
	if capture.accountID != "local-b" || !capture.until.Equal(until) || !reflect.DeepEqual(capture.snapshot, want) {
		t.Fatalf("recorded = (id=%q until=%v snap=%#v), want %#v", capture.accountID, capture.until, capture.snapshot, want)
	}

	directCapture := &sharedUsageCapture{}
	receiver.usageShare, receiver.usageRecorder = directCapture, directCapture
	directRes := receiver.dispatchApplyAgentAccountUsage(t.Context(), "apply-direct", proto.CloneOf(applyCmd)).GetResult()
	if !directRes.GetOk() || !reflect.DeepEqual(directCapture.snapshot, want) {
		t.Fatalf("direct dispatchApplyAgentAccountUsage = (%v, %#v)", directRes, directCapture.snapshot)
	}

	t.Run("records_sealed_snapshot_under_encryption_required", func(t *testing.T) {
		requiredCapture := &sharedUsageCapture{}
		requiredReceiver := NewStreamClient(StreamClientConfig{
			CloudControl:  switchOnPolicy(fixedCloudControl("full")),
			ContentKeys:   keys,
			UsageShare:    requiredCapture,
			UsageRecorder: requiredCapture,
			Logger:        zerolog.Nop(),
		})
		got := requiredReceiver.dispatchCommand(t.Context(), &pb.OrchestratorCommand{
			CommandId: "apply-sealed-required",
			Cmd:       &pb.OrchestratorCommand_ApplyAgentAccountUsage{ApplyAgentAccountUsage: proto.CloneOf(applyCmd)},
		}, nil).GetResult()
		if !got.GetOk() || requiredCapture.calls != 1 || !reflect.DeepEqual(requiredCapture.snapshot, want) {
			t.Fatalf("sealed snapshot under encryption required = (%v, calls=%d, %#v), want recorded %#v", got, requiredCapture.calls, requiredCapture.snapshot, want)
		}
	})

	orgSealed, err := envelope.Seal(report, &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-a", KeyVersion: 1}, nil, cloudBodySealer{key: keys.orgKeys["org-a"]})
	if err != nil {
		t.Fatal(err)
	}
	otherUserKey := bytes.Repeat([]byte{0x44}, 32)
	otherUserSealed, err := envelope.Seal(report, &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER, ScopeId: "user-other", KeyVersion: 1}, nil, cloudBodySealer{key: otherUserKey})
	if err != nil {
		t.Fatal(err)
	}
	for name, badBody := range map[string]*pb.SealedBody{
		"org_key":    orgSealed.GetSealedBody(),
		"other_user": otherUserSealed.GetSealedBody(),
	} {
		t.Run("refuses_"+name, func(t *testing.T) {
			refuseCapture := &sharedUsageCapture{}
			receiver.usageShare, receiver.usageRecorder = refuseCapture, refuseCapture
			badCmd := &pb.ApplyAgentAccountUsageCommand{
				LocalAgentAccountId: "local-b",
				Usage:               &pb.UsageSnapshot{FetchedAt: timestamppb.New(fetched)},
				SealedBody:          badBody,
			}
			got := receiver.dispatchCommand(t.Context(), &pb.OrchestratorCommand{
				CommandId: "bad-" + name,
				Cmd:       &pb.OrchestratorCommand_ApplyAgentAccountUsage{ApplyAgentAccountUsage: badCmd},
			}, nil).GetResult()
			if got.GetOk() || got.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION || refuseCapture.calls != 0 {
				t.Fatalf("refused = (%v, calls=%d), want FAILED_PRECONDITION and 0 calls", got, refuseCapture.calls)
			}
		})
	}

	t.Run("missing_key_applies_plaintext_headers", func(t *testing.T) {
		noKeyCapture := &sharedUsageCapture{}
		unkeyedReceiver := NewStreamClient(StreamClientConfig{
			CloudControl:  fixedCloudControl("full"),
			ContentKeys:   &versionedUserContentKeys{userID: "user-1", latestVersion: 0, versions: map[uint32][]byte{}},
			UsageShare:    noKeyCapture,
			UsageRecorder: noKeyCapture,
			Logger:        zerolog.Nop(),
		})
		pollerCmd := &pb.ApplyAgentAccountUsageCommand{
			LocalAgentAccountId: "local-b",
			IsUsagePoller:       true,
			ThrottledUntilAt:    timestamppb.New(until),
			Usage:               &pb.UsageSnapshot{FetchedAt: timestamppb.New(fetched)},
			SealedBody:          wire.GetSealedBody(),
		}
		got := unkeyedReceiver.dispatchCommand(t.Context(), &pb.OrchestratorCommand{
			CommandId: "missing-key-dispatch",
			Cmd:       &pb.OrchestratorCommand_ApplyAgentAccountUsage{ApplyAgentAccountUsage: proto.CloneOf(pollerCmd)},
		}, nil).GetResult()
		if got.GetOk() || got.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
			t.Fatalf("dispatch result = %v, want FAILED_PRECONDITION", got)
		}
		if noKeyCapture.calls != 0 {
			t.Fatalf("RecordUsageProbe calls = %d, want 0", noKeyCapture.calls)
		}
		if noKeyCapture.accountID != "local-b" || !noKeyCapture.poller || !noKeyCapture.until.Equal(until) {
			t.Fatalf("headers not applied on unopenable dispatch = (id=%q poller=%v until=%v)", noKeyCapture.accountID, noKeyCapture.poller, noKeyCapture.until)
		}

		directNoKey := &sharedUsageCapture{}
		unkeyedReceiver.usageShare, unkeyedReceiver.usageRecorder = directNoKey, directNoKey
		directGot := unkeyedReceiver.dispatchApplyAgentAccountUsage(t.Context(), "missing-key-direct", proto.CloneOf(pollerCmd)).GetResult()
		if directGot.GetOk() || directGot.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
			t.Fatalf("direct result = %v, want FAILED_PRECONDITION", directGot)
		}
		if directNoKey.calls != 0 || directNoKey.accountID != "local-b" || !directNoKey.poller || !directNoKey.until.Equal(until) {
			t.Fatalf("headers not applied on direct call = (calls=%d id=%q poller=%v until=%v)", directNoKey.calls, directNoKey.accountID, directNoKey.poller, directNoKey.until)
		}
	})

	t.Run("fail_closed_clears_usage_snapshot", func(t *testing.T) {
		closedKeys := &versionedUserContentKeys{
			userID:        "user-1",
			latestVersion: 1,
			versions:      map[uint32][]byte{1: v1Key},
			closed:        true,
		}
		closedSender := NewStreamClient(StreamClientConfig{
			CloudControl: fixedCloudControl("full"),
			ContentKeys:  closedKeys,
			Logger:       zerolog.Nop(),
		})
		got := closedSender.newCloudRedactor().agentAccountUsageReport(t.Context(), report)
		if got.GetUsage() != nil || got.GetSealedBody() != nil {
			t.Fatalf("fail-closed usage report kept usage=%v sealed=%v, want both nil", got.GetUsage(), got.GetSealedBody())
		}
		if got.GetLocalAgentAccountId() != "local-a" || !got.GetThrottledUntilAt().AsTime().Equal(until) {
			t.Fatalf("fail-closed usage report dropped header metadata: %v", got)
		}

		// A report pre-sealed under v2 hitting a redactor rotated to v3 also clears Usage.
		rotatedKeys := &versionedUserContentKeys{
			userID:        "user-1",
			latestVersion: 3,
			versions:      map[uint32][]byte{1: v1Key, 2: v2Key, 3: bytes.Repeat([]byte{0x45}, 32)},
		}
		rotatedSender := NewStreamClient(StreamClientConfig{
			CloudControl: fixedCloudControl("full"),
			ContentKeys:  rotatedKeys,
			Logger:       zerolog.Nop(),
		})
		rotated := rotatedSender.newCloudRedactor().agentAccountUsageReport(t.Context(), wire)
		if rotated.GetUsage() != nil || rotated.GetSealedBody() != nil {
			t.Fatalf("rotated mismatch kept usage=%v sealed=%v, want both nil", rotated.GetUsage(), rotated.GetSealedBody())
		}
	})
}

func TestOpensSealedAccountCommands(t *testing.T) {
	v1Key := bytes.Repeat([]byte{0x51}, 32)
	orgKey := bytes.Repeat([]byte{0x52}, 32)
	userRef := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER, ScopeId: "user-1", KeyVersion: 1}
	orgRef := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-a", KeyVersion: 1}
	keys := &versionedUserContentKeys{
		userID:        "user-1",
		latestVersion: 1,
		versions:      map[uint32][]byte{1: v1Key},
		orgKeys:       map[string][]byte{"org-a": orgKey},
	}

	newClient := func() (*StreamClient, *fakeCommandHandler) {
		h := &fakeCommandHandler{
			addAccountResult:    &pb.AddAgentAccountResponse{Account: &pb.AgentAccount{Id: "acc-new", Provider: "claude", Label: "Work Secret"}},
			updateAccountResult: &pb.UpdateAgentAccountResponse{Account: &pb.AgentAccount{Id: "acc-1", Provider: "claude", Label: "Renamed Secret"}},
		}
		c := NewStreamClient(StreamClientConfig{
			Logger:         zerolog.Nop(),
			CommandHandler: h,
			CloudControl:   fixedCloudControl("full"),
			ContentKeys:    keys,
		})
		return c, h
	}

	t.Run("opens AddAgentAccountCommand and seals response", func(t *testing.T) {
		c, h := newClient()
		sealedReq, err := envelope.Seal(&pb.ProxyAddAgentAccountRequest{
			DaemonId:   "daemon-1",
			Provider:   "claude",
			Label:      "Work Secret",
			Priority:   3,
			Credential: []byte(`{"token":"super-secret"}`),
		}, userRef, []string{"provider"}, cloudBodySealer{key: v1Key})
		if err != nil {
			t.Fatal(err)
		}
		res := dispatchResult(t, c, &pb.OrchestratorCommand{
			CommandId: "add-1",
			Cmd: &pb.OrchestratorCommand_AddAccount{AddAccount: &pb.AddAgentAccountCommand{
				Provider:   "claude",
				Priority:   3,
				SealedBody: sealedReq.GetSealedBody(),
			}},
		})
		if !res.GetOk() {
			t.Fatalf("add result = %v", res)
		}
		if h.addAccountCmd.GetLabel() != "Work Secret" || string(h.addAccountCmd.GetCredential()) != `{"token":"super-secret"}` || h.addAccountCmd.GetSealedBody() != nil {
			t.Fatalf("handler addAccountCmd = %v", h.addAccountCmd)
		}
		acct := res.GetAddAccount().GetAccount()
		if acct.GetLabel() != "" || acct.GetSealedBody() == nil {
			t.Fatalf("AddAccount response left label unsealed: %v", acct)
		}
	})

	t.Run("opens UpdateAgentAccountCommand and seals response", func(t *testing.T) {
		c, h := newClient()
		sealedReq, err := envelope.Seal(&pb.ProxyUpdateAgentAccountRequest{
			DaemonId:      "daemon-1",
			Id:            "acc-1",
			Label:         proto.String("Renamed Secret"),
			AllowedModels: []string{"claude-sonnet", "claude-opus"},
		}, userRef, []string{"id"}, cloudBodySealer{key: v1Key})
		if err != nil {
			t.Fatal(err)
		}
		res := dispatchResult(t, c, &pb.OrchestratorCommand{
			CommandId: "upd-1",
			Cmd: &pb.OrchestratorCommand_UpdateAccount{UpdateAccount: &pb.UpdateAgentAccountCommand{
				Id:         "acc-1",
				SealedBody: sealedReq.GetSealedBody(),
			}},
		})
		if !res.GetOk() {
			t.Fatalf("update result = %v", res)
		}
		if h.updateAccountCmd.GetLabel() != "Renamed Secret" || !slices.Equal(h.updateAccountCmd.GetAllowedModels(), []string{"claude-sonnet", "claude-opus"}) || h.updateAccountCmd.GetSealedBody() != nil {
			t.Fatalf("handler updateAccountCmd = %v", h.updateAccountCmd)
		}
		acct := res.GetUpdateAccount().GetAccount()
		if acct.GetLabel() != "" || acct.GetSealedBody() == nil {
			t.Fatalf("UpdateAccount response left label unsealed: %v", acct)
		}
	})

	t.Run("refuses org-scoped or wrong-user account commands", func(t *testing.T) {
		c, h := newClient()
		orgAdd, err := envelope.Seal(&pb.ProxyAddAgentAccountRequest{Provider: "claude", Label: "x"}, orgRef, []string{"provider"}, cloudBodySealer{key: orgKey})
		if err != nil {
			t.Fatal(err)
		}
		otherKey := bytes.Repeat([]byte{0x53}, 32)
		otherUpd, err := envelope.Seal(&pb.ProxyUpdateAgentAccountRequest{Id: "acc-1", Label: proto.String("x")}, &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER, ScopeId: "other-user", KeyVersion: 1}, []string{"id"}, cloudBodySealer{key: otherKey})
		if err != nil {
			t.Fatal(err)
		}
		addRes := dispatchResult(t, c, &pb.OrchestratorCommand{
			CommandId: "bad-add",
			Cmd:       &pb.OrchestratorCommand_AddAccount{AddAccount: &pb.AddAgentAccountCommand{Provider: "claude", SealedBody: orgAdd.GetSealedBody()}},
		})
		if addRes.GetOk() || addRes.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION || h.addAccountCmd != nil {
			t.Fatalf("org-key add result = %v, cmd=%v", addRes, h.addAccountCmd)
		}
		updRes := dispatchResult(t, c, &pb.OrchestratorCommand{
			CommandId: "bad-upd",
			Cmd:       &pb.OrchestratorCommand_UpdateAccount{UpdateAccount: &pb.UpdateAgentAccountCommand{Id: "acc-1", SealedBody: otherUpd.GetSealedBody()}},
		})
		if updRes.GetOk() || updRes.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION || h.updateAccountCmd != nil {
			t.Fatalf("other-user update result = %v, cmd=%v", updRes, h.updateAccountCmd)
		}
	})

	t.Run("seals errors from user-scoped account commands", func(t *testing.T) {
		c, h := newClient()
		const secretLabel = "Secret Duplicate Label"
		h.returnErr = errors.New(`claude account with label "` + secretLabel + `" already exists`)
		sealedReq, err := envelope.Seal(&pb.ProxyAddAgentAccountRequest{
			DaemonId: "daemon-1",
			Provider: "claude",
			Label:    secretLabel,
		}, userRef, []string{"provider"}, cloudBodySealer{key: v1Key})
		if err != nil {
			t.Fatal(err)
		}
		res := dispatchResult(t, c, &pb.OrchestratorCommand{
			CommandId: "add-dup",
			Cmd: &pb.OrchestratorCommand_AddAccount{AddAccount: &pb.AddAgentAccountCommand{
				Provider:   "claude",
				SealedBody: sealedReq.GetSealedBody(),
			}},
		})
		if res.GetOk() {
			t.Fatalf("expected error result, got %v", res)
		}
		if res.GetError() != "" || strings.Contains(res.String(), secretLabel) {
			t.Fatalf("user-scoped sealed command error leaked plaintext: %v", res)
		}
		if res.GetSealedError().GetSealedBody() == nil {
			t.Fatalf("expected sealed_error on result, got %v", res)
		}
		opened, err := envelope.Open(res.GetSealedError(), commandErrorIdentityFields, cloudBodySealer{key: v1Key})
		if err != nil {
			t.Fatalf("open sealed_error: %v", err)
		}
		if opened.GetError() != h.returnErr.Error() {
			t.Fatalf("opened error = %q, want %q", opened.GetError(), h.returnErr.Error())
		}
	})
}
