package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/daemon/callerorigin"
	"github.com/recurser/bossalib/contract/daemon/socketauth"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossd/internal/devicekey"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
)

type gateContextKey struct{}
type gateAuthority struct {
	principal domain.CallerPrincipal
	resolved  atomic.Int32
}

func (a *gateAuthority) ConnContext(ctx context.Context, _ net.Conn) context.Context {
	return context.WithValue(ctx, gateContextKey{}, a.principal)
}
func (a *gateAuthority) Principal(ctx context.Context) domain.CallerPrincipal {
	a.resolved.Add(1)
	p, _ := ctx.Value(gateContextKey{}).(domain.CallerPrincipal)
	return p
}

func TestCallerGateUnixSocket_Sessions_AC221001_AC221002(t *testing.T) {
	// No identity env is consulted by either the raw client or the authority.
	t.Setenv("BOSS_AGENT_SESSION_ID", "")
	chat := func(role domain.AgentChatRole) *domain.CallerPrincipal {
		return &domain.CallerPrincipal{Kind: domain.CallerAgentChat, AgentSessionID: "chat-123", SessionID: "sess-123", Role: role}
	}
	for _, tc := range []struct {
		name string
		p    *domain.CallerPrincipal // nil: bossd has no caller authority
		// approves: the caller may approve and operator-merge.
		// operator: it may also accept a blocker and follow up notes.
		approves, operator bool
	}{
		{"operator", &domain.CallerPrincipal{Kind: domain.CallerOperator}, true, true},
		{"build chat", chat(domain.AgentChatRoleBuild), true, false},
		{"unknown-role chat", chat(domain.AgentChatRoleUnknown), true, false},
		{"daemon child", &domain.CallerPrincipal{Kind: domain.CallerDaemonChild}, false, false},
		{"unattested", &domain.CallerPrincipal{Kind: domain.CallerUnattested}, false, false},
		{"missing authority", nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newOperatorMergeHarness(t, headPin)
			a := &gateAuthority{}
			h.srv.callers = a
			if tc.p == nil {
				h.srv.callers = nil
			} else {
				a.principal = *tc.p
			}
			path := shortSocketPath(t)
			if err := h.srv.Listen(path); err != nil {
				t.Fatal(err)
			}
			done := safego.Go(h.srv.logger, func() { _ = h.srv.Serve() })
			defer func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second*5)
				defer cancel()
				_ = h.srv.Shutdown(ctx)
				<-done
			}()
			token, err := socketauth.ReadToken(path)
			if err != nil {
				t.Fatal(err)
			}
			client := clientFor(t, path, connect.WithInterceptors(socketauth.NewClientInterceptor(token)))
			if _, err := client.ListPlugins(context.Background(), connect.NewRequest(&pb.ListPluginsRequest{})); err != nil {
				t.Fatalf("ungated: %v", err)
			}
			if a.resolved.Load() != 0 {
				t.Fatal("ungated call resolved a principal")
			}
			_, err = clientFor(t, path).ApproveSessionPR(context.Background(), connect.NewRequest(&pb.ApproveSessionPRRequest{Id: "s1"}))
			if connect.CodeOf(err) != connect.CodeUnauthenticated || a.resolved.Load() != 0 {
				t.Fatalf("token must run first: %v", err)
			}

			_, err = client.AcceptSessionPRBlocker(context.Background(), connect.NewRequest(&pb.AcceptSessionPRBlockerRequest{Id: "s1", ExpectedHeadSha: headPin, BlockerId: "review:123456abcdef", Reason: "operator decision"}))
			assertCallerGateResult(t, tc.operator, err)
			_, err = client.FollowUpSessionPRNotes(context.Background(), connect.NewRequest(&pb.FollowUpSessionPRNotesRequest{Id: "s1", ShouldFollowUpAll: true}))
			assertCallerGateResult(t, tc.operator, err)
			if !tc.operator && h.verbs.builtCount != 0 {
				t.Fatal("a refused accept or follow-up reached the verify toolbox")
			}

			_, err = client.ApproveSessionPR(context.Background(), connect.NewRequest(&pb.ApproveSessionPRRequest{Id: "s1"}))
			assertCallerGateResult(t, tc.approves, err)
			_, err = client.OperatorMergeSession(context.Background(), connect.NewRequest(&pb.OperatorMergeSessionRequest{Id: "s1", ExpectedHeadSha: headPin, ShouldApprove: true}))
			assertCallerGateResult(t, tc.approves, err)
			if tc.approves && len(h.prov.mergeOpts) != 1 {
				t.Fatal("an approving caller did not merge")
			}
			if !tc.approves && (len(h.calls) != 0 || h.verbs.builtCount != 0 || len(h.prov.mergeOpts) != 0) {
				t.Fatalf("refused caller caused writes: %v", h.calls)
			}
		})
	}
}

