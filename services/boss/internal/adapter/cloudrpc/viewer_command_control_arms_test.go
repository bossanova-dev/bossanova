package cloudrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const webCommandArmsFixturePath = "../../../../../services/bosso/api/orchestrator/testdata/web-command-arms.json"

type webCommandArmFixtureRow struct {
	Method  string          `json:"method"`
	Request json.RawMessage `json:"request"`
	Arm     string          `json:"arm"`
	Command json.RawMessage `json:"command"`
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyStopSession(_ context.Context, req *connect.Request[pb.ProxyStopSessionRequest]) (*connect.Response[pb.ProxyStopSessionResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyStopSessionProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyStopSessionResponse{Session: &pb.Session{Id: req.Msg.GetId()}}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyDeleteNote(_ context.Context, req *connect.Request[pb.ProxyDeleteNoteRequest]) (*connect.Response[pb.ProxyDeleteNoteResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyDeleteNoteProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyDeleteNoteResponse{}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyWakeChat(_ context.Context, req *connect.Request[pb.ProxyWakeChatRequest]) (*connect.Response[pb.ProxyWakeChatResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyWakeChatProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyWakeChatResponse{Outcome: pb.WakeChatResult_OUTCOME_ALREADY_LIVE}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyRemoveRepo(_ context.Context, req *connect.Request[pb.ProxyRemoveRepoRequest]) (*connect.Response[pb.ProxyRemoveRepoResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyRemoveRepoProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyRemoveRepoResponse{}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyRunCronJobNow(_ context.Context, req *connect.Request[pb.ProxyRunCronJobNowRequest]) (*connect.Response[pb.ProxyRunCronJobNowResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyRunCronJobNowProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyRunCronJobNowResponse{Session: &pb.Session{Id: "sess-cron"}}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyDeleteCronJob(_ context.Context, req *connect.Request[pb.ProxyDeleteCronJobRequest]) (*connect.Response[pb.ProxyDeleteCronJobResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyDeleteCronJobProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyDeleteCronJobResponse{}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyMergeSession(_ context.Context, req *connect.Request[pb.ProxyMergeSessionRequest]) (*connect.Response[pb.ProxyMergeSessionResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyMergeSessionProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyMergeSessionResponse{Session: &pb.Session{Id: req.Msg.GetId()}}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyCreateSessionLabel(_ context.Context, req *connect.Request[pb.ProxyCreateSessionLabelRequest]) (*connect.Response[pb.ProxyCreateSessionLabelResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyCreateSessionLabelProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyCreateSessionLabelResponse{Label: &pb.SessionLabel{Id: "lbl-1", Name: req.Msg.GetName()}}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyEmptyTrash(_ context.Context, req *connect.Request[pb.ProxyEmptyTrashRequest]) (*connect.Response[pb.ProxyEmptyTrashResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyEmptyTrashProcedure, req.Header(), req.Msg)
	o.mu.Lock()
	fn := o.emptyTrashFn
	o.mu.Unlock()
	if fn != nil {
		resp, err := fn(req.Msg)
		if err != nil {
			return nil, err
		}
		return connect.NewResponse(resp), nil
	}
	return connect.NewResponse(&pb.ProxyEmptyTrashResponse{}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) callsFor(proc string) []recordedViewerCall {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []recordedViewerCall
	for _, c := range o.recorded {
		if c.procedure == proc {
			out = append(out, c)
		}
	}
	return out
}

func (f *cloudrpcFakeViewerSigner) signedCommand(t *testing.T, cmd *pb.OrchestratorCommand) recordedViewerSign {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.signed) - 1; i >= 0; i-- {
		if proto.Equal(f.signed[i].cmd, cmd) {
			return f.signed[i]
		}
	}
	t.Fatalf("fake signer never signed %v", cmd)
	return recordedViewerSign{}
}

// assertCronControlSigned checks a cron run-now or delete carries the control
// statement and the list_cron_jobs statement bosso's bound-token probe needs.
func assertCronControlSigned(t *testing.T, call recordedViewerCall, wantDaemonID string) {
	t.Helper()
	assertViewerStatements(t, call,
		wantViewerStatement{wantDaemonID, wireCommand(t, call)},
		wantViewerStatement{wantDaemonID, listCronJobsCommand()},
	)
}

func orchestratorProxyRequestTypes(t *testing.T) map[string]protoreflect.MessageType {
	t.Helper()
	service := pb.File_bossanova_v1_orchestrator_proto.Services().ByName("OrchestratorService")
	if service == nil {
		t.Fatal("OrchestratorService descriptor not found")
	}
	types := make(map[string]protoreflect.MessageType)
	for i := range service.Methods().Len() {
		m := service.Methods().Get(i)
		if !strings.HasPrefix(string(m.Name()), "Proxy") {
			continue
		}
		proc := "/" + string(service.FullName()) + "/" + string(m.Name())
		mt, err := protoregistry.GlobalTypes.FindMessageByName(m.Input().FullName())
		if err != nil {
			t.Fatalf("resolve input type for %s: %v", proc, err)
		}
		types[proc] = mt
	}
	return types
}

func TestViewerCommandControlFixtureParity_TerminalEncryption_AC296901(t *testing.T) {
	raw, err := os.ReadFile(webCommandArmsFixturePath)
	if err != nil {
		t.Fatalf("read shared web-command-arms fixture: %v", err)
	}
	var rows []webCommandArmFixtureRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("unmarshal web-command-arms fixture: %v", err)
	}

	reqTypes := orchestratorProxyRequestTypes(t)
	checked := make(map[string]int)

	for i, row := range rows {
		proc := "/bossanova.v1.OrchestratorService/" + row.Method
		decision, ok := viewerCommandDecisions[proc]
		if !ok || decision.builder == nil {
			continue
		}
		mt, ok := reqTypes[proc]
		if !ok {
			t.Fatalf("fixture row %d (%s): unknown procedure %s", i, row.Method, proc)
		}
		checked[proc]++
		t.Run(row.Method, func(t *testing.T) {
			req := mt.New().Interface()
			reqJSON := bytes.ReplaceAll(row.Request, []byte("{{actingUserId}}"), []byte("user-1"))
			if err := protojson.Unmarshal(reqJSON, req); err != nil {
				t.Fatalf("unmarshal request: %v", err)
			}
			want := &pb.OrchestratorCommand{}
			cmdJSON := bytes.ReplaceAll(row.Command, []byte("{{actingUserId}}"), []byte("user-1"))
			if err := protojson.Unmarshal(cmdJSON, want); err != nil {
				t.Fatalf("unmarshal expected command: %v", err)
			}
			got, ok := decision.builder(req)
			if !ok || got == nil {
				t.Fatalf("builder(%s) returned (%v, %v), want command", proc, got, ok)
			}
			got.CommandId = ""
			got.ViewerSignature = nil
			want.CommandId = ""
			want.ViewerSignature = nil
			if !proto.Equal(got, want) {
				t.Fatalf("builder(%s) mismatch:\ngot:  %v\nwant: %v", proc, got, want)
			}
		})
	}

	inScopeControl := []string{
		bossanovav1connect.OrchestratorServiceProxyStopSessionProcedure,
		bossanovav1connect.OrchestratorServiceProxyPauseSessionProcedure,
		bossanovav1connect.OrchestratorServiceProxyResumeSessionProcedure,
		bossanovav1connect.OrchestratorServiceProxyMergeSessionProcedure,
		bossanovav1connect.OrchestratorServiceProxyOperatorMergeSessionProcedure,
		bossanovav1connect.OrchestratorServiceProxyUpdateSessionProcedure,
		bossanovav1connect.OrchestratorServiceProxyCloseSessionProcedure,
		bossanovav1connect.OrchestratorServiceProxyResurrectSessionProcedure,
		bossanovav1connect.OrchestratorServiceProxyRemoveSessionProcedure,
		bossanovav1connect.OrchestratorServiceProxyRetrySessionProcedure,
		bossanovav1connect.OrchestratorServiceProxyLinkSessionPRProcedure,
		bossanovav1connect.OrchestratorServiceProxyDismissSessionAlertProcedure,
		bossanovav1connect.OrchestratorServiceProxyResumeSessionRunProcedure,
		bossanovav1connect.OrchestratorServiceProxyMarkDraftReadyProcedure,
		bossanovav1connect.OrchestratorServiceProxyDeleteChatProcedure,
		bossanovav1connect.OrchestratorServiceProxySwitchSessionAgentAccountProcedure,
		bossanovav1connect.OrchestratorServiceProxyRestoreChatProcedure,
		bossanovav1connect.OrchestratorServiceProxySetSessionLabelsProcedure,
		bossanovav1connect.OrchestratorServiceProxyGetSessionTimelineProcedure,
		bossanovav1connect.OrchestratorServiceProxyWakeChatProcedure,
		bossanovav1connect.OrchestratorServiceProxyUpdateChatTitleProcedure,
		bossanovav1connect.OrchestratorServiceProxyUpdateRepoProcedure,
		bossanovav1connect.OrchestratorServiceProxyRemoveRepoProcedure,
		bossanovav1connect.OrchestratorServiceProxyCreateSessionLabelProcedure,
		bossanovav1connect.OrchestratorServiceProxyUpdateSessionLabelProcedure,
		bossanovav1connect.OrchestratorServiceProxyDeleteSessionLabelProcedure,
		bossanovav1connect.OrchestratorServiceProxyEmptyTrashProcedure,
		bossanovav1connect.OrchestratorServiceProxyRunCronJobNowProcedure,
		bossanovav1connect.OrchestratorServiceProxyDeleteCronJobProcedure,
		bossanovav1connect.OrchestratorServiceProxyDeleteNoteProcedure,
		bossanovav1connect.OrchestratorServiceProxyCreateGitHubCallbackProcedure,
		bossanovav1connect.OrchestratorServiceProxyDeleteGitHubCallbackProcedure,
		bossanovav1connect.OrchestratorServiceProxyReportChatStatusProcedure,
	}
	for _, proc := range inScopeControl {
		if checked[proc] == 0 {
			t.Errorf("in-scope procedure %s has no row in %s", proc, webCommandArmsFixturePath)
		}
	}

	t.Run("ProxyMergeSession normalizes whitespace-wrapped uppercase pin and preserves invalid or empty pin", func(t *testing.T) {
		builder := viewerCommandDecisions[bossanovav1connect.OrchestratorServiceProxyMergeSessionProcedure].builder
		cases := []struct {
			name string
			in   string
			want string
		}{
			{name: "whitespace and uppercase", in: "  ABCDEF0123456789ABCDEF0123456789ABCDEF01\t\n", want: "abcdef0123456789abcdef0123456789abcdef01"},
			{name: "invalid pin signed as sent", in: "  not-a-sha  ", want: "  not-a-sha  "},
			{name: "empty pin stays empty", in: "", want: ""},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := builder(&pb.ProxyMergeSessionRequest{Id: "sess-1", ExpectedHeadSha: tc.in})
				if !ok {
					t.Fatal("builder returned ok=false")
				}
				want := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Merge{Merge: &pb.MergeSessionCommand{
					SessionId:       "sess-1",
					ExpectedHeadSha: tc.want,
				}}}
				if !proto.Equal(got, want) {
					t.Fatalf("got %v, want %v", got, want)
				}
			})
		}
	})
}

func TestViewerCommandSigningCoverage_TerminalEncryption_AC296902(t *testing.T) {
	reqTypes := orchestratorProxyRequestTypes(t)
	cmdOneof := (&pb.OrchestratorCommand{}).ProtoReflect().Descriptor().Oneofs().ByName("cmd")

	outOfScopeControl := map[string]bool{
		bossanovav1connect.OrchestratorServiceProxyReadChatFileProcedure:          true,
		bossanovav1connect.OrchestratorServiceProxyMoveSessionProcedure:           true,
		bossanovav1connect.OrchestratorServiceProxySendBackToRepairProcedure:      true,
		bossanovav1connect.OrchestratorServiceProxyRecordChatProcedure:            true,
		bossanovav1connect.OrchestratorServiceProxyStopChatProcedure:              true,
		bossanovav1connect.OrchestratorServiceProxyWithdrawHeldReplyProcedure:     true,
		bossanovav1connect.OrchestratorServiceProxyStartSessionServeProcedure:     true,
		bossanovav1connect.OrchestratorServiceProxyStopSessionServeProcedure:      true,
		bossanovav1connect.OrchestratorServiceProxyUpdateDaemonSettingsProcedure:  true,
		bossanovav1connect.OrchestratorServiceProxyRefreshAgentAccountProcedure:   true,
		bossanovav1connect.OrchestratorServiceProxyRemoveAgentAccountProcedure:    true,
		bossanovav1connect.OrchestratorServiceProxyTestAgentAccountProcedure:      true,
		bossanovav1connect.OrchestratorServiceProxyArchiveSessionProcedure:        true,
		bossanovav1connect.OrchestratorServiceProxyUpdateAgentAccountProcedure:    true,
		bossanovav1connect.OrchestratorServiceProxyCreateSessionProcedure:         true,
		bossanovav1connect.OrchestratorServiceProxyAddAgentAccountProcedure:       true,
		bossanovav1connect.OrchestratorServiceProxyAnswerChatQuestionProcedure:    true,
		bossanovav1connect.OrchestratorServiceProxySaveAgentProcedure:             true,
		bossanovav1connect.OrchestratorServiceProxyRemoveAgentProcedure:           true,
		bossanovav1connect.OrchestratorServiceProxyUpdateDaemonSoftwareProcedure:  true,
		bossanovav1connect.OrchestratorServiceProxyRunMergeOrderProcedure:         true,
		bossanovav1connect.OrchestratorServiceProxyRestartDaemonProcedure:         true,
		bossanovav1connect.OrchestratorServiceProxyStartAgentSignInProcedure:      true,
		bossanovav1connect.OrchestratorServiceProxySubmitAgentSignInCodeProcedure: true,
		bossanovav1connect.OrchestratorServiceProxyCancelAgentSignInProcedure:     true,
	}

	fleetOptionalObserve := map[string]bool{
		bossanovav1connect.OrchestratorServiceProxyListNotesProcedure:           true,
		bossanovav1connect.OrchestratorServiceProxyListGitHubCallbacksProcedure: true,
	}

	for proc, mt := range reqTypes {
		decision, ok := viewerCommandDecisions[proc]
		if !ok {
			t.Errorf("OrchestratorService procedure %s has no CLI signing decision", proc)
			continue
		}
		if decision.builder != nil {
			if decision.arm == "" {
				t.Errorf("%s: builder entry missing arm name", proc)
			}
			if decision.target == nil && !decision.fleetPairs {
				t.Errorf("%s: builder entry missing target resolver", proc)
			}
			if decision.unsignedReason != "" {
				t.Errorf("%s: builder entry must not set unsignedReason (%q)", proc, decision.unsignedReason)
			}
			zeroCmd, zeroOK := decision.builder(mt.New().Interface())
			if zeroOK {
				gotArm := zeroCmd.ProtoReflect().WhichOneof(cmdOneof)
				if gotArm == nil || gotArm.Name() != decision.arm {
					t.Errorf("%s: zero-request builder emitted arm %v, want %s", proc, gotArm, decision.arm)
				}
			} else if !fleetOptionalObserve[proc] {
				t.Errorf("%s: builder returned ok=false on zero request", proc)
			}

			populated := mt.New().Interface()
			populateAllProtoFields(populated.ProtoReflect(), 0)
			popCmd, popOK := decision.builder(populated)
			if !popOK || popCmd == nil {
				t.Errorf("%s: builder returned (%v, %v) on populated request", proc, popCmd, popOK)
				continue
			}
			gotArm := popCmd.ProtoReflect().WhichOneof(cmdOneof)
			if gotArm == nil || gotArm.Name() != decision.arm {
				t.Errorf("%s: populated-request builder emitted arm %v, want %s", proc, gotArm, decision.arm)
			}
			continue
		}

		if decision.unsignedReason == "" {
			t.Errorf("%s: unsigned entry missing reason", proc)
		}
		if decision.arm == "" {
			continue
		}
		armField := cmdOneof.Fields().ByName(decision.arm)
		if armField == nil {
			t.Errorf("%s: unsigned entry names unknown OrchestratorCommand arm %q", proc, decision.arm)
			continue
		}
		probe := &pb.OrchestratorCommand{}
		probe.ProtoReflect().Mutable(armField)
		access, classified := daemoncaps.OrchestratorCommandAccess(probe)
		if !classified {
			t.Errorf("%s: arm %s is not classified by daemoncaps.OrchestratorCommandAccess", proc, decision.arm)
			continue
		}
		if access == daemoncaps.AccessControl {
			if decision.unsignedReason != unsignedNotSentByCLI {
				t.Errorf("%s: unsigned AccessControl arm %s has reason %q, want %q", proc, decision.arm, decision.unsignedReason, unsignedNotSentByCLI)
			}
			if !outOfScopeControl[proc] {
				t.Errorf("%s: unsigned AccessControl arm %s is not in the out-of-scope list", proc, decision.arm)
			}
		}
	}

	for proc := range viewerCommandDecisions {
		if _, ok := reqTypes[proc]; !ok {
			t.Errorf("viewerCommandDecisions contains unknown or non-Proxy procedure %s", proc)
		}
	}
}

func TestViewerCommandControlTargetsSign_TerminalEncryption_AC296903(t *testing.T) {
	primaryChat := "agent-primary"
	newFixture := func() (*cloudrpcViewerCommandOrchestrator, *cloudrpcFakeViewerSigner, *RemoteClient) {
		server := &cloudrpcViewerCommandOrchestrator{
			sessions: []*pb.Session{
				{Id: "sess-1", OrganizationId: "org-1", DaemonId: "daemon-sess", AgentSessionId: &primaryChat},
			},
			repos: []*pb.AggregatedRepo{
				{
					OrganizationId: "org-1",
					Daemons: []*pb.DaemonRepoRef{
						{DaemonId: "daemon-repo", RepoId: "repo-1", DaemonHostname: "repo.local"},
					},
				},
			},
			cronJobs: []*pb.CronJobWithDaemon{
				{
					Job:            &pb.CronJob{Id: "cron-1", RepoId: "repo-1"},
					DaemonId:       "daemon-cron",
					DaemonHostname: "cron.local",
					OrganizationId: "org-1",
				},
			},
		}
		signer := &cloudrpcFakeViewerSigner{}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(signer)
		return server, signer, client
	}

	upperPin := "  ABCDEF0123456789ABCDEF0123456789ABCDEF01  "
	lowerPin := "abcdef0123456789abcdef0123456789abcdef01"

	cases := []struct {
		name          string
		procedure     string
		wantDaemonID  string
		wantCmd       *pb.OrchestratorCommand
		alsoSignsList bool
		invoke        func(*RemoteClient) error
	}{
		{
			name:         "session target (stop)",
			procedure:    bossanovav1connect.OrchestratorServiceProxyStopSessionProcedure,
			wantDaemonID: "daemon-sess",
			wantCmd:      &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sess-1"}}},
			invoke: func(c *RemoteClient) error {
				_, err := c.StopSession(t.Context(), "sess-1")
				return err
			},
		},
		{
			name:         "chat target (wake)",
			procedure:    bossanovav1connect.OrchestratorServiceProxyWakeChatProcedure,
			wantDaemonID: "daemon-sess",
			wantCmd:      &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_WakeChat{WakeChat: &pb.WakeChatCommand{AgentSessionId: primaryChat, ForceFresh: true}}},
			invoke: func(c *RemoteClient) error {
				_, err := c.WakeChat(t.Context(), "sess-1", primaryChat, true)
				return err
			},
		},
		{
			name:         "machine target (remove repo)",
			procedure:    bossanovav1connect.OrchestratorServiceProxyRemoveRepoProcedure,
			wantDaemonID: "daemon-repo",
			wantCmd:      &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_RemoveRepo{RemoveRepo: &pb.RemoveRepoCommand{RepoId: "repo-1", ShouldDiscardFiles: true}}},
			invoke: func(c *RemoteClient) error {
				return c.RemoveRepo(t.Context(), "repo-1", true)
			},
		},
		{
			name:          "cron target without daemon_id (run now)",
			procedure:     bossanovav1connect.OrchestratorServiceProxyRunCronJobNowProcedure,
			wantDaemonID:  "daemon-cron",
			wantCmd:       &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_RunCronJobNow{RunCronJobNow: &pb.RunCronJobNowCommand{Id: "cron-1"}}},
			alsoSignsList: true,
			invoke: func(c *RemoteClient) error {
				_, err := c.RunCronJobNow(t.Context(), "cron-1")
				return err
			},
		},
		{
			name:          "cron target without daemon_id (delete)",
			procedure:     bossanovav1connect.OrchestratorServiceProxyDeleteCronJobProcedure,
			wantDaemonID:  "daemon-cron",
			wantCmd:       &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_DeleteCronJob{DeleteCronJob: &pb.DeleteCronJobCommand{Id: "cron-1"}}},
			alsoSignsList: true,
			invoke: func(c *RemoteClient) error {
				return c.DeleteCronJob(t.Context(), "cron-1")
			},
		},
		{
			name:         "merge with whitespace-wrapped uppercase pin",
			procedure:    bossanovav1connect.OrchestratorServiceProxyMergeSessionProcedure,
			wantDaemonID: "daemon-sess",
			wantCmd:      &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Merge{Merge: &pb.MergeSessionCommand{SessionId: "sess-1", ExpectedHeadSha: lowerPin}}},
			invoke: func(c *RemoteClient) error {
				_, _, err := c.MergeSession(t.Context(), "sess-1", upperPin)
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, signer, client := newFixture()
			if err := tc.invoke(client); err != nil {
				t.Fatalf("invoke %s: %v", tc.procedure, err)
			}
			if got := server.callCount(tc.procedure); got != 1 {
				t.Fatalf("%s call count = %d, want 1", tc.procedure, got)
			}
			call := server.lastCall(t, tc.procedure)
			if tc.alsoSignsList {
				assertCronControlSigned(t, call, tc.wantDaemonID)
			} else {
				assertSignedMatchesWire(t, call, tc.wantDaemonID)
			}

			signed := signer.signedCommand(t, tc.wantCmd)
			if signed.daemonID != tc.wantDaemonID {
				t.Fatalf("signer daemon_id = %q, want %q", signed.daemonID, tc.wantDaemonID)
			}
			if !proto.Equal(signed.cmd, tc.wantCmd) {
				t.Fatalf("signer command mismatch:\ngot:  %v\nwant: %v", signed.cmd, tc.wantCmd)
			}
		})
	}
}

func TestViewerCommandResolvesChatsInArchivedSessions(t *testing.T) {
	archivedPrimary := "chat-archived-primary"
	livePrimary := "chat-live-primary"
	newFixture := func() (*cloudrpcViewerCommandOrchestrator, *RemoteClient) {
		server := &cloudrpcViewerCommandOrchestrator{
			sessions: []*pb.Session{
				{Id: "sess-live", OrganizationId: "org-1", DaemonId: "daemon-live", AgentSessionId: &livePrimary},
				{Id: "sess-old", OrganizationId: "org-1", DaemonId: "daemon-old", AgentSessionId: &archivedPrimary, ArchivedAt: timestamppb.Now()},
			},
			chatsBySession: map[string][]*pb.AgentChat{
				"sess-old": {{AgentSessionId: "chat-archived-secondary"}},
			},
		}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})
		return server, client
	}

	for _, chatID := range []string{archivedPrimary, "chat-archived-secondary"} {
		t.Run(chatID, func(t *testing.T) {
			server, client := newFixture()
			if _, err := client.WakeChat(t.Context(), "", chatID, false); err != nil {
				t.Fatalf("WakeChat(%s): %v", chatID, err)
			}
			assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyWakeChatProcedure), "daemon-old")
		})
	}
}

func TestViewerCommandBoundsArchivedChatScan(t *testing.T) {
	server := &cloudrpcViewerCommandOrchestrator{
		sessions: []*pb.Session{{Id: "sess-live", OrganizationId: "org-1", DaemonId: "daemon-live"}},
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range maxArchivedChatScanSessions + 5 {
		server.sessions = append(server.sessions, &pb.Session{
			Id:             fmt.Sprintf("sess-old-%02d", i),
			OrganizationId: "org-1",
			DaemonId:       "daemon-old",
			ArchivedAt:     timestamppb.New(base.Add(time.Duration(i) * time.Hour)),
		})
	}
	client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
	client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

	_, err := client.WakeChat(t.Context(), "", "chat-unknown", false)
	assertDeviceVerificationRefusal(t, err, cannotSealTarget)
	calls := server.callsFor(bossanovav1connect.OrchestratorServiceProxyListChatsProcedure)
	if len(calls) != 1+maxArchivedChatScanSessions {
		t.Fatalf("ProxyListChats calls = %d, want %d (live plus the newest archived)", len(calls), 1+maxArchivedChatScanSessions)
	}
	if got := calls[1].req.(*pb.ProxyListChatsRequest).GetSessionId(); got != fmt.Sprintf("sess-old-%02d", maxArchivedChatScanSessions+4) {
		t.Fatalf("first archived session scanned = %q, want the most recently archived", got)
	}
}

func assertDeviceVerificationRefusal(t *testing.T, err error, wantHost string) {
	t.Helper()
	if err == nil {
		t.Fatal("call succeeded, want FailedPrecondition refusal")
	}
	if got := connect.CodeOf(err); got != connect.CodeFailedPrecondition {
		t.Fatalf("connect.CodeOf(err) = %v, want %v", got, connect.CodeFailedPrecondition)
	}
	wantText := daemoncaps.DeviceVerificationRequiredText(wantHost)
	var rpcMsg interface{ RPCMessage() string }
	if !errors.As(err, &rpcMsg) {
		t.Fatalf("error does not implement RPCMessage(): %T", err)
	}
	if got := rpcMsg.RPCMessage(); got != wantText {
		t.Fatalf("RPCMessage() = %q, want %q", got, wantText)
	}
	if got := rpcerr.Message(err); got != wantText {
		t.Fatalf("rpcerr.Message(err) = %q, want %q", got, wantText)
	}
}

func TestViewerCommandControlRefusal_TerminalEncryption_AC296904(t *testing.T) {
	newServer := func() *cloudrpcViewerCommandOrchestrator {
		return &cloudrpcViewerCommandOrchestrator{
			sessions: []*pb.Session{
				{Id: "sess-1", OrganizationId: "org-1", DaemonId: "daemon-sess"},
			},
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-sess", Hostname: "workstation.local", Online: true},
			},
			cronJobs: []*pb.CronJobWithDaemon{
				{Job: &pb.CronJob{Id: "cron-known"}, DaemonId: "daemon-sess", DaemonHostname: "workstation.local"},
			},
		}
	}

	refusalCases := []struct {
		name      string
		procedure string
		signer    localViewerCommandSigner
		wantHost  string
		invoke    func(*RemoteClient) error
	}{
		{
			name:      "no local daemon",
			procedure: bossanovav1connect.OrchestratorServiceProxyStopSessionProcedure,
			signer:    &lazyViewerCommandSigner{dial: func() localViewerCommandSigner { return nil }},
			wantHost:  "daemon-sess",
			invoke: func(c *RemoteClient) error {
				_, err := c.StopSession(t.Context(), "sess-1")
				return err
			},
		},
		{
			name:      "signer error (FailedPrecondition)",
			procedure: bossanovav1connect.OrchestratorServiceProxyStopSessionProcedure,
			signer:    &cloudrpcFakeViewerSigner{err: connect.NewError(connect.CodeFailedPrecondition, errors.New("not enrolled"))},
			wantHost:  "daemon-sess",
			invoke: func(c *RemoteClient) error {
				_, err := c.StopSession(t.Context(), "sess-1")
				return err
			},
		},
		{
			name:      "signer error (Unavailable)",
			procedure: bossanovav1connect.OrchestratorServiceProxyStopSessionProcedure,
			signer:    &cloudrpcFakeViewerSigner{err: connect.NewError(connect.CodeUnavailable, errors.New("daemon down"))},
			wantHost:  "daemon-sess",
			invoke: func(c *RemoteClient) error {
				_, err := c.StopSession(t.Context(), "sess-1")
				return err
			},
		},
		{
			name:      "cron run lookup finds no daemon",
			procedure: bossanovav1connect.OrchestratorServiceProxyRunCronJobNowProcedure,
			signer:    &cloudrpcFakeViewerSigner{},
			wantHost:  cannotSealTarget,
			invoke: func(c *RemoteClient) error {
				_, err := c.RunCronJobNow(t.Context(), "cron-missing")
				return err
			},
		},
		{
			name:      "cron delete lookup finds no daemon",
			procedure: bossanovav1connect.OrchestratorServiceProxyDeleteCronJobProcedure,
			signer:    &cloudrpcFakeViewerSigner{},
			wantHost:  cannotSealTarget,
			invoke: func(c *RemoteClient) error {
				return c.DeleteCronJob(t.Context(), "cron-missing")
			},
		},
		{
			name:      "session lookup finds no daemon",
			procedure: bossanovav1connect.OrchestratorServiceProxyStopSessionProcedure,
			signer:    &cloudrpcFakeViewerSigner{},
			wantHost:  cannotSealTarget,
			invoke: func(c *RemoteClient) error {
				_, err := c.StopSession(t.Context(), "sess-missing")
				return err
			},
		},
	}

	for _, tc := range refusalCases {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer()
			client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
			client.useViewerCommandSigner(tc.signer)

			err := tc.invoke(client)
			assertDeviceVerificationRefusal(t, err, tc.wantHost)
			if got := server.callCount(tc.procedure); got != 0 {
				t.Fatalf("orchestrator received %d %s calls despite signing refusal, want 0", got, tc.procedure)
			}
		})
	}

	t.Run("session lookup RPC failure is returned instead of a refusal", func(t *testing.T) {
		server := newServer()
		server.getSessionErr = connect.NewError(connect.CodeUnauthenticated, errors.New("token expired"))
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		_, err := client.StopSession(t.Context(), "sess-uncached")
		if got := connect.CodeOf(err); got != connect.CodeUnauthenticated {
			t.Fatalf("connect.CodeOf(err) = %v (%v), want %v", got, err, connect.CodeUnauthenticated)
		}
		if got := server.callCount(bossanovav1connect.OrchestratorServiceProxyStopSessionProcedure); got != 0 {
			t.Fatalf("orchestrator received %d ProxyStopSession calls after a failed lookup, want 0", got)
		}
	})

	t.Run("unresolved call to another cloud goes out unsigned", func(t *testing.T) {
		server := newServer()
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{err: viewerOriginMismatchError(t)})

		if _, err := client.StopSession(t.Context(), "sess-missing"); err != nil {
			t.Fatalf("StopSession: %v", err)
		}
		call := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyStopSessionProcedure)
		if len(call.headers) != 0 {
			t.Fatalf("foreign-cloud StopSession sent headers %v, want none", call.headers)
		}
	})

	t.Run("call to another cloud goes out unsigned even when its lookup fails", func(t *testing.T) {
		server := newServer()
		server.getSessionErr = connect.NewError(connect.CodePermissionDenied, errors.New("sessions:read required"))
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{err: viewerOriginMismatchError(t)})

		if _, err := client.StopSession(t.Context(), "sess-uncached"); err != nil {
			t.Fatalf("StopSession: %v", err)
		}
		if call := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyStopSessionProcedure); len(call.headers) != 0 {
			t.Fatalf("foreign-cloud StopSession sent headers %v, want none", call.headers)
		}
	})

	t.Run("note delete with blank repo_id goes out unsigned for bosso to reject", func(t *testing.T) {
		server := newServer()
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		if err := client.DeleteNote(t.Context(), " ", "note-1"); err != nil {
			t.Fatalf("DeleteNote: %v", err)
		}
		call := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyDeleteNoteProcedure)
		if len(call.headers) != 0 {
			t.Fatalf("blank-repo DeleteNote sent headers %v, want none", call.headers)
		}
	})

	t.Run("nested cron lookup reports its ListDaemons failure", func(t *testing.T) {
		server := newServer()
		server.cronJobs = nil
		server.listDaemonsErr = connect.NewError(connect.CodeUnauthenticated, errors.New("token expired"))
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		err := client.DeleteCronJob(t.Context(), "cron-unknown")
		if got := connect.CodeOf(err); got != connect.CodeUnauthenticated {
			t.Fatalf("connect.CodeOf(err) = %v (%v), want %v", got, err, connect.CodeUnauthenticated)
		}
		if got := server.callCount(bossanovav1connect.OrchestratorServiceProxyDeleteCronJobProcedure); got != 0 {
			t.Fatalf("orchestrator received %d ProxyDeleteCronJob calls after a failed lookup, want 0", got)
		}
	})

	t.Run("label create with no daemon_id goes out unsigned and unchanged", func(t *testing.T) {
		server := newServer()
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		lbl, err := client.CreateSessionLabel(t.Context(), &pb.CreateSessionLabelRequest{
			Name:        "urgent",
			Color:       "#ff0000",
			Description: "needs attention",
		})
		if err != nil {
			t.Fatalf("CreateSessionLabel: %v", err)
		}
		if lbl.GetName() != "urgent" {
			t.Fatalf("label name = %q, want urgent", lbl.GetName())
		}
		call := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyCreateSessionLabelProcedure)
		if len(call.headers) != 0 {
			t.Fatalf("unaddressed CreateSessionLabel sent headers %v, want none", call.headers)
		}
		wire := call.req.(*pb.ProxyCreateSessionLabelRequest)
		if wire.GetDaemonId() != "" || wire.GetName() != "urgent" || wire.GetColor() != "#ff0000" || wire.GetDescription() != "needs attention" {
			t.Fatalf("wire request altered: %v", wire)
		}
	})
}

