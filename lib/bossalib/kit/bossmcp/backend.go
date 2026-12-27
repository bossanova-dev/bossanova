package bossmcp

import (
	"context"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
)

// Backend is the narrow operation surface the MCP tools call. Both the local
// socket client and the hosted orchestrator adapter satisfy it structurally.
//
// Every method's signature mirrors the corresponding operation on the boss
// daemon client (services/boss/internal/adapter/client.BossClient) so the socket
// adapter is a thin pass-through, EXCEPT:
//
//   - CreateSession is reduced to a bounded call returning a
//     *CreateSessionResult: the adapter drains the daemon's setup stream and
//     returns the final session together with AttachedExisting, captured from
//     the terminal SessionCreated frame (true when the daemon attached to an
//     active session that already owned the target branch/PR/tracker rather than
//     creating a new one — in which case the supplied prompt was NOT run).
//   - ListRepoPRs takes the whole *pb.ListRepoPRsRequest, so the tool's
//     filters, order and cap reach the daemon; the boss client keeps its
//     repo-id-only call for the New session picker.
//   - ListAgents returns []*pb.AgentInfo (the shared proto type) rather than the
//     boss client's package-local AgentInfo, since this package may only import
//     the shared proto types; the adapter converts.
//
// Interactive AttachSession is intentionally omitted in v1.
type Backend interface {
	Ping(ctx context.Context) error
	ResolveContext(ctx context.Context, workingDir string) (*pb.ResolveContextResponse, error)

	// Repos
	ValidateRepoPath(ctx context.Context, localPath string) (*pb.ValidateRepoPathResponse, error)
	RegisterRepo(ctx context.Context, req *pb.RegisterRepoRequest) (*pb.Repo, error)
	CloneAndRegisterRepo(ctx context.Context, req *pb.CloneAndRegisterRepoRequest) (*pb.Repo, error)
	ListRepos(ctx context.Context) ([]*pb.Repo, error)
	RemoveRepo(ctx context.Context, id string, shouldDiscardFiles bool) error
	UpdateRepo(ctx context.Context, req *pb.UpdateRepoRequest) (*pb.Repo, error)
	ListRepoPRs(ctx context.Context, req *pb.ListRepoPRsRequest) ([]*pb.PRSummary, error)
	ListTrackerIssues(ctx context.Context, repoID, query, source string) ([]*pb.TrackerIssue, error)

	// Sessions (CreateSession drains the setup stream and returns the final
	// Session plus whether the daemon attached to an existing session)
	CreateSession(ctx context.Context, req *pb.CreateSessionRequest) (*CreateSessionResult, error)
	GetSession(ctx context.Context, id string) (*pb.Session, error)
	ListSessions(ctx context.Context, req *pb.ListSessionsRequest) ([]*pb.Session, error)
	StopSession(ctx context.Context, id string) (*pb.Session, error)
	PauseSession(ctx context.Context, id string) (*pb.Session, error)
	ResumeSession(ctx context.Context, id string) (*pb.Session, error)
	RetrySession(ctx context.Context, id string) (*pb.Session, error)
	CloseSession(ctx context.Context, id string) (*pb.Session, error)
	// MergeSession returns the merged session plus the daemon's detail note —
	// most importantly a merge-strategy substitution (a rebase that was refused
	// and squashed instead). The shape mirrors client.BossClient.MergeSession
	// deliberately: neither surface should silently narrow the other.
	// matchHead, when non-empty, pins the merge to that head SHA; a backend
	// that cannot carry the pin must refuse it rather than merge unpinned.
	MergeSession(ctx context.Context, id, matchHead string) (*pb.Session, string, error)
	RemoveSession(ctx context.Context, id string, shouldDiscardFiles bool) error
	UpdateSession(ctx context.Context, req *pb.UpdateSessionRequest) (*pb.Session, error)
	LinkSessionPR(ctx context.Context, id, pr string) (*pb.Session, error)
	RefreshSessionPR(ctx context.Context, req *pb.RefreshSessionPRRequest) (*pb.Session, error)
	ArchiveSession(ctx context.Context, id string, shouldDiscardFiles bool) (*pb.Session, error)
	ResurrectSession(ctx context.Context, id string) (*pb.Session, error)
	EmptyTrash(ctx context.Context, req *pb.EmptyTrashRequest) (int32, error)

	// Chats (agent chats; scalar-return mutators mirror the boss client surface
	// exactly).
	RecordChat(ctx context.Context, req *pb.RecordChatRequest) (*pb.AgentChat, error)
	ListChats(ctx context.Context, sessionID string) ([]*pb.AgentChat, error)
	UpdateChatTitle(ctx context.Context, agentSessionID, title string) error
	DeleteChat(ctx context.Context, agentSessionID string) error
	WakeChat(ctx context.Context, sessionID, agentSessionID string, forceFresh bool) (*pb.WakeChatResponse, error)
	ReportChatStatus(ctx context.Context, statuses []*pb.ChatStatusReport) error
	GetChatStatuses(ctx context.Context, sessionID string) ([]*pb.ChatStatusEntry, error)
	GetSessionStatuses(ctx context.Context, sessionIDs []string) ([]*pb.SessionStatusEntry, error)
	GetChatTranscript(ctx context.Context, req *pb.GetChatTranscriptRequest) (*pb.GetChatTranscriptResponse, error)
	SendChatMessage(ctx context.Context, req *pb.SendChatMessageRequest) (*pb.SendChatMessageResponse, error)

	// Cron
	CreateCronJob(ctx context.Context, req *pb.CreateCronJobRequest) (*pb.CronJob, error)
	ListCronJobs(ctx context.Context) ([]*pb.CronJob, error)
	GetCronJob(ctx context.Context, id string) (*pb.CronJob, error)
	UpdateCronJob(ctx context.Context, req *pb.UpdateCronJobRequest) (*pb.CronJob, error)
	DeleteCronJob(ctx context.Context, id string) error
	RunCronJobNow(ctx context.Context, id string) (*pb.RunCronJobNowResponse, error)

	// GitHub callbacks (deferred one-shot delivery when a PR reaches a trigger
	// state). DeleteGitHubCallback takes the owning target chat id alongside the
	// callback id so the hosted gateway can route the delete to the daemon that
	// owns the callback; the local socket adapter ignores it (its own daemon owns
	// every callback in its registry, so the id alone resolves it).
	// Returns the whole response so notice_text — the advisory that a mutually
	// exclusive callback is already live under a different group — survives the
	// hop. Returning the bare callback silently drops it.
	CreateGitHubCallback(ctx context.Context, req *pb.CreateGitHubCallbackRequest) (*pb.CreateGitHubCallbackResponse, error)
	ListGitHubCallbacks(ctx context.Context, req *pb.ListGitHubCallbacksRequest) ([]*pb.GitHubCallback, error)
	DeleteGitHubCallback(ctx context.Context, targetChatID, id string) (*pb.DeleteGitHubCallbackResponse, error)

	// Notes (durable free-text a run records against a repository so a later
	// sweep can harvest what was learned). A note is repo-scoped; its session
	// and chat are PROVENANCE only, so deleting or archiving a session never
	// removes its notes.
	//
	// CreateNoteRequest and ListNotesRequest already carry repo_id, so those two
	// pass their request through unchanged. GetNote, UpdateNote and DeleteNote
	// address the note by id alone on the daemon, but take repoID alongside it
	// so the hosted gateway can route the call to the daemon that owns the note;
	// the local socket adapter ignores it (its own daemon owns every note in its
	// store, so the id alone resolves it) — exactly as DeleteGitHubCallback
	// takes targetChatID.
	//
	// A note's body is NOT a secret. Unlike GitHubCallback.message and
	// Broadcast.message — which are scrubbed at the tool layer — the body is the
	// payload the caller asked for and is returned UNREDACTED on every read
	// surface. There is no redactNote, and its absence is deliberate: do not
	// "restore" one.
	CreateNote(ctx context.Context, req *pb.CreateNoteRequest) (*pb.Note, error)
	GetNote(ctx context.Context, repoID, id string) (*pb.Note, error)
	ListNotes(ctx context.Context, req *pb.ListNotesRequest) ([]*pb.Note, error)
	UpdateNote(ctx context.Context, repoID string, req *pb.UpdateNoteRequest) (*pb.Note, error)
	DeleteNote(ctx context.Context, repoID, id string) error

	// Organization notes: the bosso-owned, organization-scoped note store
	// (OrchestratorService *OrganizationNote RPCs), distinct from the
	// daemon-local notes above. Every method passes the generated request
	// through unchanged so authorization, validation and quota errors are the
	// API's own. ListOrganizationNotes returns the whole response because
	// next_page_token is part of the contract. Only the hosted gateway can serve
	// them; the local socket adapter refuses each with FailedPrecondition.
	CreateOrganizationNote(ctx context.Context, req *pb.CreateOrganizationNoteRequest) (*pb.OrganizationNote, error)
	GetOrganizationNote(ctx context.Context, req *pb.GetOrganizationNoteRequest) (*pb.OrganizationNote, error)
	ListOrganizationNotes(ctx context.Context, req *pb.ListOrganizationNotesRequest) (*pb.ListOrganizationNotesResponse, error)
	UpdateOrganizationNote(ctx context.Context, req *pb.UpdateOrganizationNoteRequest) (*pb.OrganizationNote, error)
	DeleteOrganizationNote(ctx context.Context, req *pb.DeleteOrganizationNoteRequest) error
	GetOrganizationNoteQuota(ctx context.Context, req *pb.GetOrganizationNoteQuotaRequest) (*pb.OrganizationNoteQuota, error)

	// Broadcasts (one message addressed at the set of chats a selector resolves
	// to, plus the standing subscriptions that fire one when a session settles).
	// SendBroadcast and CreateBroadcastSubscription carry a SECRET message body
	// inbound; nothing here ever returns it — pb.Broadcast.message is scrubbed at
	// the tool layer (redactBroadcast) and pb.BroadcastSubscription deliberately
	// has no body field at all. Both deletes are idempotent: an absent id
	// succeeds.
	SendBroadcast(ctx context.Context, req *pb.SendBroadcastRequest) (*pb.SendBroadcastResponse, error)
	ListBroadcasts(ctx context.Context, req *pb.ListBroadcastsRequest) ([]*pb.Broadcast, error)
	DeleteBroadcast(ctx context.Context, id string) error
	CreateBroadcastSubscription(ctx context.Context, req *pb.CreateBroadcastSubscriptionRequest) (*pb.BroadcastSubscription, error)
	ListBroadcastSubscriptions(ctx context.Context, req *pb.ListBroadcastSubscriptionsRequest) ([]*pb.BroadcastSubscription, error)
	DeleteBroadcastSubscription(ctx context.Context, id string) error

	// Accounts (agent credential registry). AddAgentAccount consumes an inbound
	// credential blob straight into the keyring; no method ever returns it.
	ListAgentAccounts(ctx context.Context, provider string, refresh bool) ([]*pb.AgentAccount, error)
	AddAgentAccount(ctx context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error)
	RefreshAgentAccount(ctx context.Context, req *pb.RefreshAgentAccountRequest) (*pb.RefreshAgentAccountResponse, error)
	UpdateAgentAccount(ctx context.Context, req *pb.UpdateAgentAccountRequest) (*pb.AgentAccount, error)
	RemoveAgentAccount(ctx context.Context, id string, scope pb.SyncedAgentAccountRemovalScope) error
	TestAgentAccount(ctx context.Context, id string) (*pb.TestAgentAccountResponse, error)
	SwitchSessionAgentAccount(ctx context.Context, req *pb.SwitchSessionAgentAccountRequest) (*pb.SwitchSessionAgentAccountResponse, error)

	// Diagnostics
	ListCheckSnapshots(ctx context.Context, sessionID string, limit int32) (*pb.ListCheckSnapshotsResponse, error)
	RepairDoctor(ctx context.Context) (*pb.RepairDoctorResponse, error)
	StartRepairWorkflow(ctx context.Context) (*pb.StartRepairWorkflowResponse, error)
	ListAgents(ctx context.Context) ([]*pb.AgentInfo, error)
	ListPlugins(ctx context.Context) ([]*pb.InstalledPlugin, error)

	// Global settings (the TUI-editable subset of settings.json). GetSettings
	// returns the current values; UpdateSettings applies a partial update and
	// returns the post-write values.
	GetSettings(ctx context.Context) (*pb.GlobalSettings, error)
	UpdateSettings(ctx context.Context, req *pb.UpdateSettingsRequest) (*pb.GlobalSettings, error)
}

