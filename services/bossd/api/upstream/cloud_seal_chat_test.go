package upstream

import (
	"bytes"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestSealsChatStatusAndBroadcastEgress(t *testing.T) {
	statusFields := []string{"session_id", "agent_session_id"}
	bcastFields := []string{"broadcast_id", "origin_chat_id", "selector", "expires_at"}

	t.Run("seals ChatStatusDelta waiting_reason under session org key", func(t *testing.T) {
		c, _, _ := sealingClient()
		orig := &pb.ChatStatusDelta{
			SessionId:      "sa",
			AgentSessionId: "ca",
			Status:         pb.ChatStatus_CHAT_STATUS_WAITING,
			WaitingReason:  "awaiting checks_passed_ready on acme/a#42",
		}
		ev := &pb.DaemonEvent{Event: &pb.DaemonEvent_Status{Status: proto.CloneOf(orig)}}
		c.newCloudRedactor().redactForCloud(t.Context(), ev)
		got := ev.GetStatus()
		if got.GetWaitingReason() != "" {
			t.Fatalf("plaintext waiting_reason leaked on wire: %q", got.GetWaitingReason())
		}
		if got.GetSessionId() != "sa" || got.GetAgentSessionId() != "ca" || got.GetStatus() != pb.ChatStatus_CHAT_STATUS_WAITING {
			t.Fatalf("header fields altered: %v", got)
		}
		if ref := got.GetSealedBody().GetKeyRef(); ref.GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION || ref.GetScopeId() != "org-a" {
			t.Fatalf("unexpected key ref: %v", ref)
		}
		prior := proto.CloneOf(got.GetSealedBody())
		got.WaitingReason = "stray plaintext"
		c.newCloudRedactor().redactForCloud(t.Context(), got)
		if got.GetWaitingReason() != "" || !proto.Equal(prior, got.GetSealedBody()) {
			t.Fatalf("repeated redaction did not preserve sealed body: %v", got)
		}
		openEgress(t, got, got.GetSealedBody(), statusFields, sealKeyA)
		if got.GetWaitingReason() != orig.GetWaitingReason() || orig.GetSealedBody() != nil {
			t.Fatalf("opened waiting_reason = %q, want %q", got.GetWaitingReason(), orig.GetWaitingReason())
		}
	})

	t.Run("seals BroadcastEgress message under origin chat session org key", func(t *testing.T) {
		c, _, _ := sealingClient()
		orig := &pb.BroadcastEgress{
			BroadcastId:    "b-1",
			OriginDaemonId: "daemon-origin",
			OriginChatId:   "ca",
			Message:        "secret broadcast message",
			Selector:       &pb.BroadcastSelector{Clauses: []*pb.BroadcastSelectorClause{{RepoIds: []string{"a"}}}},
			ExpiresAt:      timestamppb.New(time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)),
		}
		ev := &pb.DaemonEvent{Event: &pb.DaemonEvent_EgressBroadcast{EgressBroadcast: proto.CloneOf(orig)}}
		c.newCloudRedactor().redactForCloud(t.Context(), ev)
		got := ev.GetEgressBroadcast()
		if got.GetMessage() != "" {
			t.Fatalf("plaintext broadcast message leaked on wire: %q", got.GetMessage())
		}
		if got.GetBroadcastId() != "b-1" || got.GetOriginChatId() != "ca" || got.GetOriginDaemonId() != "daemon-origin" {
			t.Fatalf("header fields altered: %v", got)
		}
		if ref := got.GetSealedBody().GetKeyRef(); ref.GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION || ref.GetScopeId() != "org-a" {
			t.Fatalf("unexpected key ref: %v", ref)
		}
		got.OriginDaemonId = "daemon-stamped-by-bosso"
		openEgress(t, got, got.GetSealedBody(), bcastFields, sealKeyA)
		if got.GetMessage() != orig.GetMessage() || orig.GetSealedBody() != nil {
			t.Fatalf("opened message = %q, want %q", got.GetMessage(), orig.GetMessage())
		}

		cFallback, _, _ := sealingClient()
		cFallback.targetObjects = &targetFixture{objects: map[targetKey]CommandTargetObject{
			{"repo", "a"}:     {RepoID: "a", OriginURL: "https://github.com/acme/a"},
			{"session", "sa"}: {RepoID: "a"},
			{"chat", "ca"}:    {SessionID: "sa"},
		}}
		cFallback.cloudControl = fixedCloudControl("full")
		fallback := &pb.BroadcastEgress{BroadcastId: "b-fb", OriginChatId: "ca", Message: "secret"}
		cFallback.newCloudRedactor().redactForCloud(t.Context(), fallback)
		if fallback.GetMessage() != "" || fallback.GetSealedBody().GetKeyRef().GetScopeId() != "org-a" {
			t.Fatalf("session fallback did not resolve org-a: %v", fallback)
		}
	})

	t.Run("private mode blanks broadcast message before sealing", func(t *testing.T) {
		c, _, _ := sealingClient()
		c.cloudControl = fixedCloudControl("private")
		got := &pb.BroadcastEgress{BroadcastId: "b-priv", OriginChatId: "ca", Message: "private secret"}
		c.newCloudRedactor().redactForCloud(t.Context(), got)
		if got.GetMessage() != "" || got.GetSealedBody() == nil {
			t.Fatalf("private broadcast = %v, want sealed blank body", got)
		}
		openEgress(t, got, got.GetSealedBody(), bcastFields, sealKeyA)
		if got.GetMessage() != "" {
			t.Fatalf("private broadcast retained message inside sealed body: %q", got.GetMessage())
		}

		c2, _, _ := sealingClient()
		c2.cloudControl = fixedCloudControl("full")
		repeated := &pb.BroadcastEgress{BroadcastId: "b-rep", OriginChatId: "ca", Message: "now-private secret"}
		c2.newCloudRedactor().redactForCloud(t.Context(), repeated)
		c2.cloudControl = fixedCloudControl("private")
		c2.newCloudRedactor().redactForCloud(t.Context(), repeated)
		openEgress(t, repeated, repeated.GetSealedBody(), bcastFields, sealKeyA)
		if repeated.GetMessage() != "" {
			t.Fatalf("repeated private redaction retained sealed message: %q", repeated.GetMessage())
		}
	})

	t.Run("seals operator-issued BroadcastEgress under user key", func(t *testing.T) {
		c, _, _ := sealingClient()
		c.cloudControl = fixedCloudControl("full")
		orig := &pb.BroadcastEgress{
			BroadcastId:    "b-op",
			OriginDaemonId: "daemon-origin",
			OriginChatId:   "",
			Message:        "operator secret",
			Selector:       &pb.BroadcastSelector{Clauses: []*pb.BroadcastSelectorClause{{AgentNames: []string{"claude"}}}},
			ExpiresAt:      timestamppb.New(time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)),
		}
		got := proto.CloneOf(orig)
		c.newCloudRedactor().redactForCloud(t.Context(), got)
		if got.GetMessage() != "" {
			t.Fatalf("plaintext operator broadcast leaked on wire: %q", got.GetMessage())
		}
		if ref := got.GetSealedBody().GetKeyRef(); ref.GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER || ref.GetScopeId() != "user-1" {
			t.Fatalf("unexpected operator broadcast key ref: %v", ref)
		}
		openEgress(t, got, got.GetSealedBody(), bcastFields, sealKeyUser)
		if got.GetMessage() != orig.GetMessage() {
			t.Fatalf("opened operator broadcast = %q, want %q", got.GetMessage(), orig.GetMessage())
		}

		cPriv, _, _ := sealingClient()
		cPriv.cloudControl = fixedCloudControl("private")
		priv := proto.CloneOf(orig)
		cPriv.newCloudRedactor().redactForCloud(t.Context(), priv)
		if priv.GetMessage() != "" || priv.GetSealedBody() == nil {
			t.Fatalf("private operator broadcast = %v, want sealed blank body", priv)
		}
		openEgress(t, priv, priv.GetSealedBody(), bcastFields, sealKeyUser)
		if priv.GetMessage() != "" {
			t.Fatalf("private operator broadcast retained message inside sealed body: %q", priv.GetMessage())
		}
	})

	t.Run("fails closed on rotation, unknown key state, and unscoped broadcast", func(t *testing.T) {
		c := sealedClient(egressKeys{held: true, closed: true, userID: "user-1"})
		c.targetObjects = &targetFixture{objects: map[targetKey]CommandTargetObject{
			{"repo", "repo"}:    {RepoID: "repo", OriginURL: "https://github.com/acme/repo"},
			{"session", "sess"}: {RepoID: "repo"},
			{"chat", "chat"}:    {RepoID: "repo", SessionID: "sess"},
		}}
		status := &pb.ChatStatusDelta{SessionId: "sess", AgentSessionId: "chat", WaitingReason: "secret wait"}
		bcast := &pb.BroadcastEgress{BroadcastId: "b-rot", OriginChatId: "chat", Message: "secret bcast"}
		opRot := &pb.BroadcastEgress{BroadcastId: "b-op-rot", OriginChatId: "", Message: "operator secret"}
		c.newCloudRedactor().redactForCloud(t.Context(), status)
		c.newCloudRedactor().redactForCloud(t.Context(), bcast)
		c.newCloudRedactor().redactForCloud(t.Context(), opRot)
		if status.GetWaitingReason() != "" || status.GetSealedBody() != nil {
			t.Fatalf("rotation leaked or sealed status: %v", status)
		}
		if bcast.GetMessage() != "" || bcast.GetSealedBody() != nil {
			t.Fatalf("rotation leaked or sealed broadcast: %v", bcast)
		}
		if opRot.GetMessage() != "" || opRot.GetSealedBody() != nil {
			t.Fatalf("rotation leaked or sealed operator broadcast: %v", opRot)
		}

		cUnknown := sealedClient(egressKeys{})
		cUnknown.targetObjects = c.targetObjects
		cUnknown.contentKeys = contentkeys.New(contentkeys.Config{})
		statusU := &pb.ChatStatusDelta{SessionId: "sess", AgentSessionId: "chat", WaitingReason: "secret wait"}
		bcastU := &pb.BroadcastEgress{BroadcastId: "b-unk", OriginChatId: "chat", Message: "secret bcast"}
		opUnk := &pb.BroadcastEgress{BroadcastId: "b-op-unk", OriginChatId: "", Message: "operator secret"}
		cUnknown.newCloudRedactor().redactForCloud(t.Context(), statusU)
		cUnknown.newCloudRedactor().redactForCloud(t.Context(), bcastU)
		cUnknown.newCloudRedactor().redactForCloud(t.Context(), opUnk)
		if statusU.GetWaitingReason() != "" || statusU.GetSealedBody() != nil {
			t.Fatalf("unknown key state leaked status: %v", statusU)
		}
		if bcastU.GetMessage() != "" || bcastU.GetSealedBody() != nil {
			t.Fatalf("unknown key state leaked broadcast: %v", bcastU)
		}
		if opUnk.GetMessage() != "" || opUnk.GetSealedBody() != nil {
			t.Fatalf("unknown key state leaked operator broadcast: %v", opUnk)
		}

		cKeyed, _, _ := sealingClient()
		cKeyed.cloudControl = fixedCloudControl("full")
		missingChat := &pb.BroadcastEgress{BroadcastId: "b-missing", OriginChatId: "missing-chat", Message: "orphan secret"}
		cKeyed.newCloudRedactor().redactForCloud(t.Context(), missingChat)
		if missingChat.GetMessage() != "" || missingChat.GetSealedBody() != nil {
			t.Fatalf("unresolvable origin chat broadcast on keyed daemon leaked plaintext: %v", missingChat)
		}

		cNoUser, _, _ := sealingClient()
		cNoUser.cloudControl = fixedCloudControl("full")
		cNoUser.contentKeys = commandKeys{orgs: map[string]string{"https://github.com/acme/a": "org-a"}, keys: map[string][]byte{"org-a": sealKeyA}, opens: &atomic.Int32{}}
		opNoUser := &pb.BroadcastEgress{BroadcastId: "b-op-nouser", OriginChatId: "", Message: "operator secret"}
		cNoUser.newCloudRedactor().redactForCloud(t.Context(), opNoUser)
		if opNoUser.GetMessage() != "" || opNoUser.GetSealedBody() != nil {
			t.Fatalf("operator broadcast without user scope leaked plaintext: %v", opNoUser)
		}
	})

	t.Run("legacy unowned daemon keeps plaintext", func(t *testing.T) {
		c := sealedClient(egressKeys{})
		c.targetObjects = &targetFixture{objects: map[targetKey]CommandTargetObject{
			{"repo", "repo"}:    {RepoID: "repo", OriginURL: "https://github.com/acme/repo"},
			{"session", "sess"}: {RepoID: "repo"},
			{"chat", "chat"}:    {RepoID: "repo", SessionID: "sess"},
		}}
		manager := contentkeys.New(contentkeys.Config{Roster: unownedRoster{}, Remote: &ContentKeyRemote{}})
		if manager.Sync(t.Context()) == nil {
			t.Fatal("unowned device unexpectedly synchronized")
		}
		c.contentKeys = manager

		status := &pb.ChatStatusDelta{SessionId: "sess", AgentSessionId: "chat", WaitingReason: "plain wait"}
		bcast := &pb.BroadcastEgress{BroadcastId: "b-leg", OriginChatId: "chat", Message: "plain bcast"}
		opBcast := &pb.BroadcastEgress{BroadcastId: "b-op", OriginChatId: "", Message: "plain op"}
		c.newCloudRedactor().redactForCloud(t.Context(), status)
		c.newCloudRedactor().redactForCloud(t.Context(), bcast)
		c.newCloudRedactor().redactForCloud(t.Context(), opBcast)
		if status.GetWaitingReason() != "plain wait" || status.GetSealedBody() != nil {
			t.Fatalf("unowned daemon dropped status waiting_reason: %v", status)
		}
		if bcast.GetMessage() != "plain bcast" || bcast.GetSealedBody() != nil {
			t.Fatalf("unowned daemon dropped broadcast message: %v", bcast)
		}
		if opBcast.GetMessage() != "plain op" || opBcast.GetSealedBody() != nil {
			t.Fatalf("unowned daemon dropped operator broadcast message: %v", opBcast)
		}
	})
}