func TestRemoteEmptyTrashFanOut_TerminalEncryption_AC296905(t *testing.T) {
	cutoff := timestamppb.New(time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC))

	t.Run("fans out per daemon with signatures and sums deleted counts", func(t *testing.T) {
		server := &cloudrpcViewerCommandOrchestrator{
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-a", Hostname: "alpha.local", Online: true, OrganizationId: "org-1"},
				{DaemonId: "daemon-b", Hostname: "beta.local", Online: true, OrganizationId: "org-2"},
			},
			emptyTrashFn: func(req *pb.ProxyEmptyTrashRequest) (*pb.ProxyEmptyTrashResponse, error) {
				switch req.GetDaemonId() {
				case "daemon-a":
					return &pb.ProxyEmptyTrashResponse{DeletedCount: 2}, nil
				case "daemon-b":
					return &pb.ProxyEmptyTrashResponse{DeletedCount: 5}, nil
				default:
					return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("unexpected daemon"))
				}
			},
		}
		signer := &cloudrpcFakeViewerSigner{}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(signer)

		deleted, err := client.EmptyTrash(t.Context(), &pb.EmptyTrashRequest{OlderThan: cutoff})
		if err != nil {
			t.Fatalf("EmptyTrash: %v", err)
		}
		if deleted != 7 {
			t.Fatalf("deleted = %d, want 7", deleted)
		}
		calls := server.callsFor(bossanovav1connect.OrchestratorServiceProxyEmptyTrashProcedure)
		if len(calls) != 2 {
			t.Fatalf("ProxyEmptyTrash calls = %d, want 2", len(calls))
		}
		wantDaemons := []string{"daemon-a", "daemon-b"}
		for i, wantDaemon := range wantDaemons {
			wire := calls[i].req.(*pb.ProxyEmptyTrashRequest)
			if wire.DaemonId == nil || wire.GetDaemonId() != wantDaemon {
				t.Fatalf("call %d daemon_id = %v, want %q", i, wire.DaemonId, wantDaemon)
			}
			if !proto.Equal(wire.GetOlderThan(), cutoff) {
				t.Fatalf("call %d older_than = %v, want %v", i, wire.GetOlderThan(), cutoff)
			}
			assertSignedMatchesWire(t, calls[i], wantDaemon)
		}
	})

	t.Run("partial failure returns sum of successful daemons", func(t *testing.T) {
		server := &cloudrpcViewerCommandOrchestrator{
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-a", Hostname: "alpha.local", Online: true},
				{DaemonId: "daemon-b", Hostname: "beta.local", Online: true},
			},
			emptyTrashFn: func(req *pb.ProxyEmptyTrashRequest) (*pb.ProxyEmptyTrashResponse, error) {
				if req.GetDaemonId() == "daemon-a" {
					return nil, connect.NewError(connect.CodeUnavailable, errors.New("offline"))
				}
				return &pb.ProxyEmptyTrashResponse{DeletedCount: 3}, nil
			},
		}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		deleted, err := client.EmptyTrash(t.Context(), &pb.EmptyTrashRequest{})
		if err != nil {
			t.Fatalf("EmptyTrash partial failure returned error: %v", err)
		}
		if deleted != 3 {
			t.Fatalf("deleted = %d, want 3", deleted)
		}
	})

	t.Run("returns first error when every daemon fails", func(t *testing.T) {
		server := &cloudrpcViewerCommandOrchestrator{
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-a", Hostname: "alpha.local", Online: true},
				{DaemonId: "daemon-b", Hostname: "beta.local", Online: true},
			},
			emptyTrashFn: func(req *pb.ProxyEmptyTrashRequest) (*pb.ProxyEmptyTrashResponse, error) {
				if req.GetDaemonId() == "daemon-a" {
					return nil, connect.NewError(connect.CodeAborted, errors.New("first failure"))
				}
				return nil, connect.NewError(connect.CodeUnavailable, errors.New("second failure"))
			},
		}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		deleted, err := client.EmptyTrash(t.Context(), &pb.EmptyTrashRequest{})
		if err == nil {
			t.Fatal("EmptyTrash succeeded when every daemon failed")
		}
		if deleted != 0 {
			t.Fatalf("deleted = %d, want 0", deleted)
		}
		if connect.CodeOf(err) != connect.CodeAborted {
			t.Fatalf("code = %v, want %v", connect.CodeOf(err), connect.CodeAborted)
		}
		if got := rpcerr.Message(err); got != "first failure" {
			t.Fatalf("rpcerr.Message(err) = %q, want %q", got, "first failure")
		}
	})

	t.Run("returns first signing refusal when no daemon can be signed", func(t *testing.T) {
		server := &cloudrpcViewerCommandOrchestrator{
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-a", Hostname: "alpha.local", Online: true},
				{DaemonId: "daemon-b", Hostname: "beta.local", Online: true},
			},
		}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&lazyViewerCommandSigner{dial: func() localViewerCommandSigner { return nil }})

		deleted, err := client.EmptyTrash(t.Context(), &pb.EmptyTrashRequest{})
		if deleted != 0 {
			t.Fatalf("deleted = %d, want 0", deleted)
		}
		assertDeviceVerificationRefusal(t, err, "alpha.local")
		if got := server.callCount(bossanovav1connect.OrchestratorServiceProxyEmptyTrashProcedure); got != 0 {
			t.Fatalf("orchestrator received %d ProxyEmptyTrash calls despite refusal, want 0", got)
		}
	})

	t.Run("returns 0 with no error when there are no daemons", func(t *testing.T) {
		server := &cloudrpcViewerCommandOrchestrator{}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		deleted, err := client.EmptyTrash(t.Context(), &pb.EmptyTrashRequest{})
		if err != nil {
			t.Fatalf("EmptyTrash with no daemons: %v", err)
		}
		if deleted != 0 {
			t.Fatalf("deleted = %d, want 0", deleted)
		}
		if got := server.callCount(bossanovav1connect.OrchestratorServiceProxyEmptyTrashProcedure); got != 0 {
			t.Fatalf("orchestrator received %d ProxyEmptyTrash calls with no daemons, want 0", got)
		}
	})

	t.Run("skips offline, blank, duplicate, and whitespace-variant daemons before signing", func(t *testing.T) {
		server := &cloudrpcViewerCommandOrchestrator{
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-a", Hostname: "alpha.local", Online: false},
				{DaemonId: "daemon-offline", Hostname: "offline.local", Online: false},
				{DaemonId: "   ", Hostname: "blank.local", Online: true},
				{DaemonId: " daemon-a ", Hostname: "alpha.local", Online: true},
				{DaemonId: "daemon-a", Hostname: "alpha.local", Online: true},
				{DaemonId: "daemon-a\t", Hostname: "alpha.local", Online: true},
				{DaemonId: "daemon-b", Hostname: "beta.local", Online: true},
			},
			emptyTrashFn: func(req *pb.ProxyEmptyTrashRequest) (*pb.ProxyEmptyTrashResponse, error) {
				switch req.GetDaemonId() {
				case "daemon-a":
					return &pb.ProxyEmptyTrashResponse{DeletedCount: 2}, nil
				case "daemon-b":
					return &pb.ProxyEmptyTrashResponse{DeletedCount: 4}, nil
				default:
					return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unexpected daemon %q", req.GetDaemonId()))
				}
			},
		}
		signer := &cloudrpcFakeViewerSigner{}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(signer)

		deleted, err := client.EmptyTrash(t.Context(), &pb.EmptyTrashRequest{})
		if err != nil {
			t.Fatalf("EmptyTrash: %v", err)
		}
		if deleted != 6 {
			t.Fatalf("deleted = %d, want 6", deleted)
		}
		calls := server.callsFor(bossanovav1connect.OrchestratorServiceProxyEmptyTrashProcedure)
		if len(calls) != 2 {
			t.Fatalf("ProxyEmptyTrash calls = %d, want 2", len(calls))
		}
		wantDaemons := []string{"daemon-a", "daemon-b"}
		for i, wantDaemon := range wantDaemons {
			wire := calls[i].req.(*pb.ProxyEmptyTrashRequest)
			if wire.GetDaemonId() != wantDaemon {
				t.Fatalf("call %d daemon_id = %q, want %q", i, wire.GetDaemonId(), wantDaemon)
			}
			assertSignedMatchesWire(t, calls[i], wantDaemon)
		}
		signer.mu.Lock()
		signCalls := signer.calls
		signer.mu.Unlock()
		if signCalls != 2 {
			t.Fatalf("signer called %d times, want 2", signCalls)
		}
	})

	t.Run("returns 0 without signing when every daemon is offline", func(t *testing.T) {
		server := &cloudrpcViewerCommandOrchestrator{
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-a", Hostname: "alpha.local", Online: false},
				{DaemonId: "daemon-b", Hostname: "beta.local", Online: false},
			},
		}
		signer := &cloudrpcFakeViewerSigner{}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(signer)

		deleted, err := client.EmptyTrash(t.Context(), &pb.EmptyTrashRequest{})
		if err != nil {
			t.Fatalf("EmptyTrash with only offline daemons: %v", err)
		}
		if deleted != 0 {
			t.Fatalf("deleted = %d, want 0", deleted)
		}
		if got := server.callCount(bossanovav1connect.OrchestratorServiceProxyEmptyTrashProcedure); got != 0 {
			t.Fatalf("orchestrator received %d ProxyEmptyTrash calls, want 0", got)
		}
		signer.mu.Lock()
		signCalls := signer.calls
		signer.mu.Unlock()
		if signCalls != 0 {
			t.Fatalf("signer called %d times, want 0", signCalls)
		}
	})

	t.Run("more than 32 distinct online daemons refuses before signing", func(t *testing.T) {
		daemons := make([]*pb.DaemonInfo, 0, maxViewerCommandSignatures+1)
		for i := range maxViewerCommandSignatures + 1 {
			daemons = append(daemons, &pb.DaemonInfo{
				DaemonId: fmt.Sprintf("daemon-%02d", i),
				Online:   true,
			})
		}
		server := &cloudrpcViewerCommandOrchestrator{daemons: daemons}
		signer := &cloudrpcFakeViewerSigner{}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(signer)

		deleted, err := client.EmptyTrash(t.Context(), &pb.EmptyTrashRequest{})
		if code := connect.CodeOf(err); code != connect.CodeFailedPrecondition {
			t.Fatalf("EmptyTrash code = %v (err %v), want %v", code, err, connect.CodeFailedPrecondition)
		}
		if got := rpcerr.Message(err); got != viewerCommandTooManyTargetsMessage {
			t.Fatalf("rpcerr.Message(err) = %q, want %q", got, viewerCommandTooManyTargetsMessage)
		}
		if deleted != 0 {
			t.Fatalf("deleted = %d, want 0", deleted)
		}
		if got := server.callCount(bossanovav1connect.OrchestratorServiceProxyEmptyTrashProcedure); got != 0 {
			t.Fatalf("orchestrator received %d ProxyEmptyTrash calls, want 0", got)
		}
		signer.mu.Lock()
		signCalls := signer.calls
		signer.mu.Unlock()
		if signCalls != 0 {
			t.Fatalf("signer called %d times, want 0", signCalls)
		}
	})

	t.Run("exactly 32 distinct online daemons succeed despite offline and duplicate entries", func(t *testing.T) {
		daemons := make([]*pb.DaemonInfo, 0, maxViewerCommandSignatures+4)
		for i := range maxViewerCommandSignatures {
			daemons = append(daemons, &pb.DaemonInfo{
				DaemonId: fmt.Sprintf("daemon-%02d", i),
				Online:   true,
			})
		}
		daemons = append(daemons,
			&pb.DaemonInfo{DaemonId: " daemon-00 ", Online: true},
			&pb.DaemonInfo{DaemonId: "daemon-01", Online: true},
			&pb.DaemonInfo{DaemonId: "daemon-offline", Online: false},
			&pb.DaemonInfo{DaemonId: "  ", Online: true},
		)
		server := &cloudrpcViewerCommandOrchestrator{
			daemons: daemons,
			emptyTrashFn: func(_ *pb.ProxyEmptyTrashRequest) (*pb.ProxyEmptyTrashResponse, error) {
				return &pb.ProxyEmptyTrashResponse{DeletedCount: 1}, nil
			},
		}
		signer := &cloudrpcFakeViewerSigner{}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(signer)

		deleted, err := client.EmptyTrash(t.Context(), &pb.EmptyTrashRequest{})
		if err != nil {
			t.Fatalf("EmptyTrash at cap: %v", err)
		}
		if deleted != maxViewerCommandSignatures {
			t.Fatalf("deleted = %d, want %d", deleted, maxViewerCommandSignatures)
		}
		if got := server.callCount(bossanovav1connect.OrchestratorServiceProxyEmptyTrashProcedure); got != maxViewerCommandSignatures {
			t.Fatalf("ProxyEmptyTrash calls = %d, want %d", got, maxViewerCommandSignatures)
		}
		signer.mu.Lock()
		signCalls := signer.calls
		signer.mu.Unlock()
		if signCalls != maxViewerCommandSignatures {
			t.Fatalf("signer called %d times, want %d", signCalls, maxViewerCommandSignatures)
		}
	})
}

