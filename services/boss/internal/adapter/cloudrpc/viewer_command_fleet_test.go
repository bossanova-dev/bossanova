package cloudrpc

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"google.golang.org/protobuf/proto"
)

func (o *cloudrpcViewerCommandOrchestrator) ProxyGetCronJob(_ context.Context, req *connect.Request[pb.ProxyGetCronJobRequest]) (*connect.Response[pb.ProxyGetCronJobResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyGetCronJobProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyGetCronJobResponse{CronJob: &pb.CronJob{Id: req.Msg.GetId()}}), nil
}

func decodeViewerToken(t *testing.T, procedure, token string) *pb.ViewerCommandStatement {
	t.Helper()
	wire, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatalf("%s: decode header base64: %v", procedure, err)
	}
	sig := &pb.ViewerCommandSignature{}
	if err := proto.Unmarshal(wire, sig); err != nil {
		t.Fatalf("%s: unmarshal ViewerCommandSignature: %v", procedure, err)
	}
	if len(sig.GetSignature()) == 0 {
		t.Fatalf("%s: token carries no signature", procedure)
	}
	stmt := &pb.ViewerCommandStatement{}
	if err := proto.Unmarshal(sig.GetStatement(), stmt); err != nil {
		t.Fatalf("%s: unmarshal ViewerCommandStatement: %v", procedure, err)
	}
	return stmt
}

func decodeViewerStatements(t *testing.T, call recordedViewerCall) []*pb.ViewerCommandStatement {
	t.Helper()
	if len(call.headers) != 1 {
		t.Fatalf("%s: got %d %s header values, want 1", call.procedure, len(call.headers), viewerCommandHeader)
	}
	tokens := strings.Split(call.headers[0], ",")
	out := make([]*pb.ViewerCommandStatement, 0, len(tokens))
	for _, token := range tokens {
		out = append(out, decodeViewerToken(t, call.procedure, token))
	}
	return out
}

func firstViewerToken(call recordedViewerCall) recordedViewerCall {
	if len(call.headers) == 1 {
		call.headers = []string{strings.Split(call.headers[0], ",")[0]}
	}
	return call
}

type wantViewerStatement struct {
	daemonID string
	cmd      *pb.OrchestratorCommand
}

func assertViewerStatements(t *testing.T, call recordedViewerCall, want ...wantViewerStatement) {
	t.Helper()
	got := decodeViewerStatements(t, call)
	if len(got) != len(want) {
		t.Fatalf("%s: got %d statements %v, want %d", call.procedure, len(got), statementDaemons(got), len(want))
	}
	for i, w := range want {
		if got[i].GetDaemonId() != w.daemonID {
			t.Fatalf("%s: statement %d daemon_id = %q, want %q (all: %v)", call.procedure, i, got[i].GetDaemonId(), w.daemonID, statementDaemons(got))
		}
		if !proto.Equal(got[i].GetCommand(), w.cmd) {
			t.Fatalf("%s: statement %d command:\ngot:  %v\nwant: %v", call.procedure, i, got[i].GetCommand(), w.cmd)
		}
	}
}

func assertViewerStatementDaemons(t *testing.T, call recordedViewerCall, wantDaemons ...string) {
	t.Helper()
	cmd := wireCommand(t, call)
	want := make([]wantViewerStatement, 0, len(wantDaemons))
	for _, id := range wantDaemons {
		want = append(want, wantViewerStatement{daemonID: id, cmd: cmd})
	}
	assertViewerStatements(t, call, want...)
}

func statementDaemons(stmts []*pb.ViewerCommandStatement) []string {
	out := make([]string, 0, len(stmts))
	for _, s := range stmts {
		out = append(out, s.GetDaemonId())
	}
	return out
}

func wireCommand(t *testing.T, call recordedViewerCall) *pb.OrchestratorCommand {
	t.Helper()
	decision, ok := viewerCommandDecisions[call.procedure]
	if !ok || decision.builder == nil {
		t.Fatalf("missing builder for %q", call.procedure)
	}
	cmd, ok := decision.builder(call.req)
	if !ok {
		t.Fatalf("builder(%s) returned ok == false for wire request %v", call.procedure, call.req)
	}
	return cmd
}

