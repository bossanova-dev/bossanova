package bossmcp

import (
	"context"
	"errors"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

var errNotImpl = errors.New("not implemented in fake")

// fakeBackend implements Backend. Each method delegates to an optional func
// field; unset fields return errNotImpl so tests opt into exactly the ops they
// exercise.
type fakeBackend struct {
	ping                 func(ctx context.Context) error
	resolveContext       func(ctx context.Context, workingDir string) (*pb.ResolveContextResponse, error)
	validateRepoPath     func(ctx context.Context, localPath string) (*pb.ValidateRepoPathResponse, error)
	registerRepo         func(ctx context.Context, req *pb.RegisterRepoRequest) (*pb.Repo, error)
	cloneAndRegisterRepo func(ctx context.Context, req *pb.CloneAndRegisterRepoRequest) (*pb.Repo, error)
	listRepos            func(ctx context.Context) ([]*pb.Repo, error)
	removeRepo           func(ctx context.Context, id string) error
	updateRepo           func(ctx context.Context, req *pb.UpdateRepoRequest) (*pb.Repo, error)
	listRepoPRs          func(ctx context.Context, req *pb.ListRepoPRsRequest) ([]*pb.PRSummary, error)
	listTrackerIssues    func(ctx context.Context, repoID, query, source string) ([]*pb.TrackerIssue, error)
	createSession        func(ctx context.Context, req *pb.CreateSessionRequest) (*CreateSessionResult, error)
	getSession           func(ctx context.Context, id string) (*pb.Session, error)
	mintProofViewLink    func(ctx context.Context, req *pb.MintProofViewLinkRequest) (*pb.MintProofViewLinkResponse, error)
	getProofHosting      func(ctx context.Context, req *pb.GetOrganizationProofHostingRequest) (*pb.OrganizationProofHosting, error)
	setProofHosting      func(ctx context.Context, req *pb.SetOrganizationProofHostingRequest) (*pb.OrganizationProofHosting, error)
	getProofPageLink     func(ctx context.Context, req *pb.GetProofPageLinkRequest) (*pb.GetProofPageLinkResponse, error)
	listSessions         func(ctx context.Context, req *pb.ListSessionsRequest) ([]*pb.Session, error)
	stopSession          func(ctx context.Context, id string) (*pb.Session, error)
	pauseSession         func(ctx context.Context, id string) (*pb.Session, error)
	resumeSession        func(ctx context.Context, id string) (*pb.Session, error)
	retrySession         func(ctx context.Context, id string) (*pb.Session, error)
	closeSession         func(ctx context.Context, id string) (*pb.Session, error)
	mergeSession         func(ctx context.Context, id, matchHead string) (*pb.Session, string, error)
	removeSession        func(ctx context.Context, id string) error
	updateSession        func(ctx context.Context, req *pb.UpdateSessionRequest) (*pb.Session, error)
	linkSessionPR        func(ctx context.Context, id, pr string) (*pb.Session, error)
	refreshSessionPR     func(ctx context.Context, req *pb.RefreshSessionPRRequest) (*pb.Session, error)
	removeDiscardsFiles  bool
	// archiveDiscardsFiles is the consent the last archive carried.
	archiveDiscardsFiles bool
	archiveSession       func(ctx context.Context, id string) (*pb.Session, error)
	resurrectSession     func(ctx context.Context, id string) (*pb.Session, error)
	emptyTrash           func(ctx context.Context, req *pb.EmptyTrashRequest) (int32, error)
	recordChat           func(ctx context.Context, req *pb.RecordChatRequest) (*pb.AgentChat, error)
	listChats            func(ctx context.Context, sessionID string) ([]*pb.AgentChat, error)
	updateChatTitle      func(ctx context.Context, agentSessionID, title string) error
	deleteChat           func(ctx context.Context, agentSessionID string) error
	wakeChat             func(ctx context.Context, sessionID, agentSessionID string, forceFresh bool) (*pb.WakeChatResponse, error)
	reportChatStatus     func(ctx context.Context, statuses []*pb.ChatStatusReport) error
	getChatStatuses      func(ctx context.Context, sessionID string) ([]*pb.ChatStatusEntry, error)
	getSessionStatuses   func(ctx context.Context, sessionIDs []string) ([]*pb.SessionStatusEntry, error)
	getChatTranscript    func(ctx context.Context, req *pb.GetChatTranscriptRequest) (*pb.GetChatTranscriptResponse, error)
	sendChatMessage      func(ctx context.Context, req *pb.SendChatMessageRequest) (*pb.SendChatMessageResponse, error)
	createCronJob        func(ctx context.Context, req *pb.CreateCronJobRequest) (*pb.CronJob, error)
	listCronJobs         func(ctx context.Context) ([]*pb.CronJob, error)
	getCronJob           func(ctx context.Context, id string) (*pb.CronJob, error)
	updateCronJob        func(ctx context.Context, req *pb.UpdateCronJobRequest) (*pb.CronJob, error)
	deleteCronJob        func(ctx context.Context, id string) error
	runCronJobNow        func(ctx context.Context, id string) (*pb.RunCronJobNowResponse, error)
	createGithubCallback func(ctx context.Context, req *pb.CreateGitHubCallbackRequest) (*pb.CreateGitHubCallbackResponse, error)
	listGithubCallbacks  func(ctx context.Context, req *pb.ListGitHubCallbacksRequest) ([]*pb.GitHubCallback, error)
	deleteGithubCallback func(ctx context.Context, targetChatID, id string) error

	// Notes. Each of the five carries its OWN hook so a handler wired to a
	// sibling's backend method cannot pass its neighbour's assertions.
	createNote func(ctx context.Context, req *pb.CreateNoteRequest) (*pb.Note, error)
	getNote    func(ctx context.Context, repoID, id string) (*pb.Note, error)
	listNotes  func(ctx context.Context, req *pb.ListNotesRequest) ([]*pb.Note, error)
	updateNote func(ctx context.Context, repoID string, req *pb.UpdateNoteRequest) (*pb.Note, error)
	deleteNote func(ctx context.Context, repoID, id string) error

	// Organization notes: one hook per method, for the same reason as notes.
	createOrganizationNote   func(ctx context.Context, req *pb.CreateOrganizationNoteRequest) (*pb.OrganizationNote, error)
	getOrganizationNote      func(ctx context.Context, req *pb.GetOrganizationNoteRequest) (*pb.OrganizationNote, error)
	listOrganizationNotes    func(ctx context.Context, req *pb.ListOrganizationNotesRequest) (*pb.ListOrganizationNotesResponse, error)
	updateOrganizationNote   func(ctx context.Context, req *pb.UpdateOrganizationNoteRequest) (*pb.OrganizationNote, error)
	deleteOrganizationNote   func(ctx context.Context, req *pb.DeleteOrganizationNoteRequest) error
	getOrganizationNoteQuota func(ctx context.Context, req *pb.GetOrganizationNoteQuotaRequest) (*pb.OrganizationNoteQuota, error)

	sendBroadcast               func(ctx context.Context, req *pb.SendBroadcastRequest) (*pb.SendBroadcastResponse, error)
	listBroadcasts              func(ctx context.Context, req *pb.ListBroadcastsRequest) ([]*pb.Broadcast, error)
	deleteBroadcast             func(ctx context.Context, id string) error
	createBroadcastSubscription func(ctx context.Context, req *pb.CreateBroadcastSubscriptionRequest) (*pb.BroadcastSubscription, error)
	listBroadcastSubscriptions  func(ctx context.Context, req *pb.ListBroadcastSubscriptionsRequest) ([]*pb.BroadcastSubscription, error)
	deleteBroadcastSubscription func(ctx context.Context, id string) error

	listAccounts         func(ctx context.Context, provider string, refresh bool) ([]*pb.AgentAccount, error)
	addAccount           func(ctx context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error)
	refreshAccount       func(ctx context.Context, req *pb.RefreshAgentAccountRequest) (*pb.RefreshAgentAccountResponse, error)
	updateAccount        func(ctx context.Context, req *pb.UpdateAgentAccountRequest) (*pb.AgentAccount, error)
	removeAccount        func(ctx context.Context, id string, scope pb.SyncedAgentAccountRemovalScope) error
	removeAccountCalls   int
	removeAccountID      string
	removeAccountScope   pb.SyncedAgentAccountRemovalScope
	testAccount          func(ctx context.Context, id string) (*pb.TestAgentAccountResponse, error)
	switchSessionAccount func(ctx context.Context, req *pb.SwitchSessionAgentAccountRequest) (*pb.SwitchSessionAgentAccountResponse, error)
	listCheckSnapshots   func(ctx context.Context, sessionID string, limit int32) (*pb.ListCheckSnapshotsResponse, error)
	repairDoctor         func(ctx context.Context) (*pb.RepairDoctorResponse, error)
	startRepairWorkflow  func(ctx context.Context) (*pb.StartRepairWorkflowResponse, error)
	listAgents           func(ctx context.Context) ([]*pb.AgentInfo, error)
	listPlugins          func(ctx context.Context) ([]*pb.InstalledPlugin, error)
	getSettings          func(ctx context.Context) (*pb.GlobalSettings, error)
	updateSettings       func(ctx context.Context, req *pb.UpdateSettingsRequest) (*pb.GlobalSettings, error)
}

func (f *fakeBackend) Ping(ctx context.Context) error {
	if f.ping != nil {
		return f.ping(ctx)
	}
	return errNotImpl
}

func (f *fakeBackend) ResolveContext(ctx context.Context, workingDir string) (*pb.ResolveContextResponse, error) {
	if f.resolveContext != nil {
		return f.resolveContext(ctx, workingDir)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ValidateRepoPath(ctx context.Context, localPath string) (*pb.ValidateRepoPathResponse, error) {
	if f.validateRepoPath != nil {
		return f.validateRepoPath(ctx, localPath)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) RegisterRepo(ctx context.Context, req *pb.RegisterRepoRequest) (*pb.Repo, error) {
	if f.registerRepo != nil {
		return f.registerRepo(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) CloneAndRegisterRepo(ctx context.Context, req *pb.CloneAndRegisterRepoRequest) (*pb.Repo, error) {
	if f.cloneAndRegisterRepo != nil {
		return f.cloneAndRegisterRepo(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListRepos(ctx context.Context) ([]*pb.Repo, error) {
	if f.listRepos != nil {
		return f.listRepos(ctx)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) RemoveRepo(ctx context.Context, id string, shouldDiscardFiles bool) error {
	if f.removeRepo != nil {
		f.removeDiscardsFiles = shouldDiscardFiles
		return f.removeRepo(ctx, id)
	}
	return errNotImpl
}

func (f *fakeBackend) UpdateRepo(ctx context.Context, req *pb.UpdateRepoRequest) (*pb.Repo, error) {
	if f.updateRepo != nil {
		return f.updateRepo(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListRepoPRs(ctx context.Context, req *pb.ListRepoPRsRequest) ([]*pb.PRSummary, error) {
	if f.listRepoPRs != nil {
		return f.listRepoPRs(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListTrackerIssues(ctx context.Context, repoID, query, source string) ([]*pb.TrackerIssue, error) {
	if f.listTrackerIssues != nil {
		return f.listTrackerIssues(ctx, repoID, query, source)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) CreateSession(ctx context.Context, req *pb.CreateSessionRequest) (*CreateSessionResult, error) {
	if f.createSession != nil {
		return f.createSession(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) GetSession(ctx context.Context, id string) (*pb.Session, error) {
	if f.getSession != nil {
		return f.getSession(ctx, id)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) MintProofViewLink(ctx context.Context, req *pb.MintProofViewLinkRequest) (*pb.MintProofViewLinkResponse, error) {
	if f.mintProofViewLink != nil {
		return f.mintProofViewLink(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) GetOrganizationProofHosting(ctx context.Context, req *pb.GetOrganizationProofHostingRequest) (*pb.OrganizationProofHosting, error) {
	if f.getProofHosting != nil {
		return f.getProofHosting(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) SetOrganizationProofHosting(ctx context.Context, req *pb.SetOrganizationProofHostingRequest) (*pb.OrganizationProofHosting, error) {
	if f.setProofHosting != nil {
		return f.setProofHosting(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) GetProofPageLink(ctx context.Context, req *pb.GetProofPageLinkRequest) (*pb.GetProofPageLinkResponse, error) {
	if f.getProofPageLink != nil {
		return f.getProofPageLink(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListSessions(ctx context.Context, req *pb.ListSessionsRequest) ([]*pb.Session, error) {
	if f.listSessions != nil {
		return f.listSessions(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) StopSession(ctx context.Context, id string) (*pb.Session, error) {
	if f.stopSession != nil {
		return f.stopSession(ctx, id)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) PauseSession(ctx context.Context, id string) (*pb.Session, error) {
	if f.pauseSession != nil {
		return f.pauseSession(ctx, id)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ResumeSession(ctx context.Context, id string) (*pb.Session, error) {
	if f.resumeSession != nil {
		return f.resumeSession(ctx, id)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) RetrySession(ctx context.Context, id string) (*pb.Session, error) {
	if f.retrySession != nil {
		return f.retrySession(ctx, id)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) CloseSession(ctx context.Context, id string) (*pb.Session, error) {
	if f.closeSession != nil {
		return f.closeSession(ctx, id)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) MergeSession(ctx context.Context, id, matchHead string) (*pb.Session, string, error) {
	if f.mergeSession != nil {
		return f.mergeSession(ctx, id, matchHead)
	}
	return nil, "", errNotImpl
}

func (f *fakeBackend) RemoveSession(ctx context.Context, id string, shouldDiscardFiles bool) error {
	if f.removeSession != nil {
		f.removeDiscardsFiles = shouldDiscardFiles
		return f.removeSession(ctx, id)
	}
	return errNotImpl
}

func (f *fakeBackend) UpdateSession(ctx context.Context, req *pb.UpdateSessionRequest) (*pb.Session, error) {
	if f.updateSession != nil {
		return f.updateSession(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListSessionLabels(context.Context) ([]*pb.SessionLabel, error) {
	return nil, errNotImpl
}

func (f *fakeBackend) CreateSessionLabel(context.Context, *pb.CreateSessionLabelRequest) (*pb.SessionLabel, error) {
	return nil, errNotImpl
}

func (f *fakeBackend) UpdateSessionLabel(context.Context, *pb.UpdateSessionLabelRequest) (*pb.SessionLabel, error) {
	return nil, errNotImpl
}

func (f *fakeBackend) DeleteSessionLabel(context.Context, string) error {
	return errNotImpl
}

func (f *fakeBackend) SetSessionLabels(context.Context, string, []string) (*pb.Session, error) {
	return nil, errNotImpl
}

func (f *fakeBackend) LinkSessionPR(ctx context.Context, id, pr string) (*pb.Session, error) {
	if f.linkSessionPR != nil {
		return f.linkSessionPR(ctx, id, pr)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) RefreshSessionPR(ctx context.Context, req *pb.RefreshSessionPRRequest) (*pb.Session, error) {
	if f.refreshSessionPR != nil {
		return f.refreshSessionPR(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ArchiveSession(ctx context.Context, id string, shouldDiscardFiles bool) (*pb.Session, error) {
	if f.archiveSession != nil {
		f.archiveDiscardsFiles = shouldDiscardFiles
		return f.archiveSession(ctx, id)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ResurrectSession(ctx context.Context, id string) (*pb.Session, error) {
	if f.resurrectSession != nil {
		return f.resurrectSession(ctx, id)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) EmptyTrash(ctx context.Context, req *pb.EmptyTrashRequest) (int32, error) {
	if f.emptyTrash != nil {
		return f.emptyTrash(ctx, req)
	}
	return 0, errNotImpl
}

func (f *fakeBackend) RecordChat(ctx context.Context, req *pb.RecordChatRequest) (*pb.AgentChat, error) {
	if f.recordChat != nil {
		return f.recordChat(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListChats(ctx context.Context, sessionID string) ([]*pb.AgentChat, error) {
	if f.listChats != nil {
		return f.listChats(ctx, sessionID)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) UpdateChatTitle(ctx context.Context, agentSessionID, title string) error {
	if f.updateChatTitle != nil {
		return f.updateChatTitle(ctx, agentSessionID, title)
	}
	return errNotImpl
}

func (f *fakeBackend) DeleteChat(ctx context.Context, agentSessionID string) error {
	if f.deleteChat != nil {
		return f.deleteChat(ctx, agentSessionID)
	}
	return errNotImpl
}

func (f *fakeBackend) WakeChat(ctx context.Context, sessionID, agentSessionID string, forceFresh bool) (*pb.WakeChatResponse, error) {
	if f.wakeChat != nil {
		return f.wakeChat(ctx, sessionID, agentSessionID, forceFresh)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ReportChatStatus(ctx context.Context, statuses []*pb.ChatStatusReport) error {
	if f.reportChatStatus != nil {
		return f.reportChatStatus(ctx, statuses)
	}
	return errNotImpl
}

func (f *fakeBackend) GetChatStatuses(ctx context.Context, sessionID string) ([]*pb.ChatStatusEntry, error) {
	if f.getChatStatuses != nil {
		return f.getChatStatuses(ctx, sessionID)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) GetSessionStatuses(ctx context.Context, sessionIDs []string) ([]*pb.SessionStatusEntry, error) {
	if f.getSessionStatuses != nil {
		return f.getSessionStatuses(ctx, sessionIDs)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) GetChatTranscript(ctx context.Context, req *pb.GetChatTranscriptRequest) (*pb.GetChatTranscriptResponse, error) {
	if f.getChatTranscript != nil {
		return f.getChatTranscript(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) SendChatMessage(ctx context.Context, req *pb.SendChatMessageRequest) (*pb.SendChatMessageResponse, error) {
	if f.sendChatMessage != nil {
		return f.sendChatMessage(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) CreateCronJob(ctx context.Context, req *pb.CreateCronJobRequest) (*pb.CronJob, error) {
	if f.createCronJob != nil {
		return f.createCronJob(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListCronJobs(ctx context.Context) ([]*pb.CronJob, error) {
	if f.listCronJobs != nil {
		return f.listCronJobs(ctx)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) GetCronJob(ctx context.Context, id string) (*pb.CronJob, error) {
	if f.getCronJob != nil {
		return f.getCronJob(ctx, id)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) UpdateCronJob(ctx context.Context, req *pb.UpdateCronJobRequest) (*pb.CronJob, error) {
	if f.updateCronJob != nil {
		return f.updateCronJob(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) DeleteCronJob(ctx context.Context, id string) error {
	if f.deleteCronJob != nil {
		return f.deleteCronJob(ctx, id)
	}
	return errNotImpl
}

func (f *fakeBackend) RunCronJobNow(ctx context.Context, id string) (*pb.RunCronJobNowResponse, error) {
	if f.runCronJobNow != nil {
		return f.runCronJobNow(ctx, id)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) CreateGitHubCallback(ctx context.Context, req *pb.CreateGitHubCallbackRequest) (*pb.CreateGitHubCallbackResponse, error) {
	if f.createGithubCallback != nil {
		return f.createGithubCallback(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListGitHubCallbacks(ctx context.Context, req *pb.ListGitHubCallbacksRequest) ([]*pb.GitHubCallback, error) {
	if f.listGithubCallbacks != nil {
		return f.listGithubCallbacks(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) DeleteGitHubCallback(ctx context.Context, targetChatID, id string) (*pb.DeleteGitHubCallbackResponse, error) {
	if f.deleteGithubCallback != nil {
		if err := f.deleteGithubCallback(ctx, targetChatID, id); err != nil {
			return nil, err
		}
		return &pb.DeleteGitHubCallbackResponse{Outcome: "deleted"}, nil
	}
	return nil, errNotImpl
}

func (f *fakeBackend) CreateNote(ctx context.Context, req *pb.CreateNoteRequest) (*pb.Note, error) {
	if f.createNote != nil {
		return f.createNote(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) GetNote(ctx context.Context, repoID, id string) (*pb.Note, error) {
	if f.getNote != nil {
		return f.getNote(ctx, repoID, id)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListNotes(ctx context.Context, req *pb.ListNotesRequest) ([]*pb.Note, error) {
	if f.listNotes != nil {
		return f.listNotes(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) UpdateNote(ctx context.Context, repoID string, req *pb.UpdateNoteRequest) (*pb.Note, error) {
	if f.updateNote != nil {
		return f.updateNote(ctx, repoID, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) DeleteNote(ctx context.Context, repoID, id string) error {
	if f.deleteNote != nil {
		return f.deleteNote(ctx, repoID, id)
	}
	return errNotImpl
}

func (f *fakeBackend) CreateOrganizationNote(ctx context.Context, req *pb.CreateOrganizationNoteRequest) (*pb.OrganizationNote, error) {
	if f.createOrganizationNote != nil {
		return f.createOrganizationNote(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) GetOrganizationNote(ctx context.Context, req *pb.GetOrganizationNoteRequest) (*pb.OrganizationNote, error) {
	if f.getOrganizationNote != nil {
		return f.getOrganizationNote(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListOrganizationNotes(ctx context.Context, req *pb.ListOrganizationNotesRequest) (*pb.ListOrganizationNotesResponse, error) {
	if f.listOrganizationNotes != nil {
		return f.listOrganizationNotes(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) UpdateOrganizationNote(ctx context.Context, req *pb.UpdateOrganizationNoteRequest) (*pb.OrganizationNote, error) {
	if f.updateOrganizationNote != nil {
		return f.updateOrganizationNote(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) DeleteOrganizationNote(ctx context.Context, req *pb.DeleteOrganizationNoteRequest) error {
	if f.deleteOrganizationNote != nil {
		return f.deleteOrganizationNote(ctx, req)
	}
	return errNotImpl
}

func (f *fakeBackend) GetOrganizationNoteQuota(ctx context.Context, req *pb.GetOrganizationNoteQuotaRequest) (*pb.OrganizationNoteQuota, error) {
	if f.getOrganizationNoteQuota != nil {
		return f.getOrganizationNoteQuota(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) SendBroadcast(ctx context.Context, req *pb.SendBroadcastRequest) (*pb.SendBroadcastResponse, error) {
	if f.sendBroadcast != nil {
		return f.sendBroadcast(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListBroadcasts(ctx context.Context, req *pb.ListBroadcastsRequest) ([]*pb.Broadcast, error) {
	if f.listBroadcasts != nil {
		return f.listBroadcasts(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) DeleteBroadcast(ctx context.Context, id string) error {
	if f.deleteBroadcast != nil {
		return f.deleteBroadcast(ctx, id)
	}
	return errNotImpl
}

func (f *fakeBackend) CreateBroadcastSubscription(ctx context.Context, req *pb.CreateBroadcastSubscriptionRequest) (*pb.BroadcastSubscription, error) {
	if f.createBroadcastSubscription != nil {
		return f.createBroadcastSubscription(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListBroadcastSubscriptions(ctx context.Context, req *pb.ListBroadcastSubscriptionsRequest) ([]*pb.BroadcastSubscription, error) {
	if f.listBroadcastSubscriptions != nil {
		return f.listBroadcastSubscriptions(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) DeleteBroadcastSubscription(ctx context.Context, id string) error {
	if f.deleteBroadcastSubscription != nil {
		return f.deleteBroadcastSubscription(ctx, id)
	}
	return errNotImpl
}

func (f *fakeBackend) ListAgentAccounts(ctx context.Context, provider string, refresh bool) ([]*pb.AgentAccount, error) {
	if f.listAccounts != nil {
		return f.listAccounts(ctx, provider, refresh)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) AddAgentAccount(ctx context.Context, req *pb.AddAgentAccountRequest) (*pb.AgentAccount, error) {
	if f.addAccount != nil {
		return f.addAccount(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) UpdateAgentAccount(ctx context.Context, req *pb.UpdateAgentAccountRequest) (*pb.AgentAccount, error) {
	if f.updateAccount != nil {
		return f.updateAccount(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) RefreshAgentAccount(ctx context.Context, req *pb.RefreshAgentAccountRequest) (*pb.RefreshAgentAccountResponse, error) {
	if f.refreshAccount != nil {
		return f.refreshAccount(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) RemoveAgentAccount(ctx context.Context, id string, scope pb.SyncedAgentAccountRemovalScope) error {
	f.removeAccountCalls++
	f.removeAccountID = id
	f.removeAccountScope = scope
	if f.removeAccount != nil {
		return f.removeAccount(ctx, id, scope)
	}
	return errNotImpl
}

func (f *fakeBackend) TestAgentAccount(ctx context.Context, id string) (*pb.TestAgentAccountResponse, error) {
	if f.testAccount != nil {
		return f.testAccount(ctx, id)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) SwitchSessionAgentAccount(ctx context.Context, req *pb.SwitchSessionAgentAccountRequest) (*pb.SwitchSessionAgentAccountResponse, error) {
	if f.switchSessionAccount != nil {
		return f.switchSessionAccount(ctx, req)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListCheckSnapshots(ctx context.Context, sessionID string, limit int32) (*pb.ListCheckSnapshotsResponse, error) {
	if f.listCheckSnapshots != nil {
		return f.listCheckSnapshots(ctx, sessionID, limit)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) RepairDoctor(ctx context.Context) (*pb.RepairDoctorResponse, error) {
	if f.repairDoctor != nil {
		return f.repairDoctor(ctx)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) StartRepairWorkflow(ctx context.Context) (*pb.StartRepairWorkflowResponse, error) {
	if f.startRepairWorkflow != nil {
		return f.startRepairWorkflow(ctx)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListAgents(ctx context.Context) ([]*pb.AgentInfo, error) {
	if f.listAgents != nil {
		return f.listAgents(ctx)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) ListPlugins(ctx context.Context) ([]*pb.InstalledPlugin, error) {
	if f.listPlugins != nil {
		return f.listPlugins(ctx)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) GetSettings(ctx context.Context) (*pb.GlobalSettings, error) {
	if f.getSettings != nil {
		return f.getSettings(ctx)
	}
	return nil, errNotImpl
}

func (f *fakeBackend) UpdateSettings(ctx context.Context, req *pb.UpdateSettingsRequest) (*pb.GlobalSettings, error) {
	if f.updateSettings != nil {
		return f.updateSettings(ctx, req)
	}
	return nil, errNotImpl
}

// compile-time assertion that the fake satisfies Backend.
var _ Backend = (*fakeBackend)(nil)