// DeviceBackend exposes local roster inspection and join requests without trust-changing operations.
type DeviceBackend interface {
	ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error)
	DeviceApprovalOrigin(context.Context) (string, error)
	RequestDeviceJoin(context.Context, *pb.RequestDeviceJoinRequest) (*pb.RequestDeviceJoinResponse, error)
	GetDeviceJoinRequest(context.Context, *pb.GetLocalDeviceJoinRequestRequest) (*pb.GetLocalDeviceJoinRequestResponse, error)
}

// CreateSessionResult is the bounded outcome of Backend.CreateSession. Session
// is the terminal session drained from the setup stream. AttachedExisting is
// captured from the final SessionCreated frame: it is true when the daemon
// attached to an active session that already owned the target branch/PR/tracker
// instead of creating a new one — in that case the caller's prompt was NOT run.
type CreateSessionResult struct {
	Session          *pb.Session
	AttachedExisting bool
}

// Options tunes tool registration per deployment.
type Options struct {
	// ReadOnly omits every non-read-only tool from registration.
	ReadOnly bool

	// CreatorSessionID is the session this server runs in, when it serves one
	// chat (BOSS_SESSION_ID). create_session passes it on so a session made
	// from an orchestrator's chat nests under it.
	CreatorSessionID string

	// Only, when non-nil, restricts registration to the named tools (by their
	// MCP tool name, e.g. "list_sessions"). A nil map registers every tool;
	// an empty map registers none. Hosted deployments that can back only a
	// subset of the Backend (e.g. the orchestrator gateway, which proxies a
	// subset of operations) pass the names they support so tools/list
	// advertises exactly the tools that work. Only composes with ReadOnly:
	// both filters must admit a tool for it to register.
	Only map[string]bool

	// IncludeHostedTools registers the hosted-only tool tier (HostedToolNames).
	// The tier has one family per optional backend interface — inbound
	// triggers (TriggerBackend) and session webhooks (SessionWebhookBackend) —
	// and each family registers when this option is set AND the backend
	// implements that family's interface, independently of the other family.
	// Without the option no hosted tool registers. It is off by default so the Options{} surface — the one every local
	// session pays for per turn — never carries tools only the hosted gateway
	// can serve. ReadOnly and Only still apply to the hosted tools.
	IncludeHostedTools bool

	// ToolDescriptionSuffix, when non-nil, appends a deployment-specific note
	// (separated by a space) to the named tool's description at registration
	// time without enlarging the default Options{} tool surface.
	ToolDescriptionSuffix map[string]string
}