func TestViewerCommandFleetBuilders_TerminalEncryption_AC298203(t *testing.T) {
	listCron := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListCronJobs{ListCronJobs: &pb.ListCronJobsCommand{}}}
	cases := []struct {
		name      string
		procedure string
		req       proto.Message
		want      *pb.OrchestratorCommand
	}{
		{
			name:      "ProxyListCronJobs without organization_id",
			procedure: bossanovav1connect.OrchestratorServiceProxyListCronJobsProcedure,
			req:       &pb.ProxyListCronJobsRequest{},
			want:      listCron,
		},
		{
			name:      "ProxyListCronJobs with organization_id",
			procedure: bossanovav1connect.OrchestratorServiceProxyListCronJobsProcedure,
			req:       &pb.ProxyListCronJobsRequest{OrganizationId: proto.String("org-2")},
			want:      listCron,
		},
		{
			name:      "ProxyGetCronJob",
			procedure: bossanovav1connect.OrchestratorServiceProxyGetCronJobProcedure,
			req:       &pb.ProxyGetCronJobRequest{Id: "cron-7", OrganizationId: proto.String("org-2")},
			want:      &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_GetCronJob{GetCronJob: &pb.GetCronJobCommand{Id: "cron-7"}}},
		},
		{
			name:      "ProxyListNotes with unset repo_id",
			procedure: bossanovav1connect.OrchestratorServiceProxyListNotesProcedure,
			req: &pb.ProxyListNotesRequest{
				SessionId:      proto.String("sess-1"),
				ChatId:         proto.String("chat-1"),
				Tags:           []string{"a", "b"},
				Search:         proto.String("needle"),
				Limit:          7,
				OrganizationId: proto.String("org-1"),
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListNotes{ListNotes: &pb.ListNotesCommand{
				SessionId: proto.String("sess-1"),
				ChatId:    proto.String("chat-1"),
				Tags:      []string{"a", "b"},
				Search:    proto.String("needle"),
				Limit:     7,
			}}},
		},
		{
			name:      "ProxyListGitHubCallbacks with unset target_chat_id",
			procedure: bossanovav1connect.OrchestratorServiceProxyListGitHubCallbacksProcedure,
			req: &pb.ProxyListGitHubCallbacksRequest{
				RepoOwner: proto.String("acme"), RepoName: proto.String("app"), PrNumber: proto.Int32(3),
				Trigger: proto.String("ci_pass"), State: proto.String("active"), OrganizationId: proto.String("org-1"),
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListGithubCallbacks{ListGithubCallbacks: &pb.ListGitHubCallbacksCommand{
				RepoOwner: proto.String("acme"), RepoName: proto.String("app"), PrNumber: proto.Int32(3),
				Trigger: proto.String("ci_pass"), State: proto.String("active"),
			}}},
		},
		{
			name:      "ProxyListGitHubCallbacks with empty target_chat_id",
			procedure: bossanovav1connect.OrchestratorServiceProxyListGitHubCallbacksProcedure,
			req:       &pb.ProxyListGitHubCallbacksRequest{TargetChatId: proto.String(""), State: proto.String("active")},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListGithubCallbacks{ListGithubCallbacks: &pb.ListGitHubCallbacksCommand{
				TargetChatId: proto.String(""), State: proto.String("active"),
			}}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision, ok := viewerCommandDecisions[tc.procedure]
			if !ok || decision.builder == nil {
				t.Fatalf("missing builder for %q", tc.procedure)
			}
			got, ok := decision.builder(tc.req)
			if !ok {
				t.Fatalf("builder(%s) ok = false, want the fleet command", tc.procedure)
			}
			if !proto.Equal(got, tc.want) {
				t.Fatalf("builder(%s):\ngot:  %v\nwant: %v", tc.procedure, got, tc.want)
			}
		})
	}

	t.Run("a set-but-blank repo_id stays unsigned", func(t *testing.T) {
		if cmd, ok := buildListNotesCommand(&pb.ProxyListNotesRequest{RepoId: proto.String("  ")}); ok || cmd != nil {
			t.Fatalf("buildListNotesCommand(blank repo_id) = (%v, %v), want (nil, false)", cmd, ok)
		}
	})
}

