package server

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/recurser/bossd/internal/domain"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossalib/models"
)

// cronPhases returns the jobs with a fire that is due but has not started its
// run yet, and what each is doing. Nil when no scheduler is wired.
func (s *Server) cronPhases() map[string]pb.CronJobStatus {
	if s.cronScheduler == nil {
		return nil
	}
	phases := map[string]pb.CronJobStatus{}
	for id := range s.cronScheduler.WaitingJobIDs() {
		phases[id] = pb.CronJobStatus_CRON_JOB_STATUS_WAITING_FOR_SYSTEM
	}
	for id := range s.cronScheduler.GatingJobIDs() {
		phases[id] = pb.CronJobStatus_CRON_JOB_STATUS_GATING
	}
	return phases
}

// validCronManagedBy accepts the empty string (an unmarked, hand-made job),
// "boss-defaults" (seeded at repository registration), or
// "boss-project:<slug>". bossd stores the marker and never acts on it; the
// shape is checked here rather than by a column CHECK so the slug rule is not
// frozen into SQLite.
func validCronManagedBy(v string) error {
	if !projectconfig.ValidCronManagedBy(v) {
		return fmt.Errorf("invalid managed_by %q: want empty, %q, or %s<slug>", v, projectconfig.DefaultsMarker, projectconfig.MarkerPrefix)
	}
	return nil
}

// CreateCronJob registers a new scheduled prompt and adds it to the live
// scheduler when enabled. The schedule is validated by the scheduler's parser
// when AddJob runs; an invalid expression is reported as InvalidArgument and
// the row is rolled back.
func (s *Server) CreateCronJob(ctx context.Context, req *connect.Request[pb.CreateCronJobRequest]) (*connect.Response[pb.CreateCronJobResponse], error) {
	msg := req.Msg
	targetChatID := strings.TrimSpace(msg.TargetChatId)
	if strings.TrimSpace(msg.RepoId) == "" && targetChatID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("repo_id is required"))
	}
	if strings.TrimSpace(msg.Name) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("name is required"))
	}
	if strings.TrimSpace(msg.Prompt) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("prompt is required"))
	}
	if strings.TrimSpace(msg.Schedule) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("schedule is required"))
	}
	agentName := strings.TrimSpace(msg.AgentName)
	if err := s.validateExplicitAgentName(agentName); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	model := strings.TrimSpace(msg.Model)
	if err := s.validateModel(model); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	// Absent or UNSPECIFIED resolves to skip, today's overlap suppression.
	concurrencyPolicy, policySet, err := cronConcurrencyPolicyFromProto(msg.ConcurrencyPolicy)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if !policySet {
		concurrencyPolicy = models.CronJobConcurrencyPolicySkip
	}
	if err := validCronManagedBy(msg.ManagedBy); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := validCronRunLimit(msg.MaxConcurrentRunCount, concurrencyPolicy); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	repoID, err := s.cronCreateTarget(ctx, msg.RepoId, targetChatID, concurrencyPolicy)
	if err != nil {
		return nil, err
	}
	// Resolve a blank agent the same way CreateSession does, so a cron job
	// created with no explicit agent lands on the daemon's actual runner
	// rather than a hardcoded "claude" that may not be loaded.
	resolvedAgent, err := s.resolveAgentName(agentName)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	effort := strings.TrimSpace(msg.Effort)
	if err := s.validateEffort(ctx, resolvedAgent, effort); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	params := domain.CreateCronJobParams{
		RepoID:            repoID,
		TargetChatID:      targetChatID,
		Name:              strings.TrimSpace(msg.Name),
		Prompt:            msg.Prompt,
		Schedule:          strings.TrimSpace(msg.Schedule),
		AgentName:         resolvedAgent,
		Model:             model,
		Effort:            effort,
		IsEnabled:         msg.IsEnabled,
		GateCommand:       strings.TrimSpace(msg.GateCommand),
		ConcurrencyPolicy: concurrencyPolicy,
		ManagedBy:         msg.ManagedBy,

		MaxConcurrentRunCount:   int(msg.MaxConcurrentRunCount),
		ShouldRespectSystemLoad: msg.ShouldRespectSystemLoad,
	}
	runSetup := true
	if msg.ShouldRunSetupCommand != nil {
		runSetup = *msg.ShouldRunSetupCommand
	}
	params.ShouldRunSetupCommand = runSetup
	// Unlike ShouldRunSetupCommand above, IsZeroOutput defaults OFF, so there is
	// deliberately no `true` pre-seed here: omitted means false.
	if msg.IsZeroOutput != nil {
		params.IsZeroOutput = *msg.IsZeroOutput
	}
	if tz := strings.TrimSpace(msg.Timezone); tz != "" {
		params.Timezone = &tz
	}

	job, err := s.cronJobs.Create(ctx, params)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("create cron job: %w", err))
	}

	if job.IsEnabled {
		if err := s.cronScheduler.AddJob(job); err != nil {
			// Roll back so the DB doesn't keep an unparseable schedule that
			// the scheduler refuses to load on next startup.
			if delErr := s.cronJobs.Delete(ctx, job.ID); delErr != nil {
				s.logger.Warn().Err(delErr).Str("cron_job_id", job.ID).
					Msg("CreateCronJob: rollback delete failed after AddJob error")
			}
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("schedule cron job: %w", err))
		}
	}
	s.installFactorySkills(ctx, "cron-create")

	return connect.NewResponse(&pb.CreateCronJobResponse{CronJob: cronJobToProto(ctx, job, s.sessions, s.cronActivity, s.cronPhases())}), nil
}

