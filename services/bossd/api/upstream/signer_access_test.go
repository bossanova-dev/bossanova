package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"google.golang.org/protobuf/proto"
)

type multiOrgSyncCloud struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	orgIDs  []string
	records map[string][]org.Record
	members map[string][]*pb.OrganizationMemberRoster
}

func (s *multiOrgSyncCloud) ListOrganizations(context.Context, *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	orgs := make([]*pb.Organization, 0, len(s.orgIDs))
	for _, id := range s.orgIDs {
		orgs = append(orgs, &pb.Organization{Id: id})
	}
	return connect.NewResponse(&pb.ListOrganizationsResponse{Organizations: orgs}), nil
}

func (s *multiOrgSyncCloud) ListOrganizationRosterEntries(_ context.Context, req *connect.Request[pb.ListOrganizationRosterEntriesRequest]) (*connect.Response[pb.ListOrganizationRosterEntriesResponse], error) {
	id := req.Msg.GetOrganizationId()
	recs := s.records[id]
	out := &pb.ListOrganizationRosterEntriesResponse{}
	for _, r := range recs {
		out.Entries = append(out.Entries, &pb.OrganizationRosterEntry{Entry: r.Entry, Signature: r.Signature})
	}
	if len(recs) > 0 {
		h := org.EntryHash(recs[len(recs)-1].Entry)
		out.Head = &pb.OrganizationRosterHead{OrganizationId: id, Seq: uint64(len(recs) - 1), EntryHash: h[:]}
	}
	return connect.NewResponse(out), nil
}

func (s *multiOrgSyncCloud) ListOrganizationMemberRosters(_ context.Context, req *connect.Request[pb.ListOrganizationMemberRostersRequest]) (*connect.Response[pb.ListOrganizationMemberRostersResponse], error) {
	resp := connect.NewResponse(&pb.ListOrganizationMemberRostersResponse{Rosters: s.members[req.Msg.GetOrganizationId()]})
	resp.Header().Set(org.MemberDeviceRevocationHeader, "1")
	return resp, nil
}

func buildOrgRecords(t *testing.T, orgID string, ownerKey ed25519.PrivateKey, owner *device.Roster, teammateUser string, teammate *device.Roster, teammateRole org.Role) []org.Record {
	t.Helper()
	ownerRoot := owner.GenesisHash()
	signer := owner.Devices()[0].ID
	found, err := org.Sign(org.Entry{
		OrganizationID: orgID,
		Kind:           org.KindFound,
		Subject:        org.Subject{UserID: "owner", Role: org.RoleAdmin, RosterRoot: ownerRoot[:]},
		CreatedAt:      1,
		SignerUserID:   "owner",
		SignerDeviceID: signer,
	}, ownerKey)
	if err != nil {
		t.Fatal(err)
	}
	prev := org.EntryHash(found.Entry)
	mateRoot := teammate.GenesisHash()
	add, err := org.Sign(org.Entry{
		OrganizationID: orgID,
		Seq:            1,
		PrevHash:       prev[:],
		Kind:           org.KindAddMember,
		Subject:        org.Subject{UserID: teammateUser, Role: teammateRole, RosterRoot: mateRoot[:]},
		CreatedAt:      2,
		SignerUserID:   "owner",
		SignerDeviceID: signer,
	}, ownerKey)
	if err != nil {
		t.Fatal(err)
	}
	return []org.Record{found, add}
}

func multiOrgSyncFixture(t *testing.T, orgRoles map[string]org.Role) (*OrganizationRosterSync, *device.Roster) {
	t.Helper()
	ownerKey, owner, ownerWire := organizationSyncUser(t, "owner", 51)
	_, teammate, teammateWire := organizationSyncUser(t, "teammate", 52)
	cloud := &multiOrgSyncCloud{
		records: make(map[string][]org.Record, len(orgRoles)),
		members: make(map[string][]*pb.OrganizationMemberRoster, len(orgRoles)),
	}
	for orgID, role := range orgRoles {
		cloud.orgIDs = append(cloud.orgIDs, orgID)
		cloud.records[orgID] = buildOrgRecords(t, orgID, ownerKey, owner, "teammate", teammate, role)
		cloud.members[orgID] = []*pb.OrganizationMemberRoster{ownerWire, teammateWire}
	}
	_, handler := bossanovav1connect.NewOrchestratorServiceHandler(cloud)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	store := &organizationSyncStore{snapshots: make(map[string]domain.OrganizationRosterSnapshot)}
	sync := &OrganizationRosterSync{
		Client:        bossanovav1connect.NewOrchestratorServiceClient(server.Client(), server.URL),
		Token:         func() string { return "daemon" },
		UserToken:     func() string { return "user" },
		Owner:         func() deviceroster.Scope { return deviceroster.Scope{UserID: "owner", AccountScope: "local-account"} },
		OwnerRoster:   organizationSyncOwner{owner},
		StoreForScope: func(string) OrganizationRosterStore { return store },
	}
	return sync, teammate
}