func newFleetFixture() *cloudrpcViewerCommandOrchestrator {
	return &cloudrpcViewerCommandOrchestrator{
		repos: []*pb.AggregatedRepo{
			{
				OrganizationId: "org-1",
				Daemons: []*pb.DaemonRepoRef{
					{DaemonId: "daemon-b", RepoId: "repo-shared", DaemonHostname: "studio.local"},
					{DaemonId: "daemon-a", RepoId: "repo-shared", DaemonHostname: "macbook.local"},
					{DaemonId: "daemon-peer", RepoId: "repo-shared", DaemonHostname: "teammate.local"},
				},
			},
		},
		daemons: []*pb.DaemonInfo{
			{DaemonId: "daemon-b", Hostname: "studio.local", Online: true, OrganizationId: "org-2"},
			{DaemonId: "daemon-a", Hostname: "macbook.local", Online: true, OrganizationId: "org-1"},
			{DaemonId: "daemon-a", Hostname: "macbook.local", Online: true, OrganizationId: "org-2"},
			{DaemonId: "daemon-off", Hostname: "attic.local", Online: false, OrganizationId: "org-1"},
		},
		cronJobs: []*pb.CronJobWithDaemon{
			{Job: &pb.CronJob{Id: "cron-1", RepoId: "repo-shared"}, DaemonId: "daemon-b", DaemonHostname: "studio.local", OrganizationId: "org-2"},
		},
	}
}

func newSignedFleetClient(t *testing.T, server *cloudrpcViewerCommandOrchestrator, signer localViewerCommandSigner) *RemoteClient {
	t.Helper()
	client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
	client.useSealedKeys(anyOrgSealingKeys{key: readySealingKey})
	client.useViewerCommandSigner(signer)
	return client
}