// ListCronJobs returns all cron jobs, optionally filtered by repo_id.
func (s *Server) ListCronJobs(ctx context.Context, req *connect.Request[pb.ListCronJobsRequest]) (*connect.Response[pb.ListCronJobsResponse], error) {
	var (
		jobs []*domain.CronJob
		err  error
	)
	if req.Msg.RepoId != nil && *req.Msg.RepoId != "" {
		jobs, err = s.cronJobs.ListByRepo(ctx, *req.Msg.RepoId)
	} else {
		jobs, err = s.cronJobs.List(ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("list cron jobs: %w", err))
	}

	phases := s.cronPhases()
	out := make([]*pb.CronJob, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, cronJobToProto(ctx, j, s.sessions, s.cronActivity, phases))
	}
	return connect.NewResponse(&pb.ListCronJobsResponse{CronJobs: out}), nil
}

// GetCronJob returns a single cron job by id.
func (s *Server) GetCronJob(ctx context.Context, req *connect.Request[pb.GetCronJobRequest]) (*connect.Response[pb.GetCronJobResponse], error) {
	if strings.TrimSpace(req.Msg.Id) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}
	job, err := s.cronJobs.Get(ctx, req.Msg.Id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("cron job not found: %s", req.Msg.Id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get cron job: %w", err))
	}
	return connect.NewResponse(&pb.GetCronJobResponse{CronJob: cronJobToProto(ctx, job, s.sessions, s.cronActivity, s.cronPhases())}), nil
}

// validCronRunLimit checks a limit a request sets. It refuses one a job could
// never reach, rather than storing a number that does nothing.
func validCronRunLimit(limit int32, policy models.CronJobConcurrencyPolicy) error {
	if limit < 0 {
		return errors.New("the maximum number of runs at once cannot be negative; use 0 for no limit")
	}
	if limit > 0 && policy != models.CronJobConcurrencyPolicyAllowConcurrent {
		return fmt.Errorf("a maximum number of runs at once needs the allow-concurrent policy; %s already keeps the job to one run", policy)
	}
	return nil
}

// applyCronUpdatePolicy copies the update's concurrency policy, limits and
// managed-by marker onto params.
func applyCronUpdatePolicy(msg *pb.UpdateCronJobRequest, existing *domain.CronJob, params *domain.UpdateCronJobParams) error {
	// Absent or UNSPECIFIED leaves the stored policy unchanged.
	policy, policySet, err := cronConcurrencyPolicyFromProto(msg.ConcurrencyPolicy)
	if err != nil {
		return err
	}
	if policySet {
		params.ConcurrencyPolicy = &policy
	}
	if msg.MaxConcurrentRunCount != nil {
		if !policySet {
			policy = existing.ConcurrencyPolicy
		}
		if err := validCronRunLimit(*msg.MaxConcurrentRunCount, policy); err != nil {
			return err
		}
		limit := int(*msg.MaxConcurrentRunCount)
		params.MaxConcurrentRunCount = &limit
	}
	params.ShouldRespectSystemLoad = msg.ShouldRespectSystemLoad
	// Absent leaves the marker alone; "" clears it.
	if msg.ManagedBy != nil {
		if err := validCronManagedBy(*msg.ManagedBy); err != nil {
			return err
		}
		params.ManagedBy = msg.ManagedBy
	}
	return nil
}

