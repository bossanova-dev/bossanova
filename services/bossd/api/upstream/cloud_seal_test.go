package upstream

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/contentkeys"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type egressKeys struct {
	key          []byte
	userID       string
	held, closed bool
}

func (k egressKeys) SessionScope(org, origin string) (contentkeys.SessionScope, bool) {
	if org == "" && origin != "https://github.com/acme/repo" {
		return contentkeys.SessionScope{}, false
	}
	if org == "" {
		org = "org"
	}
	return contentkeys.SessionScope{OrganizationID: org, OwnerUserID: "owner", Scope: contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: org}}, true
}
func (k egressKeys) PersonalScope() (contentkeys.SessionScope, bool) {
	scope, ok := k.UserScope()
	return contentkeys.SessionScope{OrganizationID: "personal", OwnerUserID: k.userID, Scope: scope}, ok
}
func (k egressKeys) UserScope() (contentkeys.Scope, bool) {
	if k.userID == "" {
		return contentkeys.Scope{}, false
	}
	return contentkeys.Scope{Kind: contentkey.ScopeUser, ID: k.userID}, true
}
func (k egressKeys) SealingKey(s contentkeys.Scope) ([]byte, contentkey.KeyRef, bool) {
	return k.key, contentkey.KeyRef{ScopeKind: s.Kind, ScopeID: s.ID, Version: 1}, !k.closed && len(k.key) > 0
}
func (k egressKeys) Key(ref contentkey.KeyRef) ([]byte, bool) {
	return k.key, len(k.key) > 0 && ref.Version == 1
}
func (k egressKeys) AllowsPlaintext(contentkeys.Scope) bool {
	return !k.held && !k.closed && len(k.key) == 0
}
func (k egressKeys) AllowsUnscopedPlaintext() bool { return false }
func (k egressKeys) Reopened() uint64              { return 0 }

type unownedRoster struct{}

func (unownedRoster) Snapshot(context.Context) (contentkeys.Snapshot, error) {
	return contentkeys.Snapshot{}, contentkeys.ErrUnowned
}