func TestSignerAccess_TerminalEncryption_AC296401(t *testing.T) {
	t.Run("maps approval kinds and roles", func(t *testing.T) {
		cases := []struct {
			name     string
			approval *domain.ViewerDeviceApproval
			want     deviceAccess
		}{
			{name: "nil approval", approval: nil, want: accessNone},
			{name: "owner roster device", approval: &domain.ViewerDeviceApproval{ViewerDeviceID: "owner-dev"}, want: accessEditor},
			{name: "legacy local pin", approval: &domain.ViewerDeviceApproval{ViewerDeviceID: "legacy-pin", Label: "Laptop", ApprovedAt: time.Unix(100, 0)}, want: accessEditor},
			{name: "admin teammate", approval: &domain.ViewerDeviceApproval{ViewerDeviceID: "mate-admin", IsTeammate: true, TeammateRole: string(org.RoleAdmin)}, want: accessEditor},
			{name: "member teammate", approval: &domain.ViewerDeviceApproval{ViewerDeviceID: "mate-member", IsTeammate: true, TeammateRole: string(org.RoleMember)}, want: accessViewer},
			{name: "empty teammate role fails closed", approval: &domain.ViewerDeviceApproval{ViewerDeviceID: "mate-empty", IsTeammate: true}, want: accessViewer},
			{name: "unknown teammate role fails closed", approval: &domain.ViewerDeviceApproval{ViewerDeviceID: "mate-unknown", IsTeammate: true, TeammateRole: "superadmin"}, want: accessViewer},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := signerAccess(tc.approval); got != tc.want {
					t.Fatalf("signerAccess(%+v) = %v, want %v", tc.approval, got, tc.want)
				}
			})
		}
	})

	t.Run("context helper prefers signer decision over legacy verified bit", func(t *testing.T) {
		ctx := t.Context()
		if signerIsEditor(ctx) {
			t.Fatal("empty context reported editor")
		}
		if !signerIsEditor(domain.WithVerifiedViewerCommand(ctx)) {
			t.Fatal("legacy verified viewer command context without signerDecision did not fall back to editor")
		}
		viewerCtx := domain.WithVerifiedViewerCommand(withSignerDecision(ctx, signerDecision{access: accessViewer, isTeammate: true}))
		if signerIsEditor(viewerCtx) {
			t.Fatal("viewer signerDecision reported editor")
		}
		editorCtx := withSignerDecision(ctx, signerDecision{access: accessEditor, isTeammate: true})
		if !signerIsEditor(editorCtx) {
			t.Fatal("editor signerDecision reported non-editor")
		}
	})

	t.Run("OrganizationRosterSync.Get populates TeammateRole for member", func(t *testing.T) {
		sync, teammate := multiOrgSyncFixture(t, map[string]org.Role{"org-member": org.RoleMember})
		if err := sync.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
		approval, err := sync.Get(t.Context(), teammate.Devices()[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if !approval.IsTeammate || approval.TeammateRole != string(org.RoleMember) {
			t.Fatalf("approval = %+v, want IsTeammate=true TeammateRole=%q", approval, org.RoleMember)
		}
		if got := signerAccess(approval); got != accessViewer {
			t.Fatalf("signerAccess = %v, want accessViewer", got)
		}
	})

	t.Run("OrganizationRosterSync.Get populates TeammateRole for admin", func(t *testing.T) {
		sync, teammate := multiOrgSyncFixture(t, map[string]org.Role{"org-admin": org.RoleAdmin})
		if err := sync.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
		approval, err := sync.Get(t.Context(), teammate.Devices()[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if !approval.IsTeammate || approval.TeammateRole != string(org.RoleAdmin) {
			t.Fatalf("approval = %+v, want IsTeammate=true TeammateRole=%q", approval, org.RoleAdmin)
		}
		if got := signerAccess(approval); got != accessEditor {
			t.Fatalf("signerAccess = %v, want accessEditor", got)
		}
	})

	t.Run("OrganizationRosterSync.Get resolves multi-org roles fail-closed to member", func(t *testing.T) {
		sync, teammate := multiOrgSyncFixture(t, map[string]org.Role{
			"org-a": org.RoleAdmin,
			"org-b": org.RoleMember,
			"org-c": org.RoleAdmin,
		})
		if err := sync.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
		id := teammate.Devices()[0].ID
		for i := range 20 {
			approval, err := sync.Get(t.Context(), id)
			if err != nil {
				t.Fatalf("iter %d: Get: %v", i, err)
			}
			if approval.TeammateRole != string(org.RoleMember) {
				t.Fatalf("iter %d: TeammateRole = %q, want %q", i, approval.TeammateRole, org.RoleMember)
			}
			if got := signerAccess(approval); got != accessViewer {
				t.Fatalf("iter %d: signerAccess = %v, want accessViewer", i, got)
			}
		}
	})

	t.Run("OrganizationRosterSync.Get narrows multi-org role even when member org snapshot lacks new device", func(t *testing.T) {
		ownerKey, owner, ownerWire := organizationSyncUser(t, "owner", 53)
		teammateKey, teammate, teammateWire := organizationSyncUser(t, "teammate", 54)
		cloud := &multiOrgSyncCloud{
			orgIDs: []string{"org-member", "org-admin"},
			records: map[string][]org.Record{
				"org-member": buildOrgRecords(t, "org-member", ownerKey, owner, "teammate", teammate, org.RoleMember),
				"org-admin":  buildOrgRecords(t, "org-admin", ownerKey, owner, "teammate", teammate, org.RoleAdmin),
			},
			members: map[string][]*pb.OrganizationMemberRoster{
				"org-member": {proto.CloneOf(ownerWire), proto.CloneOf(teammateWire)},
				"org-admin":  {proto.CloneOf(ownerWire), proto.CloneOf(teammateWire)},
			},
		}
		_, handler := bossanovav1connect.NewOrchestratorServiceHandler(cloud)
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		store := &organizationSyncStore{snapshots: make(map[string]domain.OrganizationRosterSnapshot)}
		sync := &OrganizationRosterSync{
			Client:        bossanovav1connect.NewOrchestratorServiceClient(server.Client(), server.URL),
			Token:         func() string { return "daemon" },
			UserToken:     func() string { return "user" },
			Owner:         func() deviceroster.Scope { return deviceroster.Scope{UserID: "owner", AccountScope: "local-account"} },
			OwnerRoster:   organizationSyncOwner{owner},
			StoreForScope: func(string) OrganizationRosterStore { return store },
		}
		if err := sync.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}

		// Enroll a second device only in org-admin's member snapshot, leaving org-member at the prior pinned prefix.
		d2Key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{55}, ed25519.SeedSize))
		d2Pub := d2Key.Public().(ed25519.PublicKey)
		d2ID, err := device.DeviceID(d2Pub)
		if err != nil {
			t.Fatal(err)
		}
		d2Seal, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{56}, 32))
		if err != nil {
			t.Fatal(err)
		}
		appendOrganizationMemberDevice(t, cloud.members["org-admin"][1], teammateKey, device.Entry{
			Kind:       device.KindAdd,
			DeviceID:   d2ID,
			CloudID:    "mate-d2-alias",
			DeviceKind: device.DeviceKindBrowser,
			SigningPub: d2Pub,
			SealingPub: d2Seal.PublicKey().Bytes(),
		})
		if err := sync.SyncOrganization(t.Context(), "org-admin"); err != nil {
			t.Fatal(err)
		}

		for _, lookupID := range []string{d2ID, "mate-d2-alias"} {
			for i := range 20 {
				approval, err := sync.Get(t.Context(), lookupID)
				if err != nil {
					t.Fatalf("lookup=%q iter %d: Get: %v", lookupID, i, err)
				}
				if approval.TeammateRole != string(org.RoleMember) {
					t.Fatalf("lookup=%q iter %d: TeammateRole = %q, want %q", lookupID, i, approval.TeammateRole, org.RoleMember)
				}
				if got := signerAccess(approval); got != accessViewer {
					t.Fatalf("lookup=%q iter %d: signerAccess = %v, want accessViewer", lookupID, i, got)
				}
			}
		}

		// Once the teammate is removed from org-member, only org-admin remains active and grants admin.
		prev := org.EntryHash(cloud.records["org-member"][1].Entry)
		remove, err := org.Sign(org.Entry{
			OrganizationID: "org-member",
			Seq:            2,
			PrevHash:       prev[:],
			Kind:           org.KindRemoveMember,
			Subject:        org.Subject{UserID: "teammate"},
			CreatedAt:      3,
			SignerUserID:   "owner",
			SignerDeviceID: owner.Devices()[0].ID,
		}, ownerKey)
		if err != nil {
			t.Fatal(err)
		}
		cloud.records["org-member"] = append(cloud.records["org-member"], remove)
		if err := sync.SyncOrganization(t.Context(), "org-member"); err != nil {
			t.Fatal(err)
		}
		approval, err := sync.Get(t.Context(), d2ID)
		if err != nil {
			t.Fatalf("after removal Get: %v", err)
		}
		if approval.TeammateRole != string(org.RoleAdmin) || signerAccess(approval) != accessEditor {
			t.Fatalf("after removal approval = %+v (access=%v), want admin/accessEditor", approval, signerAccess(approval))
		}
	})
}