func TestOpensSealedBroadcast(t *testing.T) {
	const secret = "roll out the canary build now"

	sealBroadcast := func(t *testing.T, originDaemon *StreamClient, egress *pb.BroadcastEgress) *pb.BroadcastEgress {
		t.Helper()
		cloned := proto.CloneOf(egress)
		originDaemon.newCloudRedactor().redactForCloud(t.Context(), cloned)
		if cloned.GetMessage() != "" || cloned.GetSealedBody() == nil {
			t.Fatalf("origin did not seal broadcast: %v", cloned)
		}
		return cloned
	}

	relayedCommand := func(egress *pb.BroadcastEgress, stampedDaemonID string) *pb.OrchestratorCommand {
		return &pb.OrchestratorCommand{
			CommandId: "cmd-bcast",
			Cmd: &pb.OrchestratorCommand_Broadcast{
				Broadcast: &pb.BroadcastCommand{
					BroadcastId:    egress.GetBroadcastId(),
					Selector:       egress.GetSelector(),
					OriginDaemonId: stampedDaemonID,
					OriginChatId:   egress.GetOriginChatId(),
					ExpiresAt:      egress.GetExpiresAt(),
					SealedBody:     proto.CloneOf(egress.GetSealedBody()),
				},
			},
		}
	}

	t.Run("opens sealed broadcast relayed with stamped origin_daemon_id across multiple repos", func(t *testing.T) {
		origin, _, _ := sealingClient()
		sealed := sealBroadcast(t, origin, &pb.BroadcastEgress{
			BroadcastId:    "bcast-42",
			OriginDaemonId: "daemon-self-reported",
			OriginChatId:   "ca",
			Message:        secret,
			Selector:       &pb.BroadcastSelector{Clauses: []*pb.BroadcastSelectorClause{{RepoIds: []string{"a"}}}},
			ExpiresAt:      timestamppb.New(time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)),
		})

		receiver, handler, _ := sealingClient()
		cmd := relayedCommand(sealed, "daemon-authenticated-by-bosso")
		result := dispatchResult(t, receiver, cmd)
		if !result.GetOk() {
			t.Fatalf("dispatch result = %v, want Ok", result)
		}
		got := handler.broadcastCmd
		if got == nil {
			t.Fatal("DeliverBroadcast was not invoked")
		}
		if got.GetMessage() != secret || got.GetBroadcastId() != "bcast-42" || got.GetOriginChatId() != "ca" || got.GetOriginDaemonId() != "daemon-authenticated-by-bosso" || got.GetSealedBody() != nil {
			t.Fatalf("DeliverBroadcast received unexpected command: %v", got)
		}

		emptyReceiver, emptyHandler, _ := sealingClient()
		emptyReceiver.targetObjects = &targetFixture{objects: map[targetKey]CommandTargetObject{}}
		result = dispatchResult(t, emptyReceiver, relayedCommand(sealed, "daemon-authenticated-by-bosso"))
		if !result.GetOk() || emptyHandler.broadcastCmd.GetMessage() != secret {
			t.Fatalf("zero-repo receiver failed to open broadcast: result=%v cmd=%v", result, emptyHandler.broadcastCmd)
		}
	})

	t.Run("opens user-scoped broadcast key ref", func(t *testing.T) {
		userKey := bytes.Repeat([]byte{0x55}, 32)
		receiver, handler, _ := sealingClient()
		receiver.contentKeys = commandKeys{
			keys:  map[string][]byte{"user-1": userKey},
			opens: &atomic.Int32{},
		}
		userRef := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER, ScopeId: "user-1", KeyVersion: 1}
		sealedUser, err := envelope.Seal(&pb.BroadcastEgress{BroadcastId: "b-user", OriginChatId: "cu", Message: secret}, userRef, broadcastIdentityFields, cloudBodySealer{key: userKey})
		if err != nil {
			t.Fatal(err)
		}
		cmd := &pb.OrchestratorCommand{
			CommandId: "cmd-user-bcast",
			Cmd: &pb.OrchestratorCommand_Broadcast{
				Broadcast: &pb.BroadcastCommand{
					BroadcastId:  "b-user",
					OriginChatId: "cu",
					SealedBody:   sealedUser.GetSealedBody(),
				},
			},
		}
		result := dispatchResult(t, receiver, cmd)
		if !result.GetOk() || handler.broadcastCmd.GetMessage() != secret {
			t.Fatalf("user-scoped broadcast failed: result=%v cmd=%v", result, handler.broadcastCmd)
		}
	})

	t.Run("scopes local delivery to the broadcast key scope", func(t *testing.T) {
		newMultiOrgReceiver := func() (*StreamClient, *fakeCommandHandler) {
			receiver, handler, _ := sealingClient()
			receiver.targetObjects = &targetFixture{objects: map[targetKey]CommandTargetObject{
				{"repo", "a"}:     {RepoID: "a", OriginURL: "https://github.com/acme/a"},
				{"repo", "a-ro"}:  {RepoID: "a-ro", OriginURL: "https://github.com/acme/a"},
				{"repo", "b"}:     {RepoID: "b", OriginURL: "https://github.com/acme/b"},
				{"repo", "p"}:     {RepoID: "p", OriginURL: "https://github.com/personal/p"},
				{"repo", "u"}:     {RepoID: "u"},
				{"chat", "ca"}:    {RepoID: "a", SessionID: "sa"},
				{"chat", "cp"}:    {RepoID: "p", SessionID: "sp"},
				{"session", "sa"}: {RepoID: "a"},
				{"session", "sp"}: {RepoID: "p"},
			}}
			receiver.cloudControl = targetPolicy{
				machine: config.CloudControlFull,
				repos:   map[string]config.CloudControlMode{"a-ro": config.CloudControlReadOnly},
			}
			receiver.contentKeys = commandKeys{
				userID: "user-1",
				orgs: map[string]string{
					"https://github.com/acme/a":     "org-a",
					"https://github.com/acme/b":     "org-b",
					"https://github.com/personal/p": "user-1",
				},
				keys: map[string][]byte{
					"org-a":  sealKeyA,
					"org-b":  sealKeyB,
					"user-1": sealKeyUser,
				},
				opens: &atomic.Int32{},
			}
			return receiver, handler
		}

		allRepos := []string{"a", "a-ro", "b", "p", "u"}
		cases := []struct {
			name    string
			egress  func(origin *StreamClient) *pb.BroadcastEgress
			allowed map[string]bool
		}{
			{
				name: "org A chat broadcast reaches only org A cloud-allowed repos",
				egress: func(origin *StreamClient) *pb.BroadcastEgress {
					return sealBroadcast(t, origin, &pb.BroadcastEgress{
						BroadcastId:  "b-org-a",
						OriginChatId: "ca",
						Message:      secret,
						Selector:     &pb.BroadcastSelector{Clauses: []*pb.BroadcastSelectorClause{{AgentNames: []string{"claude"}}}},
						ExpiresAt:    timestamppb.New(time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)),
					})
				},
				allowed: map[string]bool{"a": true},
			},
			{
				name: "org A key with empty origin_chat_id still stays within org A",
				egress: func(_ *StreamClient) *pb.BroadcastEgress {
					ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-a", KeyVersion: 1}
					sealed, err := envelope.Seal(&pb.BroadcastEgress{
						BroadcastId: "b-org-a-empty-origin",
						Message:     secret,
						Selector:    &pb.BroadcastSelector{Clauses: []*pb.BroadcastSelectorClause{{AgentNames: []string{"claude"}}}},
						ExpiresAt:   timestamppb.New(time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)),
					}, ref, broadcastIdentityFields, cloudBodySealer{key: sealKeyA})
					if err != nil {
						t.Fatal(err)
					}
					return sealed
				},
				allowed: map[string]bool{"a": true},
			},
			{
				name: "personal chat broadcast reaches only personal repos",
				egress: func(origin *StreamClient) *pb.BroadcastEgress {
					return sealBroadcast(t, origin, &pb.BroadcastEgress{
						BroadcastId:  "b-personal-chat",
						OriginChatId: "cp",
						Message:      secret,
						Selector:     &pb.BroadcastSelector{Clauses: []*pb.BroadcastSelectorClause{{AgentNames: []string{"claude"}}}},
						ExpiresAt:    timestamppb.New(time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)),
					})
				},
				allowed: map[string]bool{"p": true},
			},
			{
				name: "operator-issued user-key broadcast reaches all cloud-allowed repos",
				egress: func(origin *StreamClient) *pb.BroadcastEgress {
					return sealBroadcast(t, origin, &pb.BroadcastEgress{
						BroadcastId:  "b-operator",
						OriginChatId: "",
						Message:      secret,
						Selector:     &pb.BroadcastSelector{Clauses: []*pb.BroadcastSelectorClause{{AgentNames: []string{"claude"}}}},
						ExpiresAt:    timestamppb.New(time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)),
					})
				},
				allowed: map[string]bool{"a": true, "b": true, "p": true, "u": true},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				origin, _ := newMultiOrgReceiver()
				receiver, handler := newMultiOrgReceiver()
				result := dispatchResult(t, receiver, relayedCommand(tc.egress(origin), "daemon-origin"))
				if !result.GetOk() || handler.broadcastCmd.GetMessage() != secret {
					t.Fatalf("result=%v cmd=%v", result, handler.broadcastCmd)
				}
				for _, repo := range allRepos {
					got := domain.CloudRepoAllowed(handler.broadcastCtx, repo)
					want := tc.allowed[repo]
					if got != want {
						t.Fatalf("repo %q allowed = %v, want %v", repo, got, want)
					}
				}
			})
		}
	})

	origin, _, _ := sealingClient()
	validSealed := sealBroadcast(t, origin, &pb.BroadcastEgress{
		BroadcastId:    "bcast-99",
		OriginDaemonId: "daemon-origin",
		OriginChatId:   "ca",
		Message:        secret,
		Selector:       &pb.BroadcastSelector{Clauses: []*pb.BroadcastSelectorClause{{RepoIds: []string{"a"}}}},
		ExpiresAt:      timestamppb.New(time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)),
	})

	refusalCases := map[string]struct {
		setup func(receiver *StreamClient)
		cmd   func() *pb.OrchestratorCommand
	}{
		"receiver lacks org key": {
			setup: func(receiver *StreamClient) {
				receiver.contentKeys = commandKeys{
					orgs:  map[string]string{"https://github.com/acme/b": "org-b"},
					keys:  map[string][]byte{"org-b": sealKeyB},
					opens: &atomic.Int32{},
				}
			},
			cmd: func() *pb.OrchestratorCommand { return relayedCommand(validSealed, "daemon-origin") },
		},
		"receiver has nil contentKeys": {
			setup: func(receiver *StreamClient) { receiver.contentKeys = nil },
			cmd:   func() *pb.OrchestratorCommand { return relayedCommand(validSealed, "daemon-origin") },
		},
		"tampered broadcast_id": {
			cmd: func() *pb.OrchestratorCommand {
				c := relayedCommand(validSealed, "daemon-origin")
				c.GetBroadcast().BroadcastId = "bcast-tampered"
				return c
			},
		},
		"tampered origin_chat_id": {
			cmd: func() *pb.OrchestratorCommand {
				c := relayedCommand(validSealed, "daemon-origin")
				c.GetBroadcast().OriginChatId = "ca-tampered"
				return c
			},
		},
		"tampered selector": {
			cmd: func() *pb.OrchestratorCommand {
				c := relayedCommand(validSealed, "daemon-origin")
				c.GetBroadcast().Selector = &pb.BroadcastSelector{Clauses: []*pb.BroadcastSelectorClause{{AgentNames: []string{"claude"}}}}
				return c
			},
		},
		"tampered expires_at": {
			cmd: func() *pb.OrchestratorCommand {
				c := relayedCommand(validSealed, "daemon-origin")
				c.GetBroadcast().ExpiresAt = timestamppb.New(time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC))
				return c
			},
		},
		"sealed as another message type": {
			cmd: func() *pb.OrchestratorCommand {
				wrongBody := sealRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "ca", Message: secret}, "org-a", sealKeyA, []string{"agent_session_id"})
				return &pb.OrchestratorCommand{
					CommandId: "cmd-wrong-type",
					Cmd: &pb.OrchestratorCommand_Broadcast{
						Broadcast: &pb.BroadcastCommand{BroadcastId: "bcast-99", OriginChatId: "ca", SealedBody: wrongBody},
					},
				}
			},
		},
		"invalid key ref scope unspecified": {
			cmd: func() *pb.OrchestratorCommand {
				c := relayedCommand(validSealed, "daemon-origin")
				c.GetBroadcast().GetSealedBody().KeyRef.ScopeKind = pb.ContentKeyScope_CONTENT_KEY_SCOPE_UNSPECIFIED
				return c
			},
		},
		"invalid key ref empty scope id": {
			cmd: func() *pb.OrchestratorCommand {
				c := relayedCommand(validSealed, "daemon-origin")
				c.GetBroadcast().GetSealedBody().KeyRef.ScopeId = ""
				return c
			},
		},
		"invalid key ref zero version": {
			cmd: func() *pb.OrchestratorCommand {
				c := relayedCommand(validSealed, "daemon-origin")
				c.GetBroadcast().GetSealedBody().KeyRef.KeyVersion = 0
				return c
			},
		},
	}

	for name, tc := range refusalCases {
		t.Run("refuses "+name, func(t *testing.T) {
			receiver, handler, _ := sealingClient()
			if tc.setup != nil {
				tc.setup(receiver)
			}
			result := dispatchResult(t, receiver, tc.cmd())
			if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
				t.Fatalf("result = %v, want FAILED_PRECONDITION", result)
			}
			if result.GetError() != sealedCommandRefusal || strings.Contains(result.String(), secret) {
				t.Fatalf("refusal changed text or leaked content: %v", result)
			}
			if handler.broadcastCmd != nil {
				t.Fatal("refused broadcast reached DeliverBroadcast")
			}
		})
	}

	t.Run("cloud-control refusal happens before key lookup", func(t *testing.T) {
		receiver, handler, keys := sealingClient()
		now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
		pub, priv := viewerCommandTestKeyPair(0x61)
		receiver.viewerCommands = NewViewerCommandVerifier(
			&viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{"viewer": {ViewerDeviceID: "viewer", SigningPublicKey: pub}}},
			newViewerCommandNonceStub(),
			"daemon",
			clocktest.New(now),
		)
		relayed := relayedCommand(validSealed, "daemon-origin")
		signed := proto.CloneOf(relayed)
		signed.CommandId = ""
		cmd := signTestViewerCommand(t, priv, "daemon", "viewer", bytes.Repeat([]byte{9}, streamseal.ViewerCommandNonceSize), now, signed, relayed)
		cmd.ViewerSignature.Signature = []byte("bad-signature")

		result := dispatchResult(t, receiver, cmd)
		if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
			t.Fatalf("result = %v, want CLOUD_CONTROL_DISABLED", result)
		}
		if n := keys.opens.Load(); n != 0 {
			t.Fatalf("cloud-control-refused broadcast read a content key %d time(s)", n)
		}
		if handler.broadcastCmd != nil {
			t.Fatal("cloud-control-refused broadcast reached DeliverBroadcast")
		}

		receiver2, handler2, keys2 := sealingClient()
		receiver2.targetObjects = nil
		receiver2.cloudControl = fixedCloudControl(config.CloudControlReadOnly)
		result2 := dispatchResult(t, receiver2, relayedCommand(validSealed, "daemon-origin"))
		if result2.GetOk() || result2.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
			t.Fatalf("result2 = %v, want CLOUD_CONTROL_DISABLED", result2)
		}
		if n := keys2.opens.Load(); n != 0 {
			t.Fatalf("read-only-refused broadcast read a content key %d time(s)", n)
		}
		if handler2.broadcastCmd != nil {
			t.Fatal("read-only-refused broadcast reached DeliverBroadcast")
		}
	})
}