func TestRefusalCoversEveryCapability(t *testing.T) {
	caps := domain.OperatorCapabilities()
	if len(caps) == 0 {
		t.Fatal("operator holds no capabilities")
	}
	for _, c := range caps {
		if _, ok := refusalByCapability[c]; !ok {
			t.Errorf("refusalByCapability missing entry for %s", c)
		}
		err := refusal(domain.CallerPrincipal{Kind: domain.CallerUnattested}, c)
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("refusal(%s) code = %v, want PermissionDenied", c, connect.CodeOf(err))
		}
	}
}

func assertCallerGateResult(t *testing.T, allowed bool, err error) {
	t.Helper()
	if allowed {
		if err != nil {
			t.Fatalf("allowed call refused: %v", err)
		}
		return
	}
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("want PermissionDenied: %v", err)
	}
}

func wireDeviceTrust(t *testing.T, h *operatorMergeHarness) (*viewerApprovalMemory, *credentialDeviceRPCSpy, string, string) {
	t.Helper()
	pinnedKey := make([]byte, 32)
	pinnedKey[0] = 1
	newKey := make([]byte, 32)
	newKey[0] = 2
	mem := &viewerApprovalMemory{entries: map[string]*domain.ViewerDeviceApproval{
		"viewer-pinned": {ViewerDeviceID: "viewer-pinned", PublicKey: pinnedKey, Label: "pinned"},
	}}
	requests := func(context.Context) ([]ViewerDeviceRequest, error) {
		return []ViewerDeviceRequest{{ViewerDeviceID: "viewer-new", PublicKey: newKey, Label: "pending"}}, nil
	}
	h.srv.viewerApprovals = NewViewerApprovals(mem, requests, nil, nil)

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	targetPub := make([]byte, 32)
	targetPub[0] = 7
	rpc := &credentialDeviceRPCSpy{devices: []*pb.AgentCredentialDevice{
		{DaemonId: "new", IdentityPublicKey: pub, DevicePublicKey: targetPub, Status: "pending"},
	}}
	h.srv.credentialDevices = NewCredentialDeviceService(CredentialDeviceConfig{
		DaemonID: "approver", IdentityKey: priv, Client: rpc,
	})
	return mem, rpc, streamseal.ViewerFingerprint("viewer-new", newKey), devicekey.Fingerprint(pub, targetPub)
}

func serveWithoutAuthority(t *testing.T, h *operatorMergeHarness) bossanovav1connect.DaemonServiceClient {
	t.Helper()
	h.srv.callers = nil
	path := shortSocketPath(t)
	if err := h.srv.Listen(path); err != nil {
		t.Fatal(err)
	}
	done := safego.Go(h.srv.logger, func() { _ = h.srv.Serve() })
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = h.srv.Shutdown(ctx)
		<-done
	})
	token, err := socketauth.ReadToken(path)
	if err != nil {
		t.Fatal(err)
	}
	return clientFor(t, path, connect.WithInterceptors(socketauth.NewClientInterceptor(token)))
}

func assertDeviceCallResult(t *testing.T, op string, allowed bool, p *domain.CallerPrincipal, err error) {
	t.Helper()
	if allowed {
		if err != nil {
			t.Fatalf("%s: allowed call refused: %v", op, err)
		}
		return
	}
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("%s: want PermissionDenied, got %v", op, err)
	}
	if p != nil && p.Kind == domain.CallerAgentChat && !strings.Contains(err.Error(), p.AgentSessionID) {
		t.Fatalf("%s: agent-chat refusal %q does not name %q", op, err.Error(), p.AgentSessionID)
	}
}

func assertViewerStoreState(t *testing.T, mem *viewerApprovalMemory, allowed bool) {
	t.Helper()
	if allowed {
		if mem.entries["viewer-new"] == nil || mem.entries["viewer-pinned"] != nil {
			t.Fatalf("operator viewer store state wrong: %#v", mem.entries)
		}
		return
	}
	if mem.entries["viewer-pinned"] == nil || mem.entries["viewer-new"] != nil {
		t.Fatalf("refused caller mutated viewer store: %#v", mem.entries)
	}
}

