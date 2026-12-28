package server

import (
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestCronJobLimitsRoundTrip(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	allow := pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_ALLOW_CONCURRENT.Enum()
	create := func(policy *pb.CronJobConcurrencyPolicy) (*pb.CronJob, error) {
		resp, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
			RepoId: repoID, Name: "build", Prompt: "p", Schedule: "@hourly", ConcurrencyPolicy: policy,
			MaxConcurrentRunCount: 3, ShouldRespectSystemLoad: true,
		}))
		if err != nil {
			return nil, err
		}
		return resp.Msg.GetCronJob(), nil
	}

	// A limit under skip would silently never apply.
	if _, err := create(nil); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("limit under skip: %v, want InvalidArgument", err)
	}
	job, err := create(allow)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if stored := mustGetCronJob(t, srv, job.GetId()); stored.GetMaxConcurrentRunCount() != 3 || !stored.GetShouldRespectSystemLoad() {
		t.Fatalf("stored limits = %d, %v; want 3, true", stored.GetMaxConcurrentRunCount(), stored.GetShouldRespectSystemLoad())
	}

	name, noLimit, off := "renamed", int32(0), false
	if _, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: job.GetId(), Name: &name})); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if stored := mustGetCronJob(t, srv, job.GetId()); stored.GetMaxConcurrentRunCount() != 3 || !stored.GetShouldRespectSystemLoad() {
		t.Fatal("an update that omits the limits changed them")
	}
	if _, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: job.GetId(), MaxConcurrentRunCount: &noLimit, ShouldRespectSystemLoad: &off})); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if stored := mustGetCronJob(t, srv, job.GetId()); stored.GetMaxConcurrentRunCount() != 0 || stored.GetShouldRespectSystemLoad() {
		t.Fatal("the limits were not cleared")
	}
}