func TestViewerCommandSignerSignsEachFleetDaemon_TerminalEncryption_AC298204(t *testing.T) {
	fleetReads := []struct {
		name      string
		procedure string
		call      func(*testing.T, *RemoteClient) error
	}{
		{"ListCronJobs", bossanovav1connect.OrchestratorServiceProxyListCronJobsProcedure, func(t *testing.T, c *RemoteClient) error {
			_, err := c.ListCronJobs(t.Context(), "")
			return err
		}},
		{"ListCronJobsWithDaemon in an organization", bossanovav1connect.OrchestratorServiceProxyListCronJobsProcedure, func(t *testing.T, c *RemoteClient) error {
			_, err := c.ListCronJobsWithDaemon(t.Context(), "org-1")
			return err
		}},
		{"GetCronJob", bossanovav1connect.OrchestratorServiceProxyGetCronJobProcedure, func(t *testing.T, c *RemoteClient) error {
			_, err := c.GetCronJob(t.Context(), "cron-1")
			return err
		}},
		{"ListNotes without repo_id", bossanovav1connect.OrchestratorServiceProxyListNotesProcedure, func(t *testing.T, c *RemoteClient) error {
			_, err := c.ListNotes(t.Context(), &pb.ListNotesRequest{Search: proto.String("needle"), Limit: 5})
			return err
		}},
		{"ListGitHubCallbacks without target_chat_id", bossanovav1connect.OrchestratorServiceProxyListGitHubCallbacksProcedure, func(t *testing.T, c *RemoteClient) error {
			_, err := c.ListGitHubCallbacks(t.Context(), &pb.ListGitHubCallbacksRequest{RepoOwner: proto.String("acme")})
			return err
		}},
		{"ListGitHubCallbacks with empty target_chat_id", bossanovav1connect.OrchestratorServiceProxyListGitHubCallbacksProcedure, func(t *testing.T, c *RemoteClient) error {
			_, err := c.ListGitHubCallbacks(t.Context(), &pb.ListGitHubCallbacksRequest{TargetChatId: proto.String("")})
			return err
		}},
	}
	for _, read := range fleetReads {
		t.Run(read.name+" carries one value per own online daemon", func(t *testing.T) {
			server := newFleetFixture()
			client := newSignedFleetClient(t, server, &cloudrpcFakeViewerSigner{})
			if err := read.call(t, client); err != nil {
				t.Fatalf("%s: %v", read.name, err)
			}
			assertViewerStatementDaemons(t, server.lastCall(t, read.procedure), "daemon-a", "daemon-b")
		})
		t.Run(read.name+" carries no header with no online daemon", func(t *testing.T) {
			server := newFleetFixture()
			for _, d := range server.daemons {
				d.Online = false
			}
			client := newSignedFleetClient(t, server, &cloudrpcFakeViewerSigner{})
			if err := read.call(t, client); err != nil {
				t.Fatalf("%s: %v", read.name, err)
			}
			if got := server.lastCall(t, read.procedure).headers; len(got) != 0 {
				t.Fatalf("%s with no online daemon sent headers %v, want none", read.name, got)
			}
		})
	}

	t.Run("cron update by id signs the update and get_cron_job for every own online daemon", func(t *testing.T) {
		server := newFleetFixture()
		client := newSignedFleetClient(t, server, &cloudrpcFakeViewerSigner{})
		if _, err := client.UpdateCronJob(t.Context(), &pb.UpdateCronJobRequest{Id: "cron-1", Prompt: proto.String("new prompt")}); err != nil {
			t.Fatalf("UpdateCronJob: %v", err)
		}
		call := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateCronJobProcedure)
		getCron := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_GetCronJob{GetCronJob: &pb.GetCronJobCommand{Id: "cron-1"}}}
		assertViewerStatements(t, call,
			wantViewerStatement{"daemon-b", wireCommand(t, call)},
			wantViewerStatement{"daemon-a", getCron},
			wantViewerStatement{"daemon-b", getCron},
		)
		assertViewerStatementDaemons(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyListCronJobsProcedure), "daemon-a", "daemon-b")
	})

	t.Run("cron update with daemon_id signs the update and one list_cron_jobs for that daemon", func(t *testing.T) {
		server := newFleetFixture()
		client := newSignedFleetClient(t, server, &cloudrpcFakeViewerSigner{})
		if _, err := client.UpdateCronJobOn(t.Context(), "daemon-b", &pb.UpdateCronJobRequest{Id: "cron-1", Prompt: proto.String("p")}); err != nil {
			t.Fatalf("UpdateCronJobOn: %v", err)
		}
		call := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateCronJobProcedure)
		assertViewerStatements(t, call,
			wantViewerStatement{"daemon-b", wireCommand(t, call)},
			wantViewerStatement{"daemon-b", &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListCronJobs{ListCronJobs: &pb.ListCronJobsCommand{}}}},
		)
	})

	t.Run("a repo note on a repo with two own holders carries one value per holder", func(t *testing.T) {
		server := newFleetFixture()
		client := newSignedFleetClient(t, server, &cloudrpcFakeViewerSigner{})
		if _, err := client.GetNote(t.Context(), "repo-shared", "note-1"); err != nil {
			t.Fatalf("GetNote: %v", err)
		}
		assertViewerStatementDaemons(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyGetNoteProcedure), "daemon-a", "daemon-b")
		if _, err := client.ListNotes(t.Context(), &pb.ListNotesRequest{RepoId: proto.String(" repo-shared ")}); err != nil {
			t.Fatalf("ListNotes(repo): %v", err)
		}
		assertViewerStatementDaemons(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyListNotesProcedure), "daemon-a", "daemon-b")
		if _, err := client.UpdateNote(t.Context(), "repo-shared", &pb.UpdateNoteRequest{Id: "note-1", Body: proto.String("edited")}); err != nil {
			t.Fatalf("UpdateNote: %v", err)
		}
		assertViewerStatementDaemons(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure), "daemon-a", "daemon-b")
		if err := client.DeleteNote(t.Context(), "repo-shared", "note-1"); err != nil {
			t.Fatalf("DeleteNote: %v", err)
		}
		assertViewerStatementDaemons(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyDeleteNoteProcedure), "daemon-a", "daemon-b")
	})

	t.Run("a set-but-blank repo_id carries no header", func(t *testing.T) {
		server := newFleetFixture()
		client := newSignedFleetClient(t, server, &cloudrpcFakeViewerSigner{})
		if _, err := client.ListNotes(t.Context(), &pb.ListNotesRequest{RepoId: proto.String("   ")}); err != nil {
			t.Fatalf("ListNotes(blank): %v", err)
		}
		if got := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyListNotesProcedure).headers; len(got) != 0 {
			t.Fatalf("blank repo_id sent headers %v, want none", got)
		}
	})
}