func TestViewerCommandSignsProxyListCronJobsForFleetResolution(t *testing.T) {
	newServer := func() *cloudrpcViewerCommandOrchestrator {
		return &cloudrpcViewerCommandOrchestrator{
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-a", Hostname: "alpha.local", Online: true, OrganizationId: "org-1"},
				{DaemonId: "daemon-b", Hostname: "beta.local", Online: true, OrganizationId: "org-2"},
			},
			cronJobs: []*pb.CronJobWithDaemon{
				{Job: &pb.CronJob{Id: "cron-a", RepoId: "repo-a"}, DaemonId: "daemon-a", DaemonHostname: "alpha.local", OrganizationId: "org-1"},
				{Job: &pb.CronJob{Id: "cron-b", RepoId: "repo-b"}, DaemonId: "daemon-b", DaemonHostname: "beta.local", OrganizationId: "org-2"},
			},
			requireSignedCronList: true,
		}
	}

	t.Run("signs ProxyListCronJobs per own daemon for direct list calls", func(t *testing.T) {
		server := newServer()
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		jobs, err := client.ListCronJobs(t.Context(), "")
		if err != nil {
			t.Fatalf("ListCronJobs: %v", err)
		}
		if len(jobs) != 2 {
			t.Fatalf("got %d jobs, want 2", len(jobs))
		}
		call := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyListCronJobsProcedure)
		if len(call.headers) != 1 {
			t.Fatalf("ProxyListCronJobs header count = %d, want 1", len(call.headers))
		}
		if parts := strings.Split(call.headers[0], ","); len(parts) != 2 {
			t.Fatalf("ProxyListCronJobs comma-separated signature count = %d, want 2", len(parts))
		}
	})

	t.Run("resolves daemon-less RunCronJobNow and DeleteCronJob on cold cache against encryption-required daemons", func(t *testing.T) {
		cases := []struct {
			name         string
			procedure    string
			wantDaemonID string
			invoke       func(*RemoteClient) error
		}{
			{
				name:         "RunCronJobNow",
				procedure:    bossanovav1connect.OrchestratorServiceProxyRunCronJobNowProcedure,
				wantDaemonID: "daemon-a",
				invoke: func(c *RemoteClient) error {
					_, err := c.RunCronJobNow(t.Context(), "cron-a")
					return err
				},
			},
			{
				name:         "DeleteCronJob",
				procedure:    bossanovav1connect.OrchestratorServiceProxyDeleteCronJobProcedure,
				wantDaemonID: "daemon-b",
				invoke: func(c *RemoteClient) error {
					return c.DeleteCronJob(t.Context(), "cron-b")
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				server := newServer()
				client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
				client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

				if err := tc.invoke(client); err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
				assertCronControlSigned(t, server.lastCall(t, tc.procedure), tc.wantDaemonID)
			})
		}
	})
}