func sealedClient(keys egressKeys) *StreamClient {
	c := newTestClient(StreamStores{})
	c.contentKeys = keys
	c.cloudControl = switchOffPolicy(fixedCloudControl("full"))
	c.targetObjects = &targetFixture{objects: map[targetKey]CommandTargetObject{{"repo", "repo"}: {RepoID: "repo", OriginURL: "https://github.com/acme/repo"}, {"session", "session"}: {RepoID: "repo"}}}
	return c
}
func openEgress(t *testing.T, msg proto.Message, body *pb.SealedBody, fields []string, key []byte) {
	t.Helper()
	if body == nil {
		t.Fatal("body was not sealed")
	}
	aad, err := envelope.HeaderAAD(msg, fields)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := contentkey.Open(key, contentkey.Sealed{Ref: contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(body.KeyRef.ScopeKind), ScopeID: body.KeyRef.ScopeId, Version: body.KeyRef.KeyVersion}, Salt: body.Salt, Ciphertext: body.Ciphertext}, aad)
	if err != nil {
		t.Fatal(err)
	}
	if err := envelope.Merge(msg, plain); err != nil {
		t.Fatal(err)
	}
}
func TestSealsSessionBodyWithOrgKey(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	c := sealedClient(egressKeys{key: key, held: true})
	original := &pb.Session{Id: "session", RepoId: "repo", Title: "marker-title", Plan: "marker-plan"}
	c.stores.Sessions = &fakeSessionReader{sessions: []*pb.Session{original}}
	snap, err := c.buildSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := snap.Sessions[0]
	if got.Title != "" || got.Plan != "" {
		t.Fatal("plaintext body on wire")
	}
	openEgress(t, got, got.SealedBody, sessionIdentityFields, key)
	if got.Title != original.Title || got.Plan != original.Plan || original.SealedBody != nil {
		t.Fatal("body changed or local state mutated")
	}
	result := &pb.ProxyGetSessionResponse{Session: proto.CloneOf(original)}
	c.newCloudRedactor().redactForCloud(t.Context(), result)
	if result.Session.SealedBody == nil || result.Session.Title != "" {
		t.Fatal("nested session not sealed")
	}
	out := make(chan *pb.DaemonEvent, 1)
	c.forwardEvent(context.Background(), StreamEvent{Session: &SessionEvent{Session: original}}, out, nil)
	if (<-out).GetSession().GetSession().GetSealedBody() == nil {
		t.Fatal("delta not sealed")
	}
	snap, err = BuildCloudSnapshot(t.Context(), c.stores, c.cloudControl, c.targetObjects, c.contentKeys)
	if err != nil || snap.Sessions[0].SealedBody == nil {
		t.Fatalf("reconciliation not sealed: %v", err)
	}
}
func TestSealsSessionWithoutOriginUnderTheOwnersKey(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	c := sealedClient(egressKeys{key: key, userID: "user", held: true})
	c.targetObjects = &targetFixture{objects: map[targetKey]CommandTargetObject{{"repo", "local"}: {RepoID: "local"}}}
	redactor := c.newCloudRedactor()
	redactor.registerRepos([]string{"local", "gone"})

	got := &pb.Session{Id: "local-session", RepoId: "local", Title: "marker-title"}
	redactor.redactForCloud(t.Context(), got)
	if got.Title != "" || got.OrganizationId != "personal" {
		t.Fatalf("session left as %+v", got)
	}
	if ref := got.SealedBody.GetKeyRef(); ref.GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER || ref.GetScopeId() != "user" {
		t.Fatalf("sealed under %+v, want the owner's key", ref)
	}
	openEgress(t, got, got.SealedBody, sessionIdentityFields, key)
	if got.Title != "marker-title" {
		t.Fatalf("opened title %q", got.Title)
	}

	unknown := &pb.Session{Id: "gone-session", RepoId: "gone", Title: "marker-title"}
	redactor.redactForCloud(t.Context(), unknown)
	if unknown.Title != "" || unknown.SealedBody != nil {
		t.Fatalf("a repository that cannot be looked up was given a key: %+v", unknown)
	}
}
func TestSealsChatMetadataBody(t *testing.T) {
	key := bytes.Repeat([]byte{8}, 32)
	c := sealedClient(egressKeys{key: key, held: true})
	original := &pb.AgentChatMetadata{Id: "chat", SessionId: "session", Title: "title", LastMessagePreview: "preview"}
	got := c.newCloudRedactor().chat(t.Context(), original)
	if got.Title != "" || got.LastMessagePreview != "" {
		t.Fatal("plaintext chat body on wire")
	}
	openEgress(t, got, got.SealedBody, chatIdentityFields, key)
	if got.Title != original.Title || got.LastMessagePreview != original.LastMessagePreview || original.SealedBody != nil {
		t.Fatal("chat body changed")
	}
}
func TestSessionSealingLegacyAndFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name                string
		keys                egressKeys
		private             bool
		wantTitle, wantPlan string
	}{
		{name: "legacy", wantTitle: "title", wantPlan: "plan"},
		{name: "private legacy", private: true, wantTitle: "title"},
		{name: "rotation", keys: egressKeys{held: true, closed: true}},
		{name: "seal failure", keys: egressKeys{held: true, key: []byte{1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := sealedClient(tc.keys)
			if tc.private {
				c.cloudControl = switchOffPolicy(fixedCloudControl("private"))
			}
			got := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", Title: "title", Plan: "plan"})
			if got.Title != tc.wantTitle || got.Plan != tc.wantPlan || got.SealedBody != nil {
				t.Fatal("unexpected legacy/fail-closed body")
			}
		})
	}
	c := sealedClient(egressKeys{key: bytes.Repeat([]byte{2}, 32), held: true})
	c.cloudControl = switchOffPolicy(fixedCloudControl("private"))
	got := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", Title: "title", Plan: "private-plan"})
	openEgress(t, got, got.SealedBody, sessionIdentityFields, bytes.Repeat([]byte{2}, 32))
	if got.Plan != "" || got.Title != "title" {
		t.Fatal("private redaction did not precede seal")
	}
}