func TestViewerCommandSignerRefusesPartialFleet_TerminalEncryption_AC298205(t *testing.T) {
	t.Run("signing failure for one daemon refuses the whole read", func(t *testing.T) {
		server := newFleetFixture()
		signer := &cloudrpcFakeViewerSigner{}
		fallback := &cloudrpcFakeViewerSigner{}
		signer.override = func(req *pb.SignViewerCommandRequest) (*pb.SignViewerCommandResponse, error) {
			if req.GetDaemonId() == "daemon-b" {
				return nil, connect.NewError(connect.CodeUnavailable, errors.New("daemon-b key unavailable"))
			}
			return fallback.SignViewerCommand(context.Background(), req)
		}
		client := newSignedFleetClient(t, server, signer)
		_, err := client.ListNotes(t.Context(), &pb.ListNotesRequest{})
		if code := connect.CodeOf(err); code != connect.CodeFailedPrecondition {
			t.Fatalf("ListNotes code = %v (err %v), want %v", code, err, connect.CodeFailedPrecondition)
		}
		if n := server.callCount(bossanovav1connect.OrchestratorServiceProxyListNotesProcedure); n != 0 {
			t.Fatalf("server received %d ProxyListNotes requests, want 0", n)
		}
	})

	t.Run("more than 32 targets refuses before signing", func(t *testing.T) {
		server := newFleetFixture()
		server.daemons = nil
		for i := range maxViewerCommandSignatures + 1 {
			server.daemons = append(server.daemons, &pb.DaemonInfo{DaemonId: fmt.Sprintf("daemon-%02d", i), Online: true})
		}
		signer := &cloudrpcFakeViewerSigner{}
		client := newSignedFleetClient(t, server, signer)
		_, err := client.ListCronJobs(t.Context(), "")
		if code := connect.CodeOf(err); code != connect.CodeFailedPrecondition {
			t.Fatalf("ListCronJobs code = %v (err %v), want %v", code, err, connect.CodeFailedPrecondition)
		}
		if n := server.callCount(bossanovav1connect.OrchestratorServiceProxyListCronJobsProcedure); n != 0 {
			t.Fatalf("server received %d ProxyListCronJobs requests, want 0", n)
		}
		signer.mu.Lock()
		calls := signer.calls
		signer.mu.Unlock()
		if calls != 0 {
			t.Fatalf("signer called %d times, want 0", calls)
		}
	})

	t.Run("exactly 32 targets are all signed", func(t *testing.T) {
		server := newFleetFixture()
		server.daemons = nil
		var want []string
		for i := range maxViewerCommandSignatures {
			id := fmt.Sprintf("daemon-%02d", i)
			want = append(want, id)
			server.daemons = append(server.daemons, &pb.DaemonInfo{DaemonId: id, Online: true})
		}
		slices.Sort(want)
		client := newSignedFleetClient(t, server, &cloudrpcFakeViewerSigner{})
		if _, err := client.ListCronJobs(t.Context(), ""); err != nil {
			t.Fatalf("ListCronJobs: %v", err)
		}
		assertViewerStatementDaemons(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyListCronJobsProcedure), want...)
	})
}