func TestViewerCommandPopulatesResolvedCronDaemonID(t *testing.T) {
	newFixture := func() (*cloudrpcViewerCommandOrchestrator, *RemoteClient) {
		server := &cloudrpcViewerCommandOrchestrator{
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-cron", Hostname: "cron.local", Online: true, OrganizationId: "org-1"},
			},
			repos: []*pb.AggregatedRepo{
				{
					OrganizationId: "org-1",
					Daemons: []*pb.DaemonRepoRef{
						{DaemonId: "daemon-cron", RepoId: "repo-1", DaemonHostname: "cron.local"},
					},
				},
			},
			cronJobs: []*pb.CronJobWithDaemon{
				{Job: &pb.CronJob{Id: "cron-1", RepoId: "repo-1"}, DaemonId: "daemon-cron", DaemonHostname: "cron.local", OrganizationId: "org-1"},
			},
			requireSignedCronList: true,
		}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useSealedKeys(anyOrgSealingKeys{key: readySealingKey})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})
		return server, client
	}

	t.Run("sets resolved daemon_id on daemon-less RunCronJobNow and DeleteCronJob", func(t *testing.T) {
		cases := []struct {
			name       string
			procedure  string
			invoke     func(*RemoteClient) error
			wireDaemon func(proto.Message) string
			wantDaemon string
		}{
			{
				name:      "RunCronJobNow",
				procedure: bossanovav1connect.OrchestratorServiceProxyRunCronJobNowProcedure,
				invoke: func(c *RemoteClient) error {
					_, err := c.RunCronJobNow(t.Context(), "cron-1")
					return err
				},
				wireDaemon: func(m proto.Message) string { return m.(*pb.ProxyRunCronJobNowRequest).GetDaemonId() },
				wantDaemon: "daemon-cron",
			},
			{
				name:      "DeleteCronJob",
				procedure: bossanovav1connect.OrchestratorServiceProxyDeleteCronJobProcedure,
				invoke: func(c *RemoteClient) error {
					return c.DeleteCronJob(t.Context(), "cron-1")
				},
				wireDaemon: func(m proto.Message) string { return m.(*pb.ProxyDeleteCronJobRequest).GetDaemonId() },
				wantDaemon: "daemon-cron",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				server, client := newFixture()
				if err := tc.invoke(client); err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
				call := server.lastCall(t, tc.procedure)
				if got := tc.wireDaemon(call.req); got != tc.wantDaemon {
					t.Fatalf("%s wire daemon_id = %q, want %q", tc.name, got, tc.wantDaemon)
				}
				assertCronControlSigned(t, call, tc.wantDaemon)
			})
		}
	})

	t.Run("preserves explicit daemon_id", func(t *testing.T) {
		server, client := newFixture()
		if err := client.DeleteCronJobOn(t.Context(), "daemon-explicit", "cron-1"); err != nil {
			t.Fatalf("DeleteCronJobOn: %v", err)
		}
		call := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyDeleteCronJobProcedure)
		if got := call.req.(*pb.ProxyDeleteCronJobRequest).GetDaemonId(); got != "daemon-explicit" {
			t.Fatalf("wire daemon_id = %q, want %q", got, "daemon-explicit")
		}
		assertCronControlSigned(t, call, "daemon-explicit")
	})

	t.Run("leaves daemon_id empty on foreign-cloud unsigned pass-through", func(t *testing.T) {
		server := &cloudrpcViewerCommandOrchestrator{
			cronJobs: []*pb.CronJobWithDaemon{
				{Job: &pb.CronJob{Id: "cron-1", RepoId: "repo-1"}, DaemonId: "daemon-cron", DaemonHostname: "cron.local", OrganizationId: "org-1"},
			},
		}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{err: viewerOriginMismatchError(t)})

		if _, err := client.RunCronJobNow(t.Context(), "cron-1"); err != nil {
			t.Fatalf("RunCronJobNow: %v", err)
		}
		call := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyRunCronJobNowProcedure)
		if got := call.req.(*pb.ProxyRunCronJobNowRequest).GetDaemonId(); got != "" {
			t.Fatalf("foreign-cloud wire daemon_id = %q, want empty", got)
		}
		if len(call.headers) != 0 {
			t.Fatalf("foreign-cloud sent headers %v, want none", call.headers)
		}
	})
}