// UpdateCronJob mutates an existing cron job and refreshes its scheduler
// registration. A field is only updated when the request has set the
// corresponding optional pointer.
func (s *Server) UpdateCronJob(ctx context.Context, req *connect.Request[pb.UpdateCronJobRequest]) (*connect.Response[pb.UpdateCronJobResponse], error) {
	msg := req.Msg
	if strings.TrimSpace(msg.Id) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}

	existing, err := s.cronJobs.Get(ctx, msg.Id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("cron job not found: %s", msg.Id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get cron job: %w", err))
	}

	params := domain.UpdateCronJobParams{}
	nextIsEnabled := existing.IsEnabled
	if err := applyCronUpdateText(msg, &params); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	nextAgentName, err := s.applyCronUpdateAgent(ctx, msg, existing, &params)
	if err != nil {
		return nil, err
	}
	if msg.Timezone != nil {
		// Empty timezone clears the field (uses daemon-local). UpdateCronJobParams
		// uses **string: outer non-nil = update, inner nil = SET NULL.
		var tz *string
		if v := strings.TrimSpace(*msg.Timezone); v != "" {
			tz = &v
		}
		params.Timezone = &tz
	}
	if msg.Model != nil {
		v := strings.TrimSpace(*msg.Model)
		if err := s.validateModel(v); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		params.Model = &v
	}
	if msg.IsEnabled != nil {
		params.IsEnabled = msg.IsEnabled
		nextIsEnabled = *msg.IsEnabled
	}
	if msg.GateCommand != nil {
		v := strings.TrimSpace(*msg.GateCommand)
		params.GateCommand = &v
	}
	if msg.ShouldRunSetupCommand != nil {
		params.ShouldRunSetupCommand = msg.ShouldRunSetupCommand
	}
	if msg.IsZeroOutput != nil {
		params.IsZeroOutput = msg.IsZeroOutput
	}
	if err := applyCronUpdatePolicy(msg, existing, &params); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.applyCronUpdateTarget(ctx, msg, existing, &params); err != nil {
		return nil, err
	}
	if nextIsEnabled {
		if err := s.validateExplicitAgentName(nextAgentName); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
	}

	job, err := s.cronJobs.Update(ctx, msg.Id, params)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("cron job not found: %s", msg.Id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("update cron job: %w", err))
	}

	// Sync the scheduler. Always RemoveJob first; then AddJob iff enabled.
	// UpdateJob would also work but keeping the two steps explicit makes the
	// disabled-job case (no AddJob, no spurious schedule parse error) obvious.
	s.cronScheduler.RemoveJob(job.ID)
	if job.IsEnabled {
		if err := s.cronScheduler.AddJob(job); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("schedule cron job: %w", err))
		}
	}

	return connect.NewResponse(&pb.UpdateCronJobResponse{CronJob: cronJobToProto(ctx, job, s.sessions, s.cronActivity, s.cronPhases())}), nil
}

