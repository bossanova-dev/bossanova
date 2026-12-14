package cloudrpc

import (
	"fmt"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func requireOpenedCronJobs(jobs ...*pb.CronJob) error {
	for _, job := range jobs {
		if job.GetSealedBody() != nil {
			return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("cron job %s is end-to-end encrypted; verify this device in Security settings to read it", job.GetName()))
		}
	}
	return nil
}

func cronJobsOf(entries []*pb.CronJobWithDaemon) []*pb.CronJob {
	jobs := make([]*pb.CronJob, 0, len(entries))
	for _, entry := range entries {
		jobs = append(jobs, entry.GetJob())
	}
	return jobs
}
