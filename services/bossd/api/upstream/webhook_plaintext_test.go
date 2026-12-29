package upstream

import (
	"bytes"
	"context"
	"io"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/rs/zerolog"
)

type multiOrgContentKeys struct {
	originToOrg map[string]string
	keys        map[string][]byte
}

func (k multiOrgContentKeys) SessionScope(org, origin string) (contentkeys.SessionScope, bool) {
	if org == "" {
		org = k.originToOrg[origin]
	}
	if org == "" {
		return contentkeys.SessionScope{}, false
	}
	return contentkeys.SessionScope{
		OrganizationID: org,
		OwnerUserID:    "owner",
		Scope:          contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: org},
	}, true
}

func (k multiOrgContentKeys) PersonalScope() (contentkeys.SessionScope, bool) {
	return contentkeys.SessionScope{}, false
}

func (k multiOrgContentKeys) UserScope() (contentkeys.Scope, bool) {
	return contentkeys.Scope{}, false
}

func (k multiOrgContentKeys) SealingKey(s contentkeys.Scope) ([]byte, contentkey.KeyRef, bool) {
	key, ok := k.keys[s.ID]
	return key, contentkey.KeyRef{ScopeKind: s.Kind, ScopeID: s.ID, Version: 1}, ok
}

func (k multiOrgContentKeys) Key(ref contentkey.KeyRef) ([]byte, bool) {
	key, ok := k.keys[ref.ScopeID]
	return key, ok && ref.Version == 1
}

func (k multiOrgContentKeys) AllowsPlaintext(contentkeys.Scope) bool { return false }
func (k multiOrgContentKeys) AllowsUnscopedPlaintext() bool          { return false }
func (k multiOrgContentKeys) Reopened() uint64                       { return 0 }

type webhookPlaintextStream struct {
	sent chan *pb.DaemonEvent
	recv chan *pb.OrchestratorCommand
}

func newWebhookPlaintextStream() *webhookPlaintextStream {
	return &webhookPlaintextStream{
		sent: make(chan *pb.DaemonEvent, 32),
		recv: make(chan *pb.OrchestratorCommand, 16),
	}
}

func (s *webhookPlaintextStream) Send(ev *pb.DaemonEvent) error {
	s.sent <- ev
	return nil
}

func (s *webhookPlaintextStream) Receive() (*pb.OrchestratorCommand, error) {
	cmd, ok := <-s.recv
	if !ok {
		return nil, io.EOF
	}
	return cmd, nil
}

func (s *webhookPlaintextStream) CloseRequest() error { return nil }

type webhookPlaintextOpener struct {
	streams []*webhookPlaintextStream
	idx     int
}

func (o *webhookPlaintextOpener) DaemonStream(context.Context) bidirectionalStream {
	s := o.streams[o.idx]
	o.idx++
	return s
}

type webhookPlaintextEventSource struct {
	events     chan StreamEvent
	subscribed chan struct{}
}