func TestSessionSealingUnknownKeyState(t *testing.T) {
	c := sealedClient(egressKeys{})
	manager := contentkeys.New(contentkeys.Config{})
	c.contentKeys = manager
	for _, stage := range []string{"startup", "failed sync", "reset"} {
		if stage == "failed sync" && manager.Sync(t.Context()) == nil {
			t.Fatal("missing dependencies unexpectedly synchronized")
		}
		if stage == "reset" {
			manager.Reset()
		}
		session := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", Title: "secret", Plan: "secret"})
		chat := c.newCloudRedactor().chat(t.Context(), &pb.AgentChatMetadata{Id: "chat", SessionId: "session", Title: "secret", LastMessagePreview: "secret"})
		if session.Title != "" || session.Plan != "" || chat.Title != "" || chat.LastMessagePreview != "" {
			t.Fatalf("%s sent plaintext", stage)
		}
	}
}

func TestSessionSealingKeepsPlaintextWhileUnowned(t *testing.T) {
	c := sealedClient(egressKeys{})
	manager := contentkeys.New(contentkeys.Config{Roster: unownedRoster{}, Remote: &ContentKeyRemote{}})
	c.contentKeys = manager
	if manager.Sync(t.Context()) == nil {
		t.Fatal("unowned device unexpectedly synchronized")
	}
	for _, org := range []string{"", "org"} {
		session := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", OrganizationId: org, Title: "title", Plan: "plan"})
		if session.Title != "title" || session.Plan != "plan" || session.SealedBody != nil {
			t.Fatalf("organization %q: keyless daemon dropped its session body", org)
		}
	}
	chat := c.newCloudRedactor().chat(t.Context(), &pb.AgentChatMetadata{Id: "chat", SessionId: "session", Title: "title", LastMessagePreview: "preview"})
	if chat.Title != "title" || chat.LastMessagePreview != "preview" || chat.SealedBody != nil {
		t.Fatal("keyless daemon dropped its chat body")
	}
	manager.Invalidate()
	if got := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", Title: "secret"}); got.Title != "" {
		t.Fatal("stale account check sent plaintext")
	}
}

func TestSessionSealingRepeatedRedaction(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	c := sealedClient(egressKeys{key: key, held: true})
	original := &pb.Session{Id: "session", RepoId: "repo", Title: "title", Plan: "plan"}
	c.stores.Sessions = &fakeSessionReader{sessions: []*pb.Session{original}}
	snapshot, err := c.buildSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan *pb.DaemonEvent, 2)
	c.forwardEvent(t.Context(), StreamEvent{Session: &SessionEvent{Session: original}}, out, nil)
	delta := <-out
	chat := &pb.AgentChatMetadata{Id: "chat", SessionId: "session", Title: "chat-title", LastMessagePreview: "preview"}
	for _, event := range []*pb.DaemonEvent{delta, {Event: &pb.DaemonEvent_Snapshot{Snapshot: snapshot}}} {
		c.newCloudRedactor().redactForCloud(t.Context(), event)
		var got *pb.Session
		if event.GetSnapshot() != nil {
			got = event.GetSnapshot().Sessions[0]
		} else {
			got = event.GetSession().Session
		}
		openEgress(t, got, got.SealedBody, sessionIdentityFields, key)
		if got.Title != "title" || got.Plan != "plan" {
			t.Fatal("second redaction lost session body")
		}
	}
	sealed := c.newCloudRedactor().chat(t.Context(), chat)
	prior := proto.CloneOf(sealed.SealedBody)
	sealed.Title = "stray plaintext"
	c.newCloudRedactor().redactForCloud(t.Context(), sealed)
	if sealed.Title != "" || !proto.Equal(prior, sealed.SealedBody) {
		t.Fatal("second chat redaction did not preserve envelope and clear plaintext")
	}
	openEgress(t, sealed, sealed.SealedBody, chatIdentityFields, key)
	if sealed.Title != chat.Title || sealed.LastMessagePreview != chat.LastMessagePreview {
		t.Fatal("second redaction lost chat body")
	}
}