func TestDeviceTrustProceduresAreOperatorOnly(t *testing.T) {
	chat := func(role domain.AgentChatRole) *domain.CallerPrincipal {
		return &domain.CallerPrincipal{Kind: domain.CallerAgentChat, AgentSessionID: "chat-123", SessionID: "sess-123", Role: role}
	}
	for _, tc := range []struct {
		name    string
		p       *domain.CallerPrincipal
		allowed bool
	}{
		{"operator", &domain.CallerPrincipal{Kind: domain.CallerOperator}, true},
		{"build chat", chat(domain.AgentChatRoleBuild), false},
		{"coordinator chat", chat(domain.AgentChatRoleCoordinator), false},
		{"unknown-role chat", chat(domain.AgentChatRoleUnknown), false},
		{"daemon child", &domain.CallerPrincipal{Kind: domain.CallerDaemonChild}, false},
		{"unattested", &domain.CallerPrincipal{Kind: domain.CallerUnattested}, false},
		{"missing authority", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newOperatorMergeHarness(t, headPin)
			mem, rpc, viewerFP, credFP := wireDeviceTrust(t, h)
			var client bossanovav1connect.DaemonServiceClient
			if tc.p == nil {
				client = serveWithoutAuthority(t, h)
			} else {
				client = serveGated(t, h, *tc.p, nil)
			}
			ctx := context.Background()

			_, err := client.ApproveViewerDevice(ctx, connect.NewRequest(&pb.ApproveViewerDeviceRequest{ViewerDeviceId: "viewer-new", Fingerprint: viewerFP}))
			assertDeviceCallResult(t, "ApproveViewerDevice", tc.allowed, tc.p, err)

			_, err = client.RevokeViewerDevice(ctx, connect.NewRequest(&pb.RevokeViewerDeviceRequest{ViewerDeviceId: "viewer-pinned"}))
			assertDeviceCallResult(t, "RevokeViewerDevice", tc.allowed, tc.p, err)

			_, err = client.ApproveAgentCredentialDevice(ctx, connect.NewRequest(&pb.ApproveAgentCredentialDeviceRequest{DaemonId: "new", Fingerprint: credFP}))
			assertDeviceCallResult(t, "ApproveAgentCredentialDevice", tc.allowed, tc.p, err)

			_, err = client.RevokeAgentCredentialDevice(ctx, connect.NewRequest(&pb.RevokeAgentCredentialDeviceRequest{DaemonId: "pinned"}))
			assertDeviceCallResult(t, "RevokeAgentCredentialDevice", tc.allowed, tc.p, err)

			assertViewerStoreState(t, mem, tc.allowed)
			wantCount := 0
			if tc.allowed {
				wantCount = 1
			}
			if rpc.approvals != wantCount || rpc.revocations != wantCount {
				t.Fatalf("spy approvals=%d revocations=%d, want %d", rpc.approvals, rpc.revocations, wantCount)
			}
		})
	}
}

func TestDeviceTrustForwardedCallers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		origin  callerorigin.Assertion
		allowed bool
	}{
		{"operator", callerorigin.Assertion{Kind: callerorigin.KindOperator, Host: "laptop"}, true},
		{"agent chat", callerorigin.Assertion{Kind: callerorigin.KindAgentChat, AgentSessionID: "chat-remote", Host: "laptop"}, false},
		{"daemon child", callerorigin.Assertion{Kind: callerorigin.KindDaemonChild, Host: "laptop"}, false},
		{"unattested", callerorigin.Assertion{Kind: callerorigin.KindUnattested, Host: "laptop"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newOperatorMergeHarness(t, headPin)
			mem, _, viewerFP, _ := wireDeviceTrust(t, h)
			client := serveGated(t, h, sshdOperator, &tc.origin)
			ctx := context.Background()

			_, err := client.ApproveViewerDevice(ctx, connect.NewRequest(&pb.ApproveViewerDeviceRequest{ViewerDeviceId: "viewer-new", Fingerprint: viewerFP}))
			assertCallerGateResult(t, tc.allowed, err)

			_, err = client.RevokeViewerDevice(ctx, connect.NewRequest(&pb.RevokeViewerDeviceRequest{ViewerDeviceId: "viewer-pinned"}))
			assertCallerGateResult(t, tc.allowed, err)

			assertViewerStoreState(t, mem, tc.allowed)
		})
	}
}

func TestDeviceTrustGate_Sessions_AC268701_AC268702(t *testing.T) {
	t.Run("local", TestDeviceTrustProceduresAreOperatorOnly)
	t.Run("forwarded", TestDeviceTrustForwardedCallers)
}