func (s *webhookPlaintextEventSource) Subscribe(ctx context.Context) <-chan StreamEvent {
	out := make(chan StreamEvent, 16)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-s.events:
				select {
				case out <- ev:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	s.subscribed <- struct{}{}
	return out
}

func newWebhookPlaintextClient(keyFull, keyMeta []byte, opener streamOpener, events EventSource) *StreamClient {
	return NewStreamClient(StreamClientConfig{
		CloudControl: fixedCloudControl("full"),
		ContentKeys: multiOrgContentKeys{
			originToOrg: map[string]string{
				"https://github.com/acme/full": "org-full",
				"https://github.com/acme/meta": "org-meta",
			},
			keys: map[string][]byte{
				"org-full": keyFull,
				"org-meta": keyMeta,
			},
		},
		TargetObjects: &targetFixture{
			objects: map[targetKey]CommandTargetObject{
				{"repo", "repo-full"}:    {RepoID: "repo-full", OriginURL: "https://github.com/acme/full"},
				{"repo", "repo-meta"}:    {RepoID: "repo-meta", OriginURL: "https://github.com/acme/meta"},
				{"repo", "repo-unknown"}: {RepoID: "repo-unknown", OriginURL: "https://github.com/acme/unknown"},
			},
		},
		Opener: opener,
		Events: events,
		Logger: zerolog.Nop(),
	})
}

func syncFullOrgsCmd(cmdID string, orgIDs ...string) *pb.OrchestratorCommand {
	return &pb.OrchestratorCommand{
		CommandId: cmdID,
		Cmd: &pb.OrchestratorCommand_SyncSessionWebhookFullOrgs{
			SyncSessionWebhookFullOrgs: &pb.SyncSessionWebhookFullOrgsCommand{
				OrganizationIds: orgIDs,
			},
		},
	}
}

func TestWebhookPlaintextOnlyForFullOrgs(t *testing.T) {
	t.Parallel()

	keyFull := bytes.Repeat([]byte{0x11}, 32)
	keyMeta := bytes.Repeat([]byte{0x22}, 32)

	t.Run("attaches_only_for_named_full_orgs_and_keeps_session_sealed", func(t *testing.T) {
		ctx := t.Context()
		client := newWebhookPlaintextClient(keyFull, keyMeta, nil, nil)
		out := make(chan *pb.DaemonEvent, 8)

		fullSess := &pb.Session{
			Id:         "sess-full",
			RepoId:     "repo-full",
			Title:      "Fix OAuth token leak",
			BranchName: "fix/oauth-leak",
			Plan:       "secret-plan",
		}
		metaSess := &pb.Session{
			Id:         "sess-meta",
			RepoId:     "repo-meta",
			Title:      "Refactor billing",
			BranchName: "refactor/billing",
		}
		unknownSess := &pb.Session{
			Id:         "sess-unknown",
			RepoId:     "repo-unknown",
			Title:      "Unknown org session",
			BranchName: "unknown/branch",
		}

		client.forwardEvent(ctx, StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_CREATED, Session: fullSess}}, out, nil)
		if got := (<-out).GetSession(); got.GetWebhookPlaintext() != nil {
			t.Fatalf("before sync: org-full webhook_plaintext = %+v, want nil", got.GetWebhookPlaintext())
		}

		fullModeClient := NewStreamClient(StreamClientConfig{
			CloudControl: fixedCloudControl("full"),
			Logger:       zerolog.Nop(),
		})
		if res := fullModeClient.dispatchCommand(ctx, syncFullOrgsCmd("sync-full", "org-full"), make(chan *pb.DaemonEvent, 4)).GetResult(); res == nil || !res.GetOk() || res.GetCommandId() != "sync-full" {
			t.Fatalf("mode=full dispatch SyncSessionWebhookFullOrgs = %+v, want Ok=true", res)
		}
		for _, mode := range []string{"read-only", "private"} {
			modeClient := NewStreamClient(StreamClientConfig{
				CloudControl: fixedCloudControl(mode),
				Logger:       zerolog.Nop(),
			})
			res := modeClient.dispatchCommand(ctx, syncFullOrgsCmd("sync-"+mode, "org-full"), make(chan *pb.DaemonEvent, 4)).GetResult()
			if res == nil || res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
				t.Fatalf("mode=%s dispatch unsigned SyncSessionWebhookFullOrgs = %+v, want CLOUD_CONTROL_DISABLED", mode, res)
			}
			if modeClient.webhookFullOrgs.has("org-full") {
				t.Fatalf("mode=%s recorded org-full despite refusal", mode)
			}
		}

		res := client.dispatchCommand(ctx, syncFullOrgsCmd("sync-1", "org-full"), out).GetResult()
		if res == nil || !res.GetOk() {
			t.Fatalf("dispatch SyncSessionWebhookFullOrgs = %+v, want Ok=true", res)
		}

		for _, kind := range []pb.SessionDelta_Kind{pb.SessionDelta_KIND_CREATED, pb.SessionDelta_KIND_UPDATED} {
			client.forwardEvent(ctx, StreamEvent{Session: &SessionEvent{Kind: kind, Session: fullSess}}, out, nil)
			delta := (<-out).GetSession()
			wp := delta.GetWebhookPlaintext()
			if wp == nil || wp.GetTitle() != fullSess.Title || wp.GetBranchName() != fullSess.BranchName {
				t.Fatalf("kind=%v org-full webhook_plaintext = %+v, want title=%q branch=%q", kind, wp, fullSess.Title, fullSess.BranchName)
			}
			wireSess := delta.GetSession()
			if wireSess.GetTitle() != "" || wireSess.GetBranchName() != "" || wireSess.GetPlan() != "" {
				t.Fatalf("kind=%v wire session leaked plaintext: title=%q branch=%q plan=%q", kind, wireSess.GetTitle(), wireSess.GetBranchName(), wireSess.GetPlan())
			}
			if wireSess.GetSealedBody() == nil {
				t.Fatalf("kind=%v wire session was not sealed", kind)
			}
			openEgress(t, wireSess, wireSess.GetSealedBody(), sessionIdentityFields, keyFull)
			if wireSess.GetTitle() != fullSess.Title || wireSess.GetBranchName() != fullSess.BranchName || wireSess.GetPlan() != fullSess.Plan {
				t.Fatalf("kind=%v opened session mismatch: got (%q, %q, %q)", kind, wireSess.GetTitle(), wireSess.GetBranchName(), wireSess.GetPlan())
			}
			if fullSess.SealedBody != nil {
				t.Fatal("forwardEvent mutated caller session")
			}
		}

		client.forwardEvent(ctx, StreamEvent{Session: &SessionEvent{
			Kind:    pb.SessionDelta_KIND_UPDATED,
			Session: &pb.Session{Id: "sess-empty", RepoId: "repo-full"},
		}}, out, nil)
		if got := (<-out).GetSession(); got.GetWebhookPlaintext() != nil {
			t.Fatalf("empty title/branch webhook_plaintext = %+v, want nil", got.GetWebhookPlaintext())
		}

		client.forwardEvent(ctx, StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_UPDATED, Session: metaSess}}, out, nil)
		metaDelta := (<-out).GetSession()
		if metaDelta.GetWebhookPlaintext() != nil {
			t.Fatalf("org-meta webhook_plaintext = %+v, want nil", metaDelta.GetWebhookPlaintext())
		}
		if metaDelta.GetSession().GetSealedBody() == nil {
			t.Fatal("org-meta session was not sealed")
		}

		client.forwardEvent(ctx, StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_UPDATED, Session: unknownSess}}, out, nil)
		if got := (<-out).GetSession(); got.GetWebhookPlaintext() != nil {
			t.Fatalf("unknown org webhook_plaintext = %+v, want nil", got.GetWebhookPlaintext())
		}

		client.forwardEvent(ctx, StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_DELETED, Session: fullSess}}, out, nil)
		if got := (<-out).GetSession(); got.GetWebhookPlaintext() != nil {
			t.Fatalf("KIND_DELETED webhook_plaintext = %+v, want nil", got.GetWebhookPlaintext())
		}

		client.forwardEvent(ctx, StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_UPDATED, Session: fullSess}}, out, nil)
		queuedBeforeRevoke := <-out
		if queuedBeforeRevoke.GetSession().GetWebhookPlaintext() == nil {
			t.Fatal("pre-revoke delta missing webhook_plaintext")
		}

		res = client.dispatchCommand(ctx, syncFullOrgsCmd("sync-clear"), out).GetResult()
		if res == nil || !res.GetOk() {
			t.Fatalf("dispatch empty SyncSessionWebhookFullOrgs = %+v, want Ok=true", res)
		}
		client.forwardEvent(ctx, StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_UPDATED, Session: fullSess}}, out, nil)
		if got := (<-out).GetSession(); got.GetWebhookPlaintext() != nil {
			t.Fatalf("after clear: org-full webhook_plaintext = %+v, want nil", got.GetWebhookPlaintext())
		}
		client.newCloudRedactor().redactForCloud(ctx, queuedBeforeRevoke)
		if got := queuedBeforeRevoke.GetSession().GetWebhookPlaintext(); got != nil {
			t.Fatalf("queued delta retained webhook_plaintext after revocation: %+v", got)
		}
	})

	t.Run("direct_organization_id_without_content_keys", func(t *testing.T) {
		ctx := t.Context()
		client := NewStreamClient(StreamClientConfig{
			CloudControl: fixedCloudControl("full"),
			Logger:       zerolog.Nop(),
		})
		out := make(chan *pb.DaemonEvent, 4)
		res := client.dispatchCommand(ctx, syncFullOrgsCmd("sync-direct", "org-full"), out).GetResult()
		if res == nil || !res.GetOk() {
			t.Fatalf("dispatch SyncSessionWebhookFullOrgs = %+v, want Ok=true", res)
		}

		client.forwardEvent(ctx, StreamEvent{Session: &SessionEvent{
			Kind:    pb.SessionDelta_KIND_UPDATED,
			Session: &pb.Session{Id: "s1", RepoId: "repo-full", OrganizationId: "org-full", Title: "Direct title", BranchName: "direct-branch"},
		}}, out, nil)
		gotFull := (<-out).GetSession()
		if wp := gotFull.GetWebhookPlaintext(); wp == nil || wp.GetTitle() != "Direct title" || wp.GetBranchName() != "direct-branch" {
			t.Fatalf("direct org-full webhook_plaintext = %+v", wp)
		}

		client.forwardEvent(ctx, StreamEvent{Session: &SessionEvent{
			Kind:    pb.SessionDelta_KIND_UPDATED,
			Session: &pb.Session{Id: "s2", RepoId: "repo-meta", OrganizationId: "org-meta", Title: "Meta title", BranchName: "meta-branch"},
		}}, out, nil)
		if wp := (<-out).GetSession().GetWebhookPlaintext(); wp != nil {
			t.Fatalf("direct org-meta webhook_plaintext = %+v, want nil", wp)
		}
	})

	t.Run("restricted_repo_mode_suppresses_webhook_plaintext", func(t *testing.T) {
		ctx := t.Context()
		repoModes := map[string]config.CloudControlMode{
			"repo-full":    config.CloudControlFull,
			"repo-private": config.CloudControlPrivate,
			"repo-ro":      config.CloudControlReadOnly,
			"repo-signed":  config.ResolveCloudControl("signed"),
		}
		client := NewStreamClient(StreamClientConfig{
			CloudControl: targetPolicy{machine: config.CloudControlFull, repos: repoModes},
			ContentKeys: multiOrgContentKeys{
				originToOrg: map[string]string{
					"https://github.com/acme/full":    "org-full",
					"https://github.com/acme/private": "org-full",
					"https://github.com/acme/ro":      "org-full",
					"https://github.com/acme/signed":  "org-full",
				},
				keys: map[string][]byte{"org-full": keyFull},
			},
			TargetObjects: &targetFixture{
				objects: map[targetKey]CommandTargetObject{
					{"repo", "repo-full"}:    {RepoID: "repo-full", OriginURL: "https://github.com/acme/full"},
					{"repo", "repo-private"}: {RepoID: "repo-private", OriginURL: "https://github.com/acme/private"},
					{"repo", "repo-ro"}:      {RepoID: "repo-ro", OriginURL: "https://github.com/acme/ro"},
					{"repo", "repo-signed"}:  {RepoID: "repo-signed", OriginURL: "https://github.com/acme/signed"},
				},
			},
			Logger: zerolog.Nop(),
		})
		out := make(chan *pb.DaemonEvent, 8)
		if res := client.dispatchCommand(ctx, syncFullOrgsCmd("sync-repo-check", "org-full"), out).GetResult(); res == nil || !res.GetOk() {
			t.Fatalf("dispatch sync = %+v", res)
		}

		// Full repo attaches plaintext.
		fullSess := &pb.Session{Id: "s-full", RepoId: "repo-full", Title: "Full Title", BranchName: "full/branch"}
		client.forwardEvent(ctx, StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_UPDATED, Session: fullSess}}, out, nil)
		queuedFull := <-out
		if wp := queuedFull.GetSession().GetWebhookPlaintext(); wp == nil || wp.GetTitle() != "Full Title" {
			t.Fatalf("full repo webhook_plaintext = %+v, want Full Title", wp)
		}

		// Restricted repos never attach webhook_plaintext even though org-full is enabled.
		for _, repoID := range []string{"repo-private", "repo-ro"} {
			sess := &pb.Session{Id: "s-" + repoID, RepoId: repoID, Title: "Secret Title", BranchName: "secret/branch"}
			client.forwardEvent(ctx, StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_UPDATED, Session: sess}}, out, nil)
			if wp := (<-out).GetSession().GetWebhookPlaintext(); wp != nil {
				t.Fatalf("restricted repo %s leaked webhook_plaintext: %+v", repoID, wp)
			}
		}

		// Lowering repo-full to private strips already-queued webhook_plaintext on redactForCloud.
		repoModes["repo-full"] = config.CloudControlPrivate
		client.newCloudRedactor().redactForCloud(ctx, queuedFull)
		if wp := queuedFull.GetSession().GetWebhookPlaintext(); wp != nil {
			t.Fatalf("queued delta retained webhook_plaintext after repo lowered to private: %+v", wp)
		}
	})

	t.Run("reconnect_clears_full_orgs_until_new_sync", func(t *testing.T) {
		ctx := t.Context()
		stream1 := newWebhookPlaintextStream()
		stream2 := newWebhookPlaintextStream()
		opener := &webhookPlaintextOpener{streams: []*webhookPlaintextStream{stream1, stream2}}
		events := &webhookPlaintextEventSource{
			events:     make(chan StreamEvent, 16),
			subscribed: make(chan struct{}, 4),
		}
		client := newWebhookPlaintextClient(keyFull, keyMeta, opener, events)

		fullSess := &pb.Session{Id: "sess-full", RepoId: "repo-full", Title: "Full title", BranchName: "full-branch"}
		metaSess := &pb.Session{Id: "sess-meta", RepoId: "repo-meta", Title: "Meta title", BranchName: "meta-branch"}

		done1 := make(chan error, 1)
		go func() { done1 <- client.openStream(ctx) }()

		snap1 := (<-stream1.sent).GetSnapshot()
		if snap1 == nil {
			t.Fatal("stream 1 first event was not a snapshot")
		}
		syncFieldNum := int32((&pb.OrchestratorCommand{}).ProtoReflect().Descriptor().Oneofs().ByName("cmd").Fields().ByName("sync_session_webhook_full_orgs").Number())
		if !slices.Contains(snap1.GetSupportedCommandFields(), syncFieldNum) {
			t.Fatalf("snapshot SupportedCommandFields %v missing sync_session_webhook_full_orgs (%d)", snap1.GetSupportedCommandFields(), syncFieldNum)
		}
		<-events.subscribed

		stream1.recv <- syncFullOrgsCmd("sync-stream-1", "org-full")
		ack1 := (<-stream1.sent).GetResult()
		if ack1 == nil || !ack1.GetOk() || ack1.GetCommandId() != "sync-stream-1" {
			t.Fatalf("stream 1 sync ack = %+v", ack1)
		}

		events.events <- StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_UPDATED, Session: fullSess}}
		delta1Full := (<-stream1.sent).GetSession()
		if wp := delta1Full.GetWebhookPlaintext(); wp == nil || wp.GetTitle() != "Full title" || wp.GetBranchName() != "full-branch" {
			t.Fatalf("stream 1 org-full webhook_plaintext = %+v", wp)
		}
		if delta1Full.GetSession().GetSealedBody() == nil || delta1Full.GetSession().GetTitle() != "" {
			t.Fatalf("stream 1 org-full session was not sealed: %+v", delta1Full.GetSession())
		}

		events.events <- StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_UPDATED, Session: metaSess}}
		delta1Meta := (<-stream1.sent).GetSession()
		if delta1Meta.GetWebhookPlaintext() != nil {
			t.Fatalf("stream 1 org-meta webhook_plaintext = %+v, want nil", delta1Meta.GetWebhookPlaintext())
		}

		close(stream1.recv)
		if err := <-done1; err != nil {
			t.Fatalf("stream 1 openStream: %v", err)
		}

		done2 := make(chan error, 1)
		go func() { done2 <- client.openStream(ctx) }()

		if snap2 := (<-stream2.sent).GetSnapshot(); snap2 == nil {
			t.Fatal("stream 2 first event was not a snapshot")
		}
		<-events.subscribed

		events.events <- StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_UPDATED, Session: fullSess}}
		delta2BeforeSync := (<-stream2.sent).GetSession()
		if delta2BeforeSync.GetWebhookPlaintext() != nil {
			t.Fatalf("stream 2 before sync: org-full webhook_plaintext = %+v, want nil after reconnect", delta2BeforeSync.GetWebhookPlaintext())
		}

		stream2.recv <- syncFullOrgsCmd("sync-stream-2", "org-meta")
		ack2 := (<-stream2.sent).GetResult()
		if ack2 == nil || !ack2.GetOk() || ack2.GetCommandId() != "sync-stream-2" {
			t.Fatalf("stream 2 sync ack = %+v", ack2)
		}

		events.events <- StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_UPDATED, Session: fullSess}}
		delta2Full := (<-stream2.sent).GetSession()
		if delta2Full.GetWebhookPlaintext() != nil {
			t.Fatalf("stream 2 after org-meta sync: org-full webhook_plaintext = %+v, want nil", delta2Full.GetWebhookPlaintext())
		}

		events.events <- StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_UPDATED, Session: metaSess}}
		delta2Meta := (<-stream2.sent).GetSession()
		if wp := delta2Meta.GetWebhookPlaintext(); wp == nil || wp.GetTitle() != "Meta title" || wp.GetBranchName() != "meta-branch" {
			t.Fatalf("stream 2 after org-meta sync: org-meta webhook_plaintext = %+v", wp)
		}

		close(stream2.recv)
		if err := <-done2; err != nil {
			t.Fatalf("stream 2 openStream: %v", err)
		}
	})

	t.Run("stale_or_out_of_order_seq_is_ignored_and_resets_on_reconnect", func(t *testing.T) {
		ctx := t.Context()
		client := newWebhookPlaintextClient(keyFull, keyMeta, nil, nil)
		out := make(chan *pb.DaemonEvent, 8)
		syncSeq := func(cmdID string, seq uint64, orgIDs ...string) *pb.OrchestratorCommand {
			return &pb.OrchestratorCommand{
				CommandId: cmdID,
				Cmd: &pb.OrchestratorCommand_SyncSessionWebhookFullOrgs{
					SyncSessionWebhookFullOrgs: &pb.SyncSessionWebhookFullOrgsCommand{
						OrganizationIds: orgIDs,
						Seq:             seq,
					},
				},
			}
		}

		// Newer snapshot (seq=2) clears org-full; older snapshot (seq=1) arriving
		// late must NOT reinstate org-full.
		if res := client.dispatchCommand(ctx, syncSeq("s2", 2), out).GetResult(); res == nil || !res.GetOk() {
			t.Fatalf("dispatch seq=2 = %+v", res)
		}
		if res := client.dispatchCommand(ctx, syncSeq("s1", 1, "org-full"), out).GetResult(); res == nil || !res.GetOk() {
			t.Fatalf("dispatch seq=1 = %+v", res)
		}
		if client.webhookFullOrgs.has("org-full") {
			t.Fatal("stale seq=1 overwrote newer seq=2")
		}
		// Unversioned (seq=0) arriving after seq=2 is also ignored.
		if res := client.dispatchCommand(ctx, syncSeq("s0", 0, "org-full"), out).GetResult(); res == nil || !res.GetOk() {
			t.Fatalf("dispatch seq=0 = %+v", res)
		}
		if client.webhookFullOrgs.has("org-full") {
			t.Fatal("unversioned seq=0 overwrote versioned seq=2")
		}
		// Higher seq=3 applies cleanly.
		if res := client.dispatchCommand(ctx, syncSeq("s3", 3, "org-full"), out).GetResult(); res == nil || !res.GetOk() {
			t.Fatalf("dispatch seq=3 = %+v", res)
		}
		if !client.webhookFullOrgs.has("org-full") {
			t.Fatal("newer seq=3 was not applied")
		}
		// Duplicate seq=3 is ignored.
		if res := client.dispatchCommand(ctx, syncSeq("s3-dup", 3), out).GetResult(); res == nil || !res.GetOk() {
			t.Fatalf("dispatch dup seq=3 = %+v", res)
		}
		if !client.webhookFullOrgs.has("org-full") {
			t.Fatal("duplicate seq=3 overwrote existing state")
		}
		// Reconnect clear resets seq so next stream can start at seq=1 again.
		client.webhookFullOrgs.clear()
		if res := client.dispatchCommand(ctx, syncSeq("s1-new", 1, "org-meta"), out).GetResult(); res == nil || !res.GetOk() {
			t.Fatalf("dispatch post-clear seq=1 = %+v", res)
		}
		if !client.webhookFullOrgs.has("org-meta") || client.webhookFullOrgs.has("org-full") {
			t.Fatal("post-clear seq=1 did not apply")
		}
	})

	t.Run("live_cloud_control_transition_clears_stale_orgs_and_keeps_seq_monotonic", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			policy := &switchableCloudControl{}
			policy.mode.Store(config.CloudControlFull)
			client := NewStreamClient(StreamClientConfig{
				CloudControl: policy,
				Logger:       zerolog.Nop(),
			})
			out := make(chan *pb.DaemonEvent, 8)
			syncSeq := func(cmdID string, seq uint64, orgIDs ...string) *pb.OrchestratorCommand {
				return &pb.OrchestratorCommand{
					CommandId: cmdID,
					Cmd: &pb.OrchestratorCommand_SyncSessionWebhookFullOrgs{
						SyncSessionWebhookFullOrgs: &pb.SyncSessionWebhookFullOrgsCommand{
							OrganizationIds: orgIDs,
							Seq:             seq,
						},
					},
				}
			}

			// Initial sync while in full mode populates org-full at seq=1.
			if res := client.dispatchCommand(t.Context(), syncSeq("s1", 1, "org-full"), out).GetResult(); res == nil || !res.GetOk() {
				t.Fatalf("initial sync = %+v", res)
			}
			if !client.webhookFullOrgs.has("org-full") {
				t.Fatal("org-full was not recorded")
			}

			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() {
				defer close(done)
				client.watchCloudControl(ctx, pb.CloudControl_CLOUD_CONTROL_FULL, true, 0, out)
			}()

			// Switch full -> read-only: watchCloudControl clears cached FULL orgs and re-snapshots.
			policy.mode.Store(config.CloudControlReadOnly)
			time.Sleep(defaultCloudControlPollInterval)
			synctest.Wait()
			if snap := pendingEvent(out).GetSnapshot(); snap == nil || snap.GetCloudControl() != pb.CloudControl_CLOUD_CONTROL_READ_ONLY {
				t.Fatalf("read-only resnapshot = %v", snap)
			}
			if client.webhookFullOrgs.has("org-full") {
				t.Fatal("org-full survived live switch to read-only")
			}

			// Returning to full keeps org-full cleared until bosso resyncs with a higher seq.
			policy.mode.Store(config.CloudControlFull)
			time.Sleep(defaultCloudControlPollInterval)
			synctest.Wait()
			if snap := pendingEvent(out).GetSnapshot(); snap == nil || snap.GetCloudControl() != pb.CloudControl_CLOUD_CONTROL_FULL {
				t.Fatalf("full resnapshot = %v", snap)
			}
			if client.webhookFullOrgs.has("org-full") {
				t.Fatal("stale org-full reappeared on return to full")
			}
			// Stale seq=1 cannot reinstate org-full; seq=2 applies cleanly.
			if res := client.dispatchCommand(t.Context(), syncSeq("s1-stale", 1, "org-full"), out).GetResult(); res == nil || !res.GetOk() {
				t.Fatalf("stale seq=1 = %+v", res)
			}
			if client.webhookFullOrgs.has("org-full") {
				t.Fatal("stale seq=1 reinstated org-full after live mode change")
			}
			if res := client.dispatchCommand(t.Context(), syncSeq("s2", 2, "org-meta"), out).GetResult(); res == nil || !res.GetOk() {
				t.Fatalf("seq=2 = %+v", res)
			}
			if !client.webhookFullOrgs.has("org-meta") || client.webhookFullOrgs.has("org-full") {
				t.Fatal("seq=2 did not apply after return to full")
			}

			// Refusing an unsigned sync before the poll tick fires also clears cached orgs.
			policy.mode.Store(config.CloudControlReadOnly)
			res := client.dispatchCommand(t.Context(), syncSeq("s3-refused", 3), out).GetResult()
			if res == nil || res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED {
				t.Fatalf("refused sync = %+v, want CLOUD_CONTROL_DISABLED", res)
			}
			if client.webhookFullOrgs.has("org-meta") {
				t.Fatal("refused sync left stale org-meta cached")
			}

			cancel()
			<-done
		})
	})
}