// TriggerBackend is the optional, hosted-only backend for inbound triggers
// (the bosso-owned OrchestratorService *Trigger RPCs). It is deliberately NOT
// part of Backend: only a backend that can reach bosso as the caller (the
// hosted gateway) implements it, and RegisterTools discovers it by type
// assertion, so local backends need no stubs. Every method passes the
// caller's input through unchanged so authorization and validation errors are
// the API's own.
type TriggerBackend interface {
	GetTriggerCatalog(ctx context.Context) (*pb.TriggerCatalog, error)
	ListTriggers(ctx context.Context, req *pb.ListTriggersRequest) (*pb.ListTriggersResponse, error)
	GetTrigger(ctx context.Context, id string) (*pb.Trigger, error)
	ListTriggerInvocations(ctx context.Context, req *pb.ListTriggerInvocationsRequest) (*pb.ListTriggerInvocationsResponse, error)
	// CreateTrigger and RotateTriggerSecret return the whole response because
	// the one-time signing secret travels beside the trigger, never on it.
	CreateTrigger(ctx context.Context, req *pb.CreateTriggerRequest) (*pb.CreateTriggerResponse, error)
	UpdateTrigger(ctx context.Context, req *pb.UpdateTriggerRequest) (*pb.Trigger, error)
	RotateTriggerSecret(ctx context.Context, id string) (*pb.RotateTriggerSecretResponse, error)
	TestTrigger(ctx context.Context, req *pb.TestTriggerRequest) (*pb.TriggerInvocation, error)
	DeleteTrigger(ctx context.Context, id string) error
}