func TestSessionSealingRepeatedPolicyChange(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	c := sealedClient(egressKeys{key: key, held: true})
	got := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", Title: "title", Plan: "private-plan"})
	c.cloudControl = fixedCloudControl("private")
	c.newCloudRedactor().redactForCloud(t.Context(), got)
	openEgress(t, got, got.SealedBody, sessionIdentityFields, key)
	if got.Plan != "" {
		t.Fatal("policy change retained sealed private plan")
	}
	sealed := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", Title: "secret"})
	c.contentKeys = egressKeys{held: true, closed: true}
	c.newCloudRedactor().redactForCloud(t.Context(), sealed)
	if sealed.SealedBody != nil || sealed.Title != "" {
		t.Fatal("rotation retained queued ciphertext")
	}
}

func TestChatSealingRepeatedPrivatePolicy(t *testing.T) {
	key := bytes.Repeat([]byte{6}, 32)
	for _, initialPrivate := range []bool{false, true} {
		c := sealedClient(egressKeys{key: key, held: true})
		if initialPrivate {
			c.cloudControl = fixedCloudControl("private")
		}
		got := c.newCloudRedactor().chat(t.Context(), &pb.AgentChatMetadata{Id: "chat", SessionId: "session", Title: "title", LastMessagePreview: "private-preview"})
		c.cloudControl = fixedCloudControl("private")
		c.newCloudRedactor().redactForCloud(t.Context(), got)
		openEgress(t, got, got.SealedBody, chatIdentityFields, key)
		if got.Title != "title" || got.LastMessagePreview != "" {
			t.Fatal("repeated private chat redaction lost title or retained preview")
		}
	}
}

func TestTranscriptSealedUnderSwitch_TerminalEncryption_AC295902(t *testing.T) {
	key := bytes.Repeat([]byte{0x33}, 32)
	newTranscript := func() *pb.GetChatTranscriptResponse {
		return &pb.GetChatTranscriptResponse{
			Exists:             true,
			Messages:           []*pb.ChatMessage{{Text: "secret message"}},
			FinalAssistantText: "secret final",
			Reason:             "secret reason",
		}
	}

	t.Run("key_held_seals_transcript", func(t *testing.T) {
		c := sealedClient(egressKeys{key: key, held: true})
		c.cloudControl = switchOnPolicy(fixedCloudControl("full"))
		tr := newTranscript()
		r := c.newCloudRedactor()
		r.scope = []string{"repo"}
		r.redactForCloud(t.Context(), tr)
		if !tr.GetExists() || len(tr.GetMessages()) != 0 || tr.GetFinalAssistantText() != "" || tr.GetReason() != "" || tr.GetSealedBody() == nil {
			t.Fatalf("transcript not sealed under switch: %v", tr)
		}
		openEgress(t, tr, tr.GetSealedBody(), transcriptIdentityFields, key)
		if tr.GetFinalAssistantText() != "secret final" || tr.GetReason() != "secret reason" || len(tr.GetMessages()) != 1 || tr.GetMessages()[0].GetText() != "secret message" {
			t.Fatalf("opened transcript mismatch: %v", tr)
		}
	})

	for _, tc := range []struct {
		name   string
		policy CloudControlPolicy
		keys   SessionContentKeys
		scope  []string
	}{
		{"no_key_manager", switchOnPolicy(fixedCloudControl("full")), nil, []string{"repo"}},
		{"unknown_scope", switchOnPolicy(fixedCloudControl("full")), egressKeys{key: key, held: true}, []string{"unknown-repo"}},
		{"empty_scope", switchOnPolicy(fixedCloudControl("full")), egressKeys{key: key, held: true}, nil},
		{"legacy_keyless_org", switchOnPolicy(fixedCloudControl("full")), egressKeys{}, []string{"repo"}},
		{"rotation_closed", switchOnPolicy(fixedCloudControl("full")), egressKeys{held: true, closed: true}, []string{"repo"}},
		{"private_with_key", switchOnPolicy(fixedCloudControl("private")), egressKeys{key: key, held: true}, []string{"repo"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := sealedClient(egressKeys{})
			c.cloudControl = tc.policy
			c.contentKeys = tc.keys
			tr := newTranscript()
			r := c.newCloudRedactor()
			r.scope = tc.scope
			r.redactForCloud(t.Context(), tr)
			if !tr.GetExists() || len(tr.GetMessages()) != 0 || tr.GetFinalAssistantText() != "" || tr.GetReason() != "" || tr.GetSealedBody() != nil {
				t.Fatalf("%s leaked or sealed transcript: %v", tc.name, tr)
			}
		})
	}
}