// applyCronUpdateAgent sets the agent and effort an update stores, returning
// the agent the job will fire on. A blank agent resolves the way CreateCronJob
// resolves it. Whenever either changes, the effort the job will fire with (the
// new one, else the stored one) is checked against that agent, so switching
// only the agent cannot keep an effort the new agent rejects at every fire.
//
// No dated apiversion bump for UpdateCronJob or ProxyUpdateCronJob, which now
// refuse an agent change the stored effort does not fit, and store a blank
// agent as the daemon's default agent rather than claude. Their clients are the
// boss CLI, TUI and project apply (co-deployed locally, version-skewed through
// bosso), MCP update_cron_job and the web. The refused update used to save a
// job that failed at every fire; a transform could restore it only by
// restoring that failure. A blank agent used to store claude whatever the
// default: on a daemon without claude the job could never start, and on one
// whose default agent is codex it ran on claude against that setting. It now
// stores what CreateCronJob stores, so only a daemon whose default is not
// claude stores a different agent; restoring claude there would bring back
// the create/update split. See
// docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
func (s *Server) applyCronUpdateAgent(ctx context.Context, msg *pb.UpdateCronJobRequest, existing *domain.CronJob, params *domain.UpdateCronJobParams) (string, error) {
	nextAgentName := existing.AgentName
	if msg.AgentName != nil {
		v := strings.TrimSpace(*msg.AgentName)
		if err := s.validateExplicitAgentName(v); err != nil {
			return "", connect.NewError(connect.CodeInvalidArgument, err)
		}
		resolved, err := s.resolveAgentName(v)
		if err != nil {
			return "", connect.NewError(connect.CodeFailedPrecondition, err)
		}
		params.AgentName = &resolved
		nextAgentName = resolved
	}
	effort := existing.Effort
	if msg.Effort != nil {
		effort = strings.TrimSpace(*msg.Effort)
		params.Effort = &effort
	}
	if msg.AgentName == nil && msg.Effort == nil {
		return nextAgentName, nil
	}
	if err := s.validateEffort(ctx, nextAgentName, effort); err != nil {
		return "", connect.NewError(connect.CodeInvalidArgument, err)
	}
	return nextAgentName, nil
}

func applyCronUpdateText(msg *pb.UpdateCronJobRequest, params *domain.UpdateCronJobParams) error {
	if msg.Name != nil {
		v := strings.TrimSpace(*msg.Name)
		if v == "" {
			return errors.New("name cannot be empty")
		}
		params.Name = &v
	}
	if msg.Prompt != nil {
		if strings.TrimSpace(*msg.Prompt) == "" {
			return errors.New("prompt cannot be empty")
		}
		params.Prompt = msg.Prompt
	}
	if msg.Schedule != nil {
		v := strings.TrimSpace(*msg.Schedule)
		if v == "" {
			return errors.New("schedule cannot be empty")
		}
		params.Schedule = &v
	}
	return nil
}

// DeleteCronJob removes a cron job from the scheduler and the database.
func (s *Server) DeleteCronJob(ctx context.Context, req *connect.Request[pb.DeleteCronJobRequest]) (*connect.Response[pb.DeleteCronJobResponse], error) {
	if strings.TrimSpace(req.Msg.Id) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}
	if domain.IsCloudCommand(ctx) {
		if _, err := s.cronJobs.Get(ctx, req.Msg.Id); err != nil {
			return nil, connect.NewError(connect.CodePermissionDenied, err)
		}
	}

	s.cronScheduler.RemoveJob(req.Msg.Id)
	if err := s.cronJobs.Delete(ctx, req.Msg.Id); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("cron job not found: %s", req.Msg.Id))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("delete cron job: %w", err))
	}
	return connect.NewResponse(&pb.DeleteCronJobResponse{}), nil
}

// RunCronJobNow fires a cron job immediately, bypassing the schedule but
// honoring the same overlap and concurrency-cap rules as scheduled fires.
func (s *Server) RunCronJobNow(ctx context.Context, req *connect.Request[pb.RunCronJobNowRequest]) (*connect.Response[pb.RunCronJobNowResponse], error) {
	if strings.TrimSpace(req.Msg.Id) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}
	if domain.IsCloudCommand(ctx) {
		if _, err := s.cronJobs.Get(ctx, req.Msg.Id); err != nil {
			return nil, connect.NewError(connect.CodePermissionDenied, err)
		}
	}

	sess, skipped, err := s.cronScheduler.RunNow(ctx, req.Msg.Id)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("run cron job now: %w", err))
	}
	resp := &pb.RunCronJobNowResponse{SkippedReason: skipped}
	if sess != nil {
		resp.Session = SessionToProto(sess)
	} else if skipped == "" {
		// A fire with neither a session nor a skip was posted into a chat.
		job, err := s.cronJobs.Get(ctx, req.Msg.Id)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("get cron job after run: %w", err))
		}
		resp.DeliveredChatId = job.TargetChatID
	}
	return connect.NewResponse(resp), nil
}