// SessionWebhookBackend is the optional, hosted-only backend for outbound
// session webhooks (the bosso-owned OrchestratorService *SessionWebhook* RPCs).
// Like TriggerBackend it is deliberately NOT part of Backend, and it is
// discovered by its own type assertion, so a hosted backend implements only the
// families it can serve. Every method passes the caller's request through
// unchanged so the owner-only authorization, the active-organization rule and
// all validation errors are the API's own.
type SessionWebhookBackend interface {
	ListSessionWebhookEventTypes(ctx context.Context, req *pb.ListSessionWebhookEventTypesRequest) (*pb.ListSessionWebhookEventTypesResponse, error)
	ListSessionWebhooks(ctx context.Context, req *pb.ListSessionWebhooksRequest) (*pb.ListSessionWebhooksResponse, error)
	ListSessionWebhookDeliveries(ctx context.Context, req *pb.ListSessionWebhookDeliveriesRequest) (*pb.ListSessionWebhookDeliveriesResponse, error)
	GetSessionWebhookDelivery(ctx context.Context, req *pb.GetSessionWebhookDeliveryRequest) (*pb.GetSessionWebhookDeliveryResponse, error)
	// CreateSessionWebhook and RotateSessionWebhookSecret return the whole
	// response because the one-time signing secret travels beside the
	// webhook, never on it.
	CreateSessionWebhook(ctx context.Context, req *pb.CreateSessionWebhookRequest) (*pb.CreateSessionWebhookResponse, error)
	UpdateSessionWebhook(ctx context.Context, req *pb.UpdateSessionWebhookRequest) (*pb.SessionWebhook, error)
	RotateSessionWebhookSecret(ctx context.Context, req *pb.RotateSessionWebhookSecretRequest) (*pb.RotateSessionWebhookSecretResponse, error)
	SendSessionWebhookTestEvent(ctx context.Context, req *pb.SendSessionWebhookTestEventRequest) (*pb.SendSessionWebhookTestEventResponse, error)
	DeleteSessionWebhook(ctx context.Context, req *pb.DeleteSessionWebhookRequest) error
}