func TestResultErrorUnderSwitch_TerminalEncryption_AC295903(t *testing.T) {
	key := bytes.Repeat([]byte{0x44}, 32)
	const secretErr = "handler failed: /Users/dave/secret/path"

	t.Run("seals_command_errors_when_key_held", func(t *testing.T) {
		c := sealedClient(egressKeys{key: key, held: true})
		c.cloudControl = switchOnPolicy(fixedCloudControl("full"))
		res := &pb.CommandResult{
			CommandId: "cmd-1",
			Error:     secretErr,
			ErrorCode: pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION,
		}
		r := c.newCloudRedactor()
		r.scope = []string{"repo"}
		r.redactForCloud(t.Context(), res)
		if res.GetError() != "" || res.GetSealedError().GetSealedBody() == nil {
			t.Fatalf("error not sealed: %v", res)
		}
		if res.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
			t.Fatalf("error code changed: %v", res.GetErrorCode())
		}
		openEgress(t, res.GetSealedError(), res.GetSealedError().GetSealedBody(), commandErrorIdentityFields, key)
		if res.GetSealedError().GetError() != secretErr {
			t.Fatalf("opened error = %q, want %q", res.GetSealedError().GetError(), secretErr)
		}
	})

	t.Run("seals_user_scoped_command_error_when_key_held", func(t *testing.T) {
		c := sealedClient(egressKeys{key: key, userID: "user-1", held: true})
		c.cloudControl = switchOnPolicy(fixedCloudControl("full"))
		res := &pb.CommandResult{CommandId: "cmd-user", Error: secretErr}
		r := c.newCloudRedactor()
		r.sealedScope = contentkeys.Scope{Kind: contentkey.ScopeUser, ID: "user-1"}
		r.redactForCloud(t.Context(), res)
		if res.GetError() != "" || res.GetSealedError().GetSealedBody() == nil {
			t.Fatalf("user-scoped error not sealed: %v", res)
		}
		openEgress(t, res.GetSealedError(), res.GetSealedError().GetSealedBody(), commandErrorIdentityFields, key)
		if res.GetSealedError().GetError() != secretErr {
			t.Fatalf("opened error = %q, want %q", res.GetSealedError().GetError(), secretErr)
		}
	})

	t.Run("replaces_error_with_fixed_text_when_unsealable", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			hostname string
			keys     SessionContentKeys
			scope    []string
			want     string
		}{
			{"no_key_manager", "mac-mini", nil, []string{"repo"}, "the command failed on mac-mini; details stay on that computer"},
			{"unknown_scope", "mac-mini", egressKeys{key: key, held: true}, nil, "the command failed on mac-mini; details stay on that computer"},
			{"legacy_keyless", "mac-mini", egressKeys{}, []string{"repo"}, "the command failed on mac-mini; details stay on that computer"},
			{"rotation_closed", "mac-mini", egressKeys{held: true, closed: true}, []string{"repo"}, "the command failed on mac-mini; details stay on that computer"},
			{"empty_hostname", "", nil, []string{"repo"}, "the command failed on this computer; details stay on that computer"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c := sealedClient(egressKeys{})
				c.hostname = tc.hostname
				c.cloudControl = switchOnPolicy(fixedCloudControl("full"))
				c.contentKeys = tc.keys
				res := &pb.CommandResult{
					CommandId: "cmd-fail",
					Error:     secretErr,
					ErrorCode: pb.CommandResult_ERROR_CODE_NOT_FOUND,
				}
				r := c.newCloudRedactor()
				r.scope = tc.scope
				r.redactForCloud(t.Context(), res)
				if res.GetError() != tc.want || res.GetSealedError() != nil || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_NOT_FOUND {
					t.Fatalf("got (err=%q sealed=%v code=%v), want (%q, nil, NOT_FOUND)", res.GetError(), res.GetSealedError(), res.GetErrorCode(), tc.want)
				}
				if strings.Contains(res.String(), secretErr) {
					t.Fatalf("original error leaked: %v", res)
				}
			})
		}
	})

	t.Run("preserves_refusal_and_unimplemented_errors", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			code pb.CommandResult_ErrorCode
			text string
		}{
			{"cloud_control_disabled", pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED, "cloud control is read-only on mac-mini"},
			{"unimplemented", pb.CommandResult_ERROR_CODE_UNIMPLEMENTED, "boss on mac-mini is too old to do this from here"},
		} {
			for _, withKey := range []bool{false, true} {
				c := sealedClient(egressKeys{})
				c.cloudControl = switchOnPolicy(fixedCloudControl("full"))
				if withKey {
					c.contentKeys = egressKeys{key: key, held: true}
				} else {
					c.contentKeys = nil
				}
				res := &pb.CommandResult{CommandId: "cmd-refuse", Error: tc.text, ErrorCode: tc.code}
				r := c.newCloudRedactor()
				r.scope = []string{"repo"}
				r.redactForCloud(t.Context(), res)
				if res.GetError() != tc.text || res.GetErrorCode() != tc.code || res.GetSealedError() != nil {
					t.Fatalf("%s (withKey=%v): got %v, want preserved text and code", tc.name, withKey, res)
				}
			}
		}
	})

	t.Run("switch_off_keeps_unbound_error_plaintext", func(t *testing.T) {
		c := sealedClient(egressKeys{key: key, held: true})
		c.cloudControl = switchOffPolicy(fixedCloudControl("full"))
		res := &pb.CommandResult{CommandId: "cmd-plain", Error: secretErr}
		r := c.newCloudRedactor()
		r.redactForCloud(t.Context(), res)
		if res.GetError() != secretErr || res.GetSealedError() != nil {
			t.Fatalf("switch-off altered unbound command error: %v", res)
		}
	})
}

