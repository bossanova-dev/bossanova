package cloudrpc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"google.golang.org/protobuf/proto"
)

type sealedCronOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	job *pb.CronJob
}

func (s sealedCronOrchestrator) ProxyGetCronJob(context.Context, *connect.Request[pb.ProxyGetCronJobRequest]) (*connect.Response[pb.ProxyGetCronJobResponse], error) {
	return connect.NewResponse(&pb.ProxyGetCronJobResponse{CronJob: proto.CloneOf(s.job)}), nil
}

func (s sealedCronOrchestrator) ProxyListCronJobs(context.Context, *connect.Request[pb.ProxyListCronJobsRequest]) (*connect.Response[pb.ProxyListCronJobsResponse], error) {
	return connect.NewResponse(&pb.ProxyListCronJobsResponse{Jobs: []*pb.CronJobWithDaemon{{DaemonId: "daemon-1", Job: proto.CloneOf(s.job)}}}), nil
}

func (s sealedCronOrchestrator) ProxyCreateCronJob(context.Context, *connect.Request[pb.ProxyCreateCronJobRequest]) (*connect.Response[pb.ProxyCreateCronJobResponse], error) {
	return connect.NewResponse(&pb.ProxyCreateCronJobResponse{Job: proto.CloneOf(s.job)}), nil
}

func (s sealedCronOrchestrator) ProxyUpdateCronJob(context.Context, *connect.Request[pb.ProxyUpdateCronJobRequest]) (*connect.Response[pb.ProxyUpdateCronJobResponse], error) {
	return connect.NewResponse(&pb.ProxyUpdateCronJobResponse{Job: proto.CloneOf(s.job)}), nil
}

type sealedCronFixture struct {
	Key, Response       []byte
	Prompt, GateCommand string
}

func serveSealedCronJob(t *testing.T) (sealedCronFixture, string) {
	t.Helper()
	raw, err := os.ReadFile("../../../../../lib/bossalib/kit/envelope/testdata/sealed-cron-job.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture sealedCronFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	var response pb.ProxyGetCronJobResponse
	if err := proto.Unmarshal(fixture.Response, &response); err != nil {
		t.Fatal(err)
	}
	job := response.GetCronJob()
	if job.GetSealedBody() == nil || job.GetPrompt() != "" || job.GetGateCommand() != "" {
		t.Fatalf("wire cron job fixture not sealed: %v", job)
	}
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(sealedCronOrchestrator{job: job})
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return fixture, server.URL
}

func sealedCronReads(t *testing.T, client *RemoteClient) map[string]func() (*pb.CronJob, error) {
	t.Helper()
	prompt := "/boss-build"
	return map[string]func() (*pb.CronJob, error){
		"get": func() (*pb.CronJob, error) { return client.GetCronJob(t.Context(), "cron-fixture") },
		"list": func() (*pb.CronJob, error) {
			jobs, err := client.ListCronJobs(t.Context(), "")
			if err != nil || len(jobs) != 1 {
				return nil, err
			}
			return jobs[0], nil
		},
		"list with daemon": func() (*pb.CronJob, error) {
			entries, err := client.ListCronJobsWithDaemon(t.Context(), "org-fixture")
			if err != nil || len(entries) != 1 {
				return nil, err
			}
			return entries[0].GetJob(), nil
		},
		"create": func() (*pb.CronJob, error) {
			return client.CreateCronJobOn(t.Context(), "daemon-1", &pb.CreateCronJobRequest{RepoId: "repo-fixture", Name: "Nightly sweep", Prompt: prompt, Schedule: "@daily"})
		},
		"update": func() (*pb.CronJob, error) {
			return client.UpdateCronJobOn(t.Context(), "daemon-1", &pb.UpdateCronJobRequest{Id: "cron-fixture", Prompt: &prompt})
		},
	}
}

func TestRemoteOpensSealedCronJob_ScheduledJobs_AC293703(t *testing.T) {
	fixture, url := serveSealedCronJob(t)
	client := NewRemote(url, "token", nil)
	readySealing{org: "org-fixture", key: fixture.Key, repos: []string{"repo-fixture"}, crons: []string{"cron-fixture"}}.install(client)
	for name, read := range sealedCronReads(t, client) {
		t.Run(name, func(t *testing.T) {
			job, err := read()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if job.GetPrompt() != fixture.Prompt || job.GetGateCommand() != fixture.GateCommand || job.GetSealedBody() != nil {
				t.Fatalf("%s returned %v, want the opened job", name, job)
			}
		})
	}
}

func TestRemoteSealedCronJobWithoutKey_ScheduledJobs_AC293703(t *testing.T) {
	fixture, url := serveSealedCronJob(t)
	const wantErr = "cron job Nightly sweep is end-to-end encrypted; verify this device in Security settings to read it"
	for name, read := range sealedCronReads(t, NewRemote(url, "token", nil)) {
		t.Run(name, func(t *testing.T) {
			job, err := read()
			if name == "create" || name == "update" {
				if job != nil {
					t.Fatalf("%s returned %v, want a refusal before sending", name, job)
				}
				assertCannotSeal(t, err, errNoKeySource)
				return
			}
			if job != nil {
				t.Fatalf("%s returned %v, want nil", name, job)
			}
			if connect.CodeOf(err) != connect.CodeFailedPrecondition || rpcerr.KindOf(err) != rpcerr.FailedPrecondition {
				t.Fatalf("%s err = %v (code %v), want FailedPrecondition", name, err, connect.CodeOf(err))
			}
			if !strings.Contains(err.Error(), wantErr) || strings.Contains(err.Error(), fixture.Prompt) {
				t.Fatalf("%s err = %q, want %q without the prompt", name, err.Error(), wantErr)
			}
		})
	}
}