// ProjectLocalBackend is the optional backend the project config tools use on
// the local server: this daemon's identity and a checkout's branch, which the
// daemon RPCs cannot answer. Like the hosted families it is NOT part of
// Backend and is discovered by type assertion. A backend without it plans with
// no identity (no daemons[] entry matches, so every cron is skipped
// daemon-unmatched) and an unknown branch (so a write is refused as off the
// default branch).
type ProjectLocalBackend interface {
	// ProjectDaemonIdentity is the daemon this backend talks to, by
	// projectconfig.LocalIdentityFromState's rule; warning explains a
	// name-only identity.
	ProjectDaemonIdentity(ctx context.Context) (id projectconfig.DaemonIdentity, warning string, err error)
	// CheckoutBranch is the branch checked out at dir; ok is false when HEAD
	// is detached or dir cannot be read.
	CheckoutBranch(ctx context.Context, dir string) (branch string, ok bool)
}

// ProjectCloudBackend is the optional backend that gives the project config
// tools the cloud scope (the hosted gateway): the trigger and session-webhook
// families plus the caller's fleet (daemons, the repos they serve, their
// crons) and cron writes bound to one daemon. A backend implementing it plans
// the cloud leg and never the local one.
type ProjectCloudBackend interface {
	TriggerBackend
	SessionWebhookBackend
	projectconfig.FleetReader
	projectconfig.RemoteCronWriter
	ListDaemons(ctx context.Context, organizationID string) ([]*pb.DaemonInfo, error)
}

// SessionLabelBackend is the optional backend interface for colored session
// label management and assignment. Discovered via type assertion on Backend
// so Backend stays within its method-width budget.
type SessionLabelBackend interface {
	ListSessionLabels(ctx context.Context) ([]*pb.SessionLabel, error)
	CreateSessionLabel(ctx context.Context, req *pb.CreateSessionLabelRequest) (*pb.SessionLabel, error)
	UpdateSessionLabel(ctx context.Context, req *pb.UpdateSessionLabelRequest) (*pb.SessionLabel, error)
	DeleteSessionLabel(ctx context.Context, id string) error
	SetSessionLabels(ctx context.Context, sessionID string, labelIDs []string) (*pb.Session, error)
}

// ProofViewBackend is the optional backend interface that mints a
// short-lived signed link to a PR's hosted proof page as the signed-in user.
// Discovered via type assertion on Backend so Backend stays within its
// method-width budget; get_proof_view_link calls it only after GetSession.
type ProofViewBackend interface {
	MintProofViewLink(ctx context.Context, req *pb.MintProofViewLinkRequest) (*pb.MintProofViewLinkResponse, error)
}