func TestAgentChatResultsAreSealed(t *testing.T) {
	createdAt := timestamppb.New(time.Unix(1_700_000_000, 0))
	chat := func(sessionID string) *pb.AgentChat {
		return &pb.AgentChat{
			Id: "row-1", SessionId: sessionID, AgentSessionId: "ca", AgentName: "claude", CreatedAt: createdAt,
			Title: "title secret", StartError: "start secret", ReclaimReason: "reclaim secret",
		}
	}
	assertHeaderOnly := func(t *testing.T, got *pb.AgentChat, sessionID string) {
		t.Helper()
		if got.GetTitle() != "" || got.GetStartError() != "" || got.GetReclaimReason() != "" {
			t.Fatalf("chat body left bossd in plaintext: %v", got)
		}
		if got.GetId() != "row-1" || got.GetSessionId() != sessionID || got.GetAgentSessionId() != "ca" || got.GetAgentName() != "claude" || !proto.Equal(got.GetCreatedAt(), createdAt) {
			t.Fatalf("chat header changed: %v", got)
		}
	}

	t.Run("list_chats seals under the session's organization key", func(t *testing.T) {
		c, handler, _ := sealingClient()
		handler.listChatsResult = &pb.ListChatsResponse{Chats: []*pb.AgentChat{chat("sa")}}
		result := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "chats", Cmd: &pb.OrchestratorCommand_ListChats{ListChats: &pb.ListChatsCommand{SessionId: "sa"}}})
		if !result.GetOk() || len(result.GetListChats().GetChats()) != 1 {
			t.Fatalf("list_chats result = %v", result)
		}
		got := result.GetListChats().GetChats()[0]
		assertHeaderOnly(t, got, "sa")
		body := got.GetSealedBody()
		if body.GetSealedType() != "bossanova.v1.AgentChat" || body.GetKeyRef().GetScopeId() != "org-a" {
			t.Fatalf("sealed_body = %v, want org-a bossanova.v1.AgentChat", body)
		}
		opened := openResult(t, got, agentChatIdentityFields)
		if opened.GetTitle() != "title secret" || opened.GetStartError() != "start secret" || opened.GetReclaimReason() != "reclaim secret" {
			t.Fatalf("opened chat = %v", opened)
		}
		moved := proto.CloneOf(got)
		moved.AgentSessionId = "ca2"
		if _, err := envelope.Open(moved, agentChatIdentityFields, cloudBodySealer{key: sealKeyA}); err == nil {
			t.Fatal("sealed chat opened under another agent session")
		}
	})

	for _, required := range []bool{false, true} {
		t.Run(fmt.Sprintf("no content scope leaves the header only (encryption required %v)", required), func(t *testing.T) {
			c, _, _ := sealingClient()
			if required {
				c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlReadOnly, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}})
			}
			got := chat("unmapped")
			c.newCloudRedactor().redactForCloud(t.Context(), got)
			assertHeaderOnly(t, got, "unmapped")
			if got.GetSealedBody() != nil {
				t.Fatalf("unscoped chat carries a sealed body: %v", got)
			}
		})
	}
}