func checkDeviceProcedureClassification(t *testing.T, path string, exempt map[string]string) bool {
	t.Helper()
	gated := callerCapabilities[path] == domain.CapabilityDeviceTrust
	reason, isExempt := exempt[path]
	if gated && isExempt {
		t.Errorf("%s is both gated and listed as an ungated exemption", path)
		return false
	}
	if !gated && !isExempt {
		t.Errorf("%s is neither gated with %s nor listed in ungatedDeviceProcedures", path, domain.CapabilityDeviceTrust)
		return false
	}
	if isExempt && strings.TrimSpace(reason) == "" {
		t.Errorf("%s exemption has an empty reason", path)
	}
	return gated
}

func TestEveryDeviceProcedureIsGatedOrExempt(t *testing.T) {
	service := pb.File_bossanova_v1_daemon_proto.Services().ByName("DaemonService")
	if service == nil {
		t.Fatal("DaemonService not found in daemon proto descriptor")
	}
	methods := service.Methods()
	if methods.Len() == 0 {
		t.Fatal("DaemonService descriptor yielded 0 methods")
	}
	ungatedDeviceProcedures := map[string]string{
		bossanovav1connect.DaemonServiceListRosterDevicesProcedure:                    "read-only verified roster",
		bossanovav1connect.DaemonServiceListDeviceJoinRequestsProcedure:               "read-only pending requests",
		bossanovav1connect.DaemonServiceGetDeviceJoinRequestProcedure:                 "read-only requester exchange status",
		bossanovav1connect.DaemonServiceRequestDeviceJoinProcedure:                    "requests approval only; cannot grant device trust",
		bossanovav1connect.DaemonServiceListViewerDevicesProcedure:                    "read-only; fingerprints are out-of-band display values, not secrets",
		bossanovav1connect.DaemonServiceGetViewerDeviceStatusProcedure:                "read-only daemon status",
		bossanovav1connect.DaemonServiceListAgentCredentialDevicesProcedure:           "read-only; fingerprints are out-of-band display values, not secrets",
		bossanovav1connect.DaemonServiceGetAgentCredentialDeviceStatusProcedure:       "read-only status used by agent diagnostics",
		bossanovav1connect.DaemonServiceRenewAgentCredentialDeviceEnrollmentProcedure: "requests pending enrollment only; cannot grant trust without approval",
	}
	allMethods := make(map[string]bool, methods.Len())
	gatedCount := 0
	for i := 0; i < methods.Len(); i++ {
		path := "/" + string(service.FullName()) + "/" + string(methods.Get(i).Name())
		allMethods[path] = true
		if !strings.Contains(string(methods.Get(i).Name()), "Device") {
			continue
		}
		if checkDeviceProcedureClassification(t, path, ungatedDeviceProcedures) {
			gatedCount++
		}
	}
	for path, reason := range ungatedDeviceProcedures {
		if !allMethods[path] {
			t.Errorf("stale ungatedDeviceProcedures entry %s is not a DaemonService method", path)
		}
		if strings.TrimSpace(reason) == "" {
			t.Errorf("ungatedDeviceProcedures entry %s has an empty reason", path)
		}
	}
	if gatedCount < 4 {
		t.Fatalf("only %d device procedures are gated with %s, want at least 4", gatedCount, domain.CapabilityDeviceTrust)
	}
}

// AnswerChat can answer a tool-permission prompt, so only the operator may
// call it on the local socket: one agent chat must not approve another's.
func TestAnswerChatIsOperatorOnly(t *testing.T) {
	for _, tc := range []struct {
		name    string
		p       domain.CallerPrincipal
		allowed bool
	}{
		{"operator", domain.CallerPrincipal{Kind: domain.CallerOperator}, true},
		{"coordinator chat", domain.CallerPrincipal{Kind: domain.CallerAgentChat, AgentSessionID: "chat-123", SessionID: "sess-123", Role: domain.AgentChatRoleCoordinator}, false},
		{"daemon child", domain.CallerPrincipal{Kind: domain.CallerDaemonChild}, false},
		{"unattested", domain.CallerPrincipal{Kind: domain.CallerUnattested}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := serveGated(t, newOperatorMergeHarness(t, headPin), tc.p, nil)
			_, err := client.AnswerChat(context.Background(), connect.NewRequest(&pb.AnswerChatRequest{
				AgentSessionId: "chat-other", QuestionId: "q1", Answer: &pb.AnswerChatRequest_OptionIndex{OptionIndex: 0},
			}))
			if refused := connect.CodeOf(err) == connect.CodePermissionDenied; refused == tc.allowed {
				t.Fatalf("allowed=%v, got %v", tc.allowed, err)
			}
		})
	}
}