func TestAdmitCommandViewerSigner_TerminalEncryption_AC296401(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	ownerPub, ownerKey := viewerCommandTestKeyPair(0x71)
	memberPub, memberKey := viewerCommandTestKeyPair(0x72)

	newClient := func() (*StreamClient, *fakeCommandHandler) {
		c, handler, _ := sealingClient()
		handler.sendResult = &pb.SendChatMessageResponse{Delivered: true}
		handler.mergeSession = &pb.Session{Id: "sa"}
		handler.updateSession = &pb.Session{Id: "sa"}
		handler.transcript = &pb.GetChatTranscriptResponse{}
		c.hostname = "mac-mini"
		c.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
		c.deviceRoster = stubEnrolledRoster{hasOther: true}
		c.viewerCommands = NewViewerCommandVerifier(&viewerCommandApprovalStub{approvals: map[string]*domain.ViewerDeviceApproval{
			"owner":  {ViewerDeviceID: "owner", SigningPublicKey: ownerPub},
			"member": {ViewerDeviceID: "member", SigningPublicKey: memberPub, IsTeammate: true, TeammateRole: string(org.RoleMember)},
		}}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
		return c, handler
	}

	sign := func(t *testing.T, key ed25519.PrivateKey, deviceID string, nonceByte byte, arm *pb.OrchestratorCommand) *pb.OrchestratorCommand {
		t.Helper()
		signed := proto.CloneOf(arm)
		signed.CommandId = ""
		return signTestViewerCommand(t, key, "daemon", deviceID, bytes.Repeat([]byte{nonceByte}, streamseal.ViewerCommandNonceSize), now, signed, arm)
	}

	t.Run("member teammate merge refused", func(t *testing.T) {
		c, handler := newClient()
		arm := &pb.OrchestratorCommand{
			CommandId: "c-member-merge",
			Cmd:       &pb.OrchestratorCommand_Merge{Merge: &pb.MergeSessionCommand{SessionId: "sa"}},
		}
		res := dispatchResult(t, c, sign(t, memberKey, "member", 1, arm))
		if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED || !strings.Contains(res.GetError(), "teammate scope") {
			t.Fatalf("result = %+v, want teammate scope refusal", res)
		}
		if handler.mergeCalls.Load() != 0 {
			t.Fatal("refused merge reached handler")
		}
	})

	t.Run("member teammate update_session refused", func(t *testing.T) {
		c, handler := newClient()
		arm := &pb.OrchestratorCommand{
			CommandId: "c-member-update",
			Cmd:       &pb.OrchestratorCommand_UpdateSession{UpdateSession: &pb.UpdateSessionCommand{SessionId: "sa"}},
		}
		res := dispatchResult(t, c, sign(t, memberKey, "member", 2, arm))
		if res.GetOk() || res.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED || !strings.Contains(res.GetError(), "teammate scope") {
			t.Fatalf("result = %+v, want teammate scope refusal", res)
		}
		if handler.updateSessionCalls.Load() != 0 {
			t.Fatal("refused update_session reached handler")
		}
	})

	t.Run("member teammate observe command runs", func(t *testing.T) {
		c, handler := newClient()
		arm := &pb.OrchestratorCommand{
			CommandId: "c-member-transcript",
			Cmd:       &pb.OrchestratorCommand_GetChatTranscript{GetChatTranscript: &pb.GetChatTranscriptCommand{SessionId: "sa", AgentSessionId: "ca"}},
		}
		res := dispatchResult(t, c, sign(t, memberKey, "member", 3, arm))
		if !res.GetOk() || handler.transcriptSession != "sa" {
			t.Fatalf("result = %+v, transcriptSession = %q", res, handler.transcriptSession)
		}
	})

	t.Run("member teammate sealed send_chat_message on running chat runs", func(t *testing.T) {
		c, handler := newClient()
		body := sealRequest(t, &pb.ProxySendChatMessageRequest{AgentSessionId: "ca", Message: "hello from teammate"}, "org-a", sealKeyA, []string{"agent_session_id"})
		relayed := &pb.OrchestratorCommand{
			CommandId: "c-member-send",
			Cmd: &pb.OrchestratorCommand_SendChatMessage{SendChatMessage: &pb.SendChatMessageCommand{
				AgentSessionId: "ca",
				Submit:         false,
				SealedBody:     body,
			}},
		}
		res := dispatchResult(t, c, sign(t, memberKey, "member", 4, relayed))
		if !res.GetOk() || handler.sendMessage != "hello from teammate" || handler.sendAgentID != "ca" {
			t.Fatalf("result = %+v, handler = (%q, %q)", res, handler.sendAgentID, handler.sendMessage)
		}
	})

	t.Run("owner control commands run", func(t *testing.T) {
		c, handler := newClient()
		mergeArm := &pb.OrchestratorCommand{
			CommandId: "c-owner-merge",
			Cmd:       &pb.OrchestratorCommand_Merge{Merge: &pb.MergeSessionCommand{SessionId: "sa"}},
		}
		if res := dispatchResult(t, c, sign(t, ownerKey, "owner", 5, mergeArm)); !res.GetOk() || handler.mergeCalls.Load() != 1 {
			t.Fatalf("owner merge result = %+v, calls = %d", res, handler.mergeCalls.Load())
		}
		updateArm := &pb.OrchestratorCommand{
			CommandId: "c-owner-update",
			Cmd:       &pb.OrchestratorCommand_UpdateSession{UpdateSession: &pb.UpdateSessionCommand{SessionId: "sa"}},
		}
		if res := dispatchResult(t, c, sign(t, ownerKey, "owner", 6, updateArm)); !res.GetOk() || handler.updateSessionCalls.Load() != 1 {
			t.Fatalf("owner update_session result = %+v, calls = %d", res, handler.updateSessionCalls.Load())
		}
	})

	t.Run("non-teammate viewer decision allows observe and refuses control", func(t *testing.T) {
		viewer := signerDecision{access: accessViewer}
		observe := &pb.OrchestratorCommand{
			CommandId: "c-viewer-observe",
			Cmd:       &pb.OrchestratorCommand_GetChatTranscript{GetChatTranscript: &pb.GetChatTranscriptCommand{AgentSessionId: "ca"}},
		}
		if !signerMayRunCommand(viewer, observe) {
			t.Fatal("non-teammate viewer refused observe command")
		}
		control := &pb.OrchestratorCommand{
			CommandId: "c-viewer-control",
			Cmd:       &pb.OrchestratorCommand_Merge{Merge: &pb.MergeSessionCommand{SessionId: "sa"}},
		}
		if signerMayRunCommand(viewer, control) {
			t.Fatal("non-teammate viewer allowed control command")
		}
		refusal := signerAccessRefusal(control, viewer).GetResult()
		if refusal.GetOk() || refusal.GetErrorCode() != pb.CommandResult_ERROR_CODE_CLOUD_CONTROL_DISABLED || refusal.GetError() != "viewer scope does not permit this command" {
			t.Fatalf("viewer refusal = %+v, want viewer scope refusal", refusal)
		}
		if signerMayRunCommand(signerDecision{access: accessNone}, observe) {
			t.Fatal("accessNone allowed observe command")
		}
	})

	t.Run("dispatchListAccounts refresh respects signerIsEditor under read-only", func(t *testing.T) {
		c, handler := newClient()
		handler.listAccountsResult = &pb.ListAgentAccountsResponse{}
		c.cloudControl = targetPolicy{machine: config.CloudControlReadOnly, encryptionRequired: true}
		req := &pb.ListAgentAccountsCommand{ShouldRefresh: true}

		out := make(chan *pb.DaemonEvent, 2)
		viewerCtx := domain.WithVerifiedViewerCommand(withSignerDecision(t.Context(), signerDecision{access: accessViewer}))
		if ev := c.dispatchListAccounts(viewerCtx, "c-list-viewer", req, out); ev != nil {
			t.Fatalf("unexpected sync event: %+v", ev)
		}
		if res := recvEvent(t, out).GetResult(); !res.GetOk() || handler.listAccountsRefresh {
			t.Fatalf("viewer list accounts: res=%+v refresh=%v, want ok with refresh=false", res, handler.listAccountsRefresh)
		}

		editorCtx := withSignerDecision(t.Context(), signerDecision{access: accessEditor})
		if ev := c.dispatchListAccounts(editorCtx, "c-list-editor", req, out); ev != nil {
			t.Fatalf("unexpected sync event: %+v", ev)
		}
		if res := recvEvent(t, out).GetResult(); !res.GetOk() || !handler.listAccountsRefresh {
			t.Fatalf("editor list accounts: res=%+v refresh=%v, want ok with refresh=true", res, handler.listAccountsRefresh)
		}
	})
}

type signerTerminalApprovals struct {
	approvals map[string]*domain.ViewerDeviceApproval
	revoked   chan struct{}
}

func (a *signerTerminalApprovals) Get(_ context.Context, deviceID string) (*domain.ViewerDeviceApproval, error) {
	if approval, ok := a.approvals[deviceID]; ok {
		return approval, nil
	}
	return nil, domain.ErrNotFound
}

func (a *signerTerminalApprovals) Subscribe(string) (<-chan struct{}, func()) {
	return a.revoked, func() {}
}

func TestTerminalWritableFromSignerAccess_TerminalEncryption_AC296402(t *testing.T) {
	pub, identity, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	viewerKey, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	viewerPub := viewerKey.PublicKey().Bytes()

	cases := []struct {
		name              string
		mode              config.CloudControlMode
		encRequired       bool
		deviceID          string
		approval          *domain.ViewerDeviceApproval
		readOnlyRequested bool
		wantWritable      bool
	}{
		{
			name:              "sealed member teammate without hint is read-only",
			mode:              config.CloudControlFull,
			encRequired:       true,
			deviceID:          "mate-member",
			approval:          &domain.ViewerDeviceApproval{ViewerDeviceID: "mate-member", PublicKey: viewerPub, IsTeammate: true, TeammateRole: string(org.RoleMember)},
			readOnlyRequested: false,
			wantWritable:      false,
		},
		{
			name:              "sealed admin teammate without hint is writable",
			mode:              config.CloudControlFull,
			encRequired:       true,
			deviceID:          "mate-admin",
			approval:          &domain.ViewerDeviceApproval{ViewerDeviceID: "mate-admin", PublicKey: viewerPub, IsTeammate: true, TeammateRole: string(org.RoleAdmin)},
			readOnlyRequested: false,
			wantWritable:      true,
		},
		{
			name:              "sealed admin teammate with read-only hint is read-only",
			mode:              config.CloudControlFull,
			encRequired:       true,
			deviceID:          "mate-admin",
			approval:          &domain.ViewerDeviceApproval{ViewerDeviceID: "mate-admin", PublicKey: viewerPub, IsTeammate: true, TeammateRole: string(org.RoleAdmin)},
			readOnlyRequested: true,
			wantWritable:      false,
		},
		{
			name:              "sealed owner device with read-only hint is read-only",
			mode:              config.CloudControlFull,
			encRequired:       true,
			deviceID:          "owner-dev",
			approval:          &domain.ViewerDeviceApproval{ViewerDeviceID: "owner-dev", PublicKey: viewerPub},
			readOnlyRequested: true,
			wantWritable:      false,
		},
		{
			name:              "sealed owner device without hint is writable",
			mode:              config.CloudControlFull,
			encRequired:       true,
			deviceID:          "owner-dev",
			approval:          &domain.ViewerDeviceApproval{ViewerDeviceID: "owner-dev", PublicKey: viewerPub},
			readOnlyRequested: false,
			wantWritable:      true,
		},
		{
			name:              "unsealed full with read-only hint is read-only",
			mode:              config.CloudControlFull,
			encRequired:       false,
			readOnlyRequested: true,
			wantWritable:      false,
		},
		{
			name:              "unsealed full without hint is writable",
			mode:              config.CloudControlFull,
			encRequired:       false,
			readOnlyRequested: false,
			wantWritable:      true,
		},
		{
			name:              "mode read-only with owner device without hint is read-only",
			mode:              config.CloudControlReadOnly,
			encRequired:       true,
			deviceID:          "owner-dev",
			approval:          &domain.ViewerDeviceApproval{ViewerDeviceID: "owner-dev", PublicKey: viewerPub},
			readOnlyRequested: false,
			wantWritable:      false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubUploads := &stubUploadManager{}
			h := newUploadHarness(t, stubUploads)
			h.client.cloudControl = targetPolicy{machine: tc.mode, encryptionRequired: tc.encRequired}
			if tc.deviceID != "" {
				h.client.sealing = TerminalSealingConfig{
					DaemonID:    "daemon",
					IdentityKey: identity,
					Approvals: &signerTerminalApprovals{
						approvals: map[string]*domain.ViewerDeviceApproval{tc.deviceID: tc.approval},
						revoked:   make(chan struct{}),
					},
				}
			}

			out := make(chan *pb.TerminalServerMessage, 16)
			ctx := t.Context()
			attachID := "att-signer"
			h.client.handleAttach(ctx, &pb.TerminalAttachCommand{
				AttachId:            attachID,
				ChatId:              "claude-1",
				Cols:                120,
				Rows:                40,
				ViewerDeviceId:      tc.deviceID,
				IsReadOnlyRequested: tc.readOnlyRequested,
			}, out)
			defer h.client.closeAllAttaches()

			var key []byte
			if tc.deviceID != "" {
				first := <-out
				sk := first.GetSealedKey()
				if sk == nil {
					t.Fatalf("expected sealed key first, got %v", first)
				}
				var openErr error
				key, openErr = streamseal.OpenAttachKey(
					viewerKey,
					pub,
					streamseal.AttachContext{DaemonID: "daemon", ViewerDeviceID: tc.deviceID, AttachID: attachID, ChatID: "claude-1"},
					streamseal.SealedAttachKey{Box: sk.Box, Signature: sk.Signature},
				)
				if openErr != nil {
					t.Fatal(openErr)
				}
			}

			cfg := h.factory.lastConfig()
			wantReadOnly := !tc.wantWritable
			if cfg.ReadOnly != wantReadOnly || cfg.IgnoreSize != wantReadOnly {
				t.Fatalf("AttachConfig ReadOnly=%v IgnoreSize=%v, want %v", cfg.ReadOnly, cfg.IgnoreSize, wantReadOnly)
			}
			if wantReadOnly && (cfg.Cols != 0 || cfg.Rows != 0) {
				t.Fatalf("read-only attach passed initial size %dx%d, want 0x0", cfg.Cols, cfg.Rows)
			}

			a := h.factory.get(attachID)
			a.output <- &pb.TerminalDataChunk{AttachId: attachID, Data: []byte("pty-output")}
			chunk := (<-out).GetData()
			if chunk == nil {
				t.Fatal("expected output chunk")
			}
			if tc.deviceID != "" {
				if !chunk.GetIsSealed() {
					t.Fatal("sealed attach emitted plaintext output")
				}
				opener, err := streamseal.NewFrameOpener(key, streamseal.DaemonToViewer, attachID)
				if err != nil {
					t.Fatal(err)
				}
				plain, err := opener.Open(chunk.FrameCounter, chunk.Data)
				if err != nil || string(plain) != "pty-output" {
					t.Fatalf("opened output = %q, err = %v", plain, err)
				}
			} else if string(chunk.GetData()) != "pty-output" {
				t.Fatalf("plain output = %q, want pty-output", chunk.GetData())
			}

			inputCmd := &pb.TerminalInputCommand{AttachId: attachID, Data: []byte("typed")}
			if tc.deviceID != "" {
				sealer, err := streamseal.NewFrameSealer(key, streamseal.ViewerToDaemon, attachID)
				if err != nil {
					t.Fatal(err)
				}
				counter, sealed, err := sealer.Seal([]byte("typed"))
				if err != nil {
					t.Fatal(err)
				}
				inputCmd = &pb.TerminalInputCommand{AttachId: attachID, Data: sealed, IsSealed: true, FrameCounter: counter}
			}
			sess := newTerminalStreamSession()
			h.client.handleClientMessage(ctx, &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_Input{Input: inputCmd}}, out, sess)
			h.client.handleClientMessage(ctx, &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_Resize{Resize: &pb.TerminalResizeCommand{AttachId: attachID, Cols: 160, Rows: 50}}}, out, sess)

			a.mu.Lock()
			gotInputs := a.inputs
			gotResizes := a.resizes
			a.mu.Unlock()
			if tc.wantWritable {
				if len(gotInputs) != 1 || string(gotInputs[0]) != "typed" {
					t.Fatalf("writable inputs = %q, want [typed]", gotInputs)
				}
				if len(gotResizes) != 1 || gotResizes[0] != [2]uint32{160, 50} {
					t.Fatalf("writable resizes = %v, want [[160 50]]", gotResizes)
				}
			} else {
				if len(gotInputs) != 0 {
					t.Fatalf("read-only attach delivered input: %q", gotInputs)
				}
				if len(gotResizes) != 0 {
					t.Fatalf("read-only attach applied resize: %v", gotResizes)
				}
				h.client.handleClientMessage(ctx, &pb.TerminalClientMessage{Msg: &pb.TerminalClientMessage_UploadStart{
					UploadStart: &pb.TerminalUploadStart{AttachId: attachID, UploadId: "up-ro", Filename: "a.txt", SizeBytes: 1},
				}}, out, sess)
				res := (<-out).GetUploadResult()
				if res == nil || res.GetIsOk() || res.GetErrorMessage() != "upload: cloud control is read-only on this machine" {
					t.Fatalf("read-only upload result = %+v, want read-only refusal", res)
				}
			}
		})
	}

	t.Run("member teammate wakes a sleeping chat and attaches read-only", func(t *testing.T) {
		h := newTestHarness(t)
		h.client.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
		h.client.sealing = TerminalSealingConfig{
			DaemonID:    "daemon",
			IdentityKey: identity,
			Approvals: &signerTerminalApprovals{
				approvals: map[string]*domain.ViewerDeviceApproval{
					"mate-member": {ViewerDeviceID: "mate-member", PublicKey: viewerPub, IsTeammate: true, TeammateRole: string(org.RoleMember)},
				},
				revoked: make(chan struct{}),
			},
		}
		h.chats.rows["claude-1"] = chatRow{}
		waker := &fakeChatWaker{outcome: pb.WakeChatResult_OUTCOME_RESUMED, tmux: "boss-woken"}
		h.client.SetWaker(waker)
		out := make(chan *pb.TerminalServerMessage, 4)
		h.client.handleAttach(t.Context(), &pb.TerminalAttachCommand{
			AttachId:       "att-wake",
			ChatId:         "claude-1",
			ViewerDeviceId: "mate-member",
		}, out)
		// Teammates may wake chats, so a view-only teammate wakes it and watches.
		if got := waker.calls.Load(); got != 1 {
			t.Fatalf("waker calls = %d, want 1", got)
		}
		if h.factory.configCount() != 1 || !h.factory.lastConfig().ReadOnly || h.factory.lastConfig().SessionName != "boss-woken" {
			t.Fatalf("member attach after wake = %d configs, last %+v; want one read-only attach to boss-woken", h.factory.configCount(), h.factory.lastConfig())
		}
	})
}