func TestRepairDoctorIsSealed(t *testing.T) {
	const (
		secretDetail   = "repair runner stderr: /Users/dave/private/project failed"
		secretPath     = "/Users/dave/.bossanova/agent-logs/repair-2026-12-13.log"
		secretHeadLine = "[runner] spawning claude --prompt secret-token"
	)
	modifiedAt := time.Date(2026, 12, 13, 18, 30, 0, 0, time.UTC)

	newReport := func() *pb.RepairDoctorResponse {
		return &pb.RepairDoctorResponse{
			Checks: []*pb.RepairDoctorCheck{{
				Name:   "agent_logs",
				Ok:     true,
				Detail: secretDetail,
			}},
			RecentLogs: []*pb.RepairLogSnapshot{{
				Path:       secretPath,
				SizeBytes:  4096,
				ModifiedAt: timestamppb.New(modifiedAt),
				HeadLine:   secretHeadLine,
				Hostname:   "mac-mini",
			}},
		}
	}

	dispatchDoctor := func(t *testing.T, c *StreamClient) *pb.CommandResult {
		t.Helper()
		res := dispatchResult(t, c, &pb.OrchestratorCommand{
			CommandId: "cmd-repair-doctor",
			Cmd:       &pb.OrchestratorCommand_RepairDoctor{RepairDoctor: &pb.RepairDoctorCommand{}},
		})
		if !res.GetOk() {
			t.Fatalf("repair_doctor command failed: %v", res)
		}
		return res
	}

	for _, tc := range []struct {
		name   string
		policy CloudControlPolicy
	}{
		{
			name:   "encryption_required_seals_under_user_key",
			policy: switchOnPolicy(targetPolicy{machine: config.CloudControlReadOnly, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}}),
		},
		{
			name:   "switch_off_with_ready_user_key_seals",
			policy: switchOffPolicy(targetPolicy{machine: config.CloudControlReadOnly, repos: map[string]config.CloudControlMode{"a": config.CloudControlFull}}),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, handler, _ := sealingClient()
			c.cloudControl = tc.policy
			c.deviceRoster = stubEnrolledRoster{hasOther: true}
			handler.repairDoctorResult = newReport()

			res := dispatchDoctor(t, c)
			raw, err := proto.Marshal(res)
			if err != nil {
				t.Fatalf("marshal result: %v", err)
			}
			for _, secret := range []string{secretDetail, secretPath, secretHeadLine} {
				if bytes.Contains(raw, []byte(secret)) {
					t.Fatalf("serialized egress bytes leaked plaintext %q", secret)
				}
			}

			got := res.GetRepairDoctor()
			if len(got.GetChecks()) != 1 || len(got.GetRecentLogs()) != 1 {
				t.Fatalf("unexpected counts: checks=%d logs=%d", len(got.GetChecks()), len(got.GetRecentLogs()))
			}

			check := got.GetChecks()[0]
			if check.GetName() != "agent_logs" || !check.GetOk() {
				t.Fatalf("check headers altered: %v", check)
			}
			if check.GetDetail() != "" {
				t.Fatalf("check detail left bossd in plaintext: %q", check.GetDetail())
			}
			checkBody := check.GetSealedBody()
			if checkBody == nil || checkBody.GetSealedType() != "bossanova.v1.RepairDoctorCheck" ||
				checkBody.GetKeyRef().GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER ||
				checkBody.GetKeyRef().GetScopeId() != "user-1" || checkBody.GetKeyRef().GetKeyVersion() != 1 {
				t.Fatalf("check sealed_body = %v, want user-1 v1 RepairDoctorCheck", checkBody)
			}
			checkPrefixed := proto.CloneOf(check)
			checkPrefixed.Name = "[mac-mini] " + checkPrefixed.Name
			openedCheck, err := envelope.Open(checkPrefixed, nil, cloudBodySealer{key: sealKeyUser})
			if err != nil {
				t.Fatalf("open RepairDoctorCheck: %v", err)
			}
			if openedCheck.GetDetail() != secretDetail || openedCheck.GetName() != "[mac-mini] agent_logs" || !openedCheck.GetOk() {
				t.Fatalf("opened check = %v, want detail=%q", openedCheck, secretDetail)
			}

			logEntry := got.GetRecentLogs()[0]
			if logEntry.GetSizeBytes() != 4096 || !logEntry.GetModifiedAt().AsTime().Equal(modifiedAt) || logEntry.GetHostname() != "mac-mini" {
				t.Fatalf("log headers altered: %v", logEntry)
			}
			if logEntry.GetPath() != "" || logEntry.GetHeadLine() != "" {
				t.Fatalf("log body left bossd in plaintext: path=%q head_line=%q", logEntry.GetPath(), logEntry.GetHeadLine())
			}
			logBody := logEntry.GetSealedBody()
			if logBody == nil || logBody.GetSealedType() != "bossanova.v1.RepairLogSnapshot" ||
				logBody.GetKeyRef().GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER ||
				logBody.GetKeyRef().GetScopeId() != "user-1" || logBody.GetKeyRef().GetKeyVersion() != 1 {
				t.Fatalf("log sealed_body = %v, want user-1 v1 RepairLogSnapshot", logBody)
			}
			logRelabeled := proto.CloneOf(logEntry)
			logRelabeled.Hostname = "studio"
			openedLog, err := envelope.Open(logRelabeled, nil, cloudBodySealer{key: sealKeyUser})
			if err != nil {
				t.Fatalf("open RepairLogSnapshot: %v", err)
			}
			if openedLog.GetPath() != secretPath || openedLog.GetHeadLine() != secretHeadLine ||
				openedLog.GetSizeBytes() != 4096 || !openedLog.GetModifiedAt().AsTime().Equal(modifiedAt) || openedLog.GetHostname() != "studio" {
				t.Fatalf("opened log = %v, want path=%q head_line=%q", openedLog, secretPath, secretHeadLine)
			}
		})
	}

	t.Run("encryption_required_fails_closed_without_ready_user_key", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			keys SessionContentKeys
		}{
			{name: "no_key_manager", keys: nil},
			{name: "missing_user_scope", keys: egressKeys{key: sealKeyUser, held: true}},
			{name: "missing_user_key", keys: egressKeys{userID: "user-1"}},
			{name: "rotation_closed", keys: egressKeys{userID: "user-1", key: sealKeyUser, held: true, closed: true}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c, handler, _ := sealingClient()
				c.cloudControl = switchOnPolicy(targetPolicy{machine: config.CloudControlReadOnly})
				c.deviceRoster = stubEnrolledRoster{hasOther: true}
				c.contentKeys = tc.keys
				handler.repairDoctorResult = newReport()

				got := dispatchDoctor(t, c).GetRepairDoctor()
				check := got.GetChecks()[0]
				if check.GetName() != "agent_logs" || !check.GetOk() || check.GetDetail() != "" || check.GetSealedBody() != nil {
					t.Fatalf("%s check = %v, want header-only without sealed_body", tc.name, check)
				}
				logEntry := got.GetRecentLogs()[0]
				if logEntry.GetSizeBytes() != 4096 || !logEntry.GetModifiedAt().AsTime().Equal(modifiedAt) || logEntry.GetHostname() != "mac-mini" ||
					logEntry.GetPath() != "" || logEntry.GetHeadLine() != "" || logEntry.GetSealedBody() != nil {
					t.Fatalf("%s log = %v, want header-only without sealed_body", tc.name, logEntry)
				}
			})
		}
	})

	t.Run("plaintext_allowed_passes_through_untouched", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			keys SessionContentKeys
		}{
			{name: "legacy_allows_plaintext", keys: egressKeys{userID: "user-1"}},
			{name: "no_key_manager", keys: nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c, handler, _ := sealingClient()
				c.cloudControl = switchOffPolicy(targetPolicy{machine: config.CloudControlReadOnly})
				c.contentKeys = tc.keys
				handler.repairDoctorResult = newReport()

				got := dispatchDoctor(t, c).GetRepairDoctor()
				check := got.GetChecks()[0]
				if check.GetName() != "agent_logs" || !check.GetOk() || check.GetDetail() != secretDetail || check.GetSealedBody() != nil {
					t.Fatalf("%s check = %v, want plaintext untouched", tc.name, check)
				}
				logEntry := got.GetRecentLogs()[0]
				if logEntry.GetPath() != secretPath || logEntry.GetHeadLine() != secretHeadLine ||
					logEntry.GetSizeBytes() != 4096 || !logEntry.GetModifiedAt().AsTime().Equal(modifiedAt) ||
					logEntry.GetHostname() != "mac-mini" || logEntry.GetSealedBody() != nil {
					t.Fatalf("%s log = %v, want plaintext untouched", tc.name, logEntry)
				}
			})
		}
	})
}