// SetupCheckBackend is the optional backend interface for read-only setup
// check evaluation. Discovered via type assertion on Backend so Backend
// stays within its method-width budget.
type SetupCheckBackend interface {
	ListSetupChecks(ctx context.Context, repoID, workspacePath string) (*pb.ListSetupChecksResponse, error)
}

// SetupDecisionBackend is the optional backend interface for recording or
// clearing setup-check decisions and review markers. Discovered via type
// assertion on Backend so Backend stays within its method-width budget.
type SetupDecisionBackend interface {
	SetSetupCheckDecision(ctx context.Context, req *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error)
	MarkSetupChecksReviewed(ctx context.Context, repoID, workspacePath string) (*pb.MarkSetupChecksReviewedResponse, error)
}

// ProofHostingBackend is the optional backend for an organization's hosted
// proof pages setting (the bosso-owned Get/SetOrganizationProofHosting RPCs).
// Only a backend that reaches bosso as the caller implements it, so the local
// socket server answers the tools with an error naming `boss proof hosting`.
// Both methods pass the request through so owner-only refusals are bosso's own.
type ProofHostingBackend interface {
	GetOrganizationProofHosting(ctx context.Context, req *pb.GetOrganizationProofHostingRequest) (*pb.OrganizationProofHosting, error)
	SetOrganizationProofHosting(ctx context.Context, req *pb.SetOrganizationProofHostingRequest) (*pb.OrganizationProofHosting, error)
}

// ProofPageLinkBackend is the optional backend that reads the page URL, key
// fragment included, of a PR's newest hosted proof page from the daemon that
// published it. The key never reaches bosso, so only the local socket
// backend implements it.
type ProofPageLinkBackend interface {
	GetProofPageLink(ctx context.Context, req *pb.GetProofPageLinkRequest) (*pb.GetProofPageLinkResponse, error)
}

// RepoFactoryBackend is the optional backend interface for read-only
// repository factory inspection. Discovered via type assertion on Backend
// so Backend stays within its method-width budget.
type RepoFactoryBackend interface {
	GetRepoFactory(ctx context.Context, repoID string) (*pb.GetRepoFactoryResponse, error)
}

// HumanTaskBackend is the optional backend for what agent chats need a person
// for. Discovered via type assertion on Backend so Backend stays within its
// method-width budget. A task's words are its payload, so none are redacted.
type HumanTaskBackend interface {
	CreateHumanTask(ctx context.Context, req *pb.CreateHumanTaskRequest) (*pb.HumanTask, error)
	GetHumanTask(ctx context.Context, id string) (*pb.HumanTask, error)
	ListHumanTasks(ctx context.Context, req *pb.ListHumanTasksRequest) ([]*pb.HumanTask, error)
	AnswerHumanTask(ctx context.Context, req *pb.AnswerHumanTaskRequest) (*pb.HumanTask, error)
	CancelHumanTask(ctx context.Context, id string) (*pb.HumanTask, error)
	AssignHumanTask(ctx context.Context, id, assignee string) (*pb.HumanTask, error)
}

// RepoMoveBackend is the optional backend that re-points a repo at a checkout
// at a new local path. Local paths are out of the orchestrator's reach, so
// only the local socket backend implements it.
type RepoMoveBackend interface {
	MoveRepo(ctx context.Context, id, localPath string) (*pb.MoveRepoResponse, error)
}

// RepoSetupBackend is the optional backend interface for read-only
// repository setup projection. Discovered via type assertion on Backend
// so Backend stays within its method-width budget.
type RepoSetupBackend interface {
	GetRepoSetup(ctx context.Context, repoID string) (*pb.GetRepoSetupResponse, error)
}

// SetupApplyBackend applies host-local setup fixes.
type SetupApplyBackend interface {
	ApplySetupCheck(ctx context.Context, checkID, repoID, workspacePath string) (*pb.ApplySetupCheckResponse, error)
}

// SetupPRBackend publishes host-local repository setup.
type SetupPRBackend interface {
	OpenSetupPR(ctx context.Context, repoID string, includePaths []string) (*pb.OpenSetupPRResponse, error)
}

// AgentRunCostBackend is the optional backend for agent run cost telemetry. The
// telemetry lives only in the daemon that recorded it, so only the local
// socket backend implements it.
type AgentRunCostBackend interface {
	GetAgentRunCost(ctx context.Context, req *pb.GetRunCostRequest) (*pb.GetRunCostResponse, error)
}
