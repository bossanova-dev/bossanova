import BossCore
import BossCrypto
import Foundation

/// What a backend can do. Signed out, the local daemon has no organizations, saved views or
/// account settings; screens hide what the current backend lacks instead of asking which one it is.
public struct BackendCapabilities: OptionSet, Sendable, Hashable {
  public let rawValue: Int
  public init(rawValue: Int) { self.rawValue = rawValue }

  public static let organizations = BackendCapabilities(rawValue: 1 << 0)
  public static let multipleMachines = BackendCapabilities(rawValue: 1 << 1)
  public static let snooze = BackendCapabilities(rawValue: 1 << 2)
  /// Showing sessions' review pages.
  public static let proofLinks = BackendCapabilities(rawValue: 1 << 3)
  public static let accountSettings = BackendCapabilities(rawValue: 1 << 4)
  public static let answerQuestions = BackendCapabilities(rawValue: 1 << 5)
  public static let stopChats = BackendCapabilities(rawValue: 1 << 6)
  /// Registering a folder on this Mac as a repository.
  public static let localRepositories = BackendCapabilities(rawValue: 1 << 7)
  /// Attaching a file on this Mac to a chat by its path, since the agent runs here.
  public static let localFiles = BackendCapabilities(rawValue: 1 << 8)
  /// Uploading a file to a chat wherever its agent runs, for a send to name.
  public static let chatUploads = BackendCapabilities(rawValue: 1 << 9)
  /// Reading and acting on a machine's chats, transcripts, terminals and session actions.
  public static let machineContent = BackendCapabilities(rawValue: 1 << 10)
  /// Acting on sessions (rename, archive, merge, pause, resume, labels and snooze) on an enrolled device.
  public static let sessionActions = BackendCapabilities(rawValue: 1 << 11)
  /// This backend is the machine's own bossd over its local socket.
  public static let localSurface = BackendCapabilities(rawValue: 1 << 12)

  public static let all: BackendCapabilities = [
    .organizations, .multipleMachines, .snooze, .proofLinks, .accountSettings, .answerQuestions, .stopChats, .chatUploads,
    .machineContent, .sessionActions,
  ]
}

/// A request to start a session.
public struct NewSession: Sendable, Equatable {
  public enum Kind: String, Sendable, CaseIterable {
    case newPullRequest, existingPullRequest, issue, quickChat

    public var label: String {
      switch self {
      case .newPullRequest: "New pull request"
      case .existingPullRequest: "Existing pull request"
      case .issue: "Tracker issue"
      case .quickChat: "Quick chat"
      }
    }
  }

  public var kind: Kind
  public var repository: Repository
  public var machineID: String
  public var baseBranch: String
  public var title: String
  public var firstMessage: String
  public var pullRequest: Int?
  public var issue: IssueOption?
  /// The agent, model and effort; empty fields are the daemon's defaults.
  public var agent = AgentChoice()
  /// The machine's agent account to run on; nil lets the machine choose.
  public var accountID: String?

  public init(
    kind: Kind = .newPullRequest, repository: Repository, machineID: String, baseBranch: String,
    title: String = "", firstMessage: String = "", pullRequest: Int? = nil, issue: IssueOption? = nil
  ) {
    self.pullRequest = pullRequest
    self.issue = issue
    self.kind = kind
    self.repository = repository
    self.machineID = machineID
    self.baseBranch = baseBranch
    self.title = title
    self.firstMessage = firstMessage
  }

  /// What the session is called: the name it was given, else its issue's, else the start of the
  /// first message. bossd takes no session without one.
  public var name: String {
    let given = title.trimmingCharacters(in: .whitespacesAndNewlines)
    if !given.isEmpty { return given }
    if let issue { return "[\(issue.id)] \(issue.title)".trimmingCharacters(in: .whitespaces) }
    if let pullRequest { return "Pull request #\(pullRequest)" }
    let asked = SessionName.from(firstMessage)
    return asked.isEmpty ? kind == .quickChat ? kind.label : "New session" : asked
  }
}

/// Progress while a session starts: setup output lines, then the session or an error.
public enum SessionStartEvent: Sendable, Equatable {
  case output(String)
  case created(Session)
}

/// The one interface every screen uses. `CloudBackend` talks to bosso when signed in; the Mac
/// app's `LocalDaemonBackend` talks to bossd over its socket when signed out; `FakeBackend` serves
/// tests and previews. Reads are polled or streamed by the shared keys; writes are plain calls.
public protocol BossBackend: StackBackend, ContinueBackend, OfferBackend {
  var capabilities: BackendCapabilities { get }
  /// Whether reads travel over the network, so a change of network path can strand them.
  var crossesNetwork: Bool { get }
  /// Makes later requests open new connections, after the ones held may have died.
  func renewConnections()

  func sessions() async throws -> SessionList
  /// The session list, live: an answer when it opens, and each time a session changes or nothing has
  /// for a while. Nil, or `.unsupported`, where the list can only be polled.
  func sessionChanges() -> AsyncThrowingStream<SessionList, Error>?
  func session(id: String) async throws -> Session
  /// The session's chats, live: a new value whenever a chat or its status changes.
  func chats(sessionID: String) -> AsyncThrowingStream<ChatList, Error>
  func transcript(sessionID: String, chatID: String) async throws -> Transcript
  /// The newest `limit` messages, for a caller that needs no more.
  func transcript(sessionID: String, chatID: String, limit: Int) async throws -> Transcript
  /// The transcript for a reader that stays. A read that names the answer before it is held until
  /// there is something newer, `TranscriptPage.hold` at most, and is then sent only that.
  func transcript(sessionID: String, chatID: String, after last: TranscriptPage?) async throws -> TranscriptPage
  /// The newest messages of one stretch between agents, which the transcript has as one entry.
  func agentTurns(sessionID: String, chatID: String, id: String) async throws -> Transcript
  func machines() async throws -> [Machine]
  /// The caller's registered machines that are not connected, which only a cloud records.
  func offlineMachines() async throws -> [Machine]
  /// The registered machines that are offline, as far as the session and machine reads already made
  /// can tell, for the sessions page. `isListFailing` says the latest machine read failed.
  func machinePresence(isListFailing: Bool) async -> OfflineMachines
  /// Removes a machine from the account; `boss login` on it adds it again.
  func removeMachine(id: String) async throws
  func repositories() async throws -> [Repository]
  func organizations() async throws -> [Organization]

  func renameSession(id: String, title: String) async throws
  /// Designates the session the operator's orchestrator, or removes the designation.
  func setOrchestrator(id: String, on: Bool) async throws
  /// Without `discardFiles` the daemon refuses, with `.losesFiles`, an archive that would delete
  /// files held nowhere else.
  /// False when the session's computer archives it only once every chat in it is at rest.
  @discardableResult func archiveSession(id: String, discardFiles: Bool) async throws -> Bool
  /// The operator merge; a refused approval is an outcome, a failed merge an error.
  func merge(_ request: MergeRequest) async throws -> MergeOutcome
  func pauseSession(id: String) async throws
  func resumeSession(id: String) async throws
  func resumeSessionRun(id: String) async throws
  /// Takes the session's draft pull request out of draft.
  func markPullRequestReady(sessionID: String) async throws
  /// Snoozes until the session changes, or at most for `term`. Returns the term the server
  /// stored, which an older one may not have limited as asked.
  @discardableResult
  func snoozeSession(id: String, term: SnoozeTerm) async throws -> SnoozeTerm
  func unsnoozeSession(id: String) async throws
  /// Sends a message, and the uploaded files it names, and says whether the agent is known to have
  /// it. With `shouldHoldIfBlocked` the daemon keeps it when the terminal cannot take it, so only a
  /// screen that draws held replies asks.
  func sendMessage(
    sessionID: String, chatID: String, text: String, uploadIDs: [String], shouldHoldIfBlocked: Bool
  ) async throws -> SendOutcome
  /// Takes back a held reply, or clears one not sent; nil when the daemon no longer holds it.
  func withdrawHeldReply(sessionID: String, chatID: String, replyID: String) async throws -> HeldReply?
  /// Reads one part, from `offset`, of a file sent with a message. `.notFound` when the chat's
  /// computer no longer has it, `.unsupported` when it runs a bossd that cannot send it.
  func readChatFile(sessionID: String, chatID: String, name: String, offset: Int) async throws -> ChatFilePart
  /// Where the chat's reply box uploads files, when the backend has `.chatUploads`.
  func uploadChannel(sessionID: String, chatID: String, daemonID: String) -> (any ChatUploadChannel)?
  /// The chat's terminal through the cloud, for a chat on another machine; nil where a terminal
  /// opens only on its own machine.
  func terminalChannel(sessionID: String, chatID: String, daemonID: String) -> (any ChatTerminalChannel)?
  /// Brings back a chat on this machine whose terminal ended (stopped, or reaped while idle) and
  /// names the tmux session it now runs in; nil where the backend cannot wake a chat here.
  func wakeChat(sessionID: String, chatID: String) async throws -> String?
  /// Answers the question; throws when the agent still shows it afterwards.
  func answerQuestion(sessionID: String, chatID: String, questionID: String, answer: QuestionAnswer) async throws
  /// Answers what a chat registered that it needs the person for, or with no answer dismisses it.
  /// False when it had been answered or dismissed already.
  func closeTask(_ task: HumanTask, sessionID: String, answer: String?) async throws -> Bool
  /// Hands a task to a member of the session's organization.
  func assignTask(_ task: HumanTask, sessionID: String, to member: OrganizationMember) async throws
  func stopChat(sessionID: String, chatID: String) async throws
  /// Records a chat under the given id on the chosen agent, or keeps the one already recorded
  /// under it.
  func recordChat(sessionID: String, chatID: String, title: String, agent: AgentChoice) async throws
  func renameChat(sessionID: String, chatID: String, title: String) async throws
  func deleteChat(sessionID: String, chatID: String) async throws
  /// The session's deleted chats, which wait until restored or the session is deleted.
  func trashedChats(sessionID: String) async throws -> [Chat]
  func restoreChat(sessionID: String, chatID: String) async throws
  /// The caller's own archived sessions, newest first, and any organization that could not be read.
  func trashedSessions() async throws -> TrashedSessions
  /// Brings an archived session back on its branch with a new worktree.
  func restoreSession(id: String) async throws -> RestoredSession
  /// Deletes an archived session and its chats for good, and its local branch unless that holds
  /// commits that are not anywhere else.
  func deleteSession(id: String) async throws
  /// Deletes every archived session the caller's machines hold; returns how many went.
  func emptyTrash() async throws -> Int
  func startSession(_ request: NewSession) -> AsyncThrowingStream<SessionStartEvent, Error>
  func setServing(sessionID: String, on: Bool) async throws
  /// Restarts a chat under another of its machine's accounts, taking its conversation along, even
  /// one that is at work.
  func switchAccount(sessionID: String, chatID: String, accountID: String) async throws

  func timeline(sessionID: String) async throws -> [TimelineStep]
  /// The labels a session on `machineID` can carry.
  func labels(machineID: String) async throws -> [SessionLabel]
  func setLabels(sessionID: String, labelIDs: [String]) async throws
  func createLabel(machineID: String, name: String, color: String) async throws -> SessionLabel
  /// Sends a session waiting on review back to repair with the operator's note, guarded by the
  /// head and proof the operator looked at.
  func sendBack(_ session: Session, note: String) async throws
  /// Starts a chat titled `title` whose first message is `firstMessage`.
  /// Starts a chat on the given agent, model and effort (empty fields inherit the session's) and
  /// sends it the first message. Returns its id.
  func newChat(sessionID: String, title: String, firstMessage: String, agent: AgentChoice) async throws -> String

  /// A link that shows the session's review page to this viewer, or nil when it has none.
  func proofViewURL(_ session: Session) async throws -> URL?

  func checkRepository(path: String) async throws -> RepoCheck
  func registerRepository(path: String, name: String) async throws -> Repository
  /// Clones a repository to a folder on this machine and registers it; a folder that already holds
  /// a checkout of the same origin is registered as it is.
  func cloneRepository(_ repository: Repository, to path: String) async throws -> Repository

  func scheduledJobs() async throws -> [ScheduledJob]
  func setJobEnabled(_ job: ScheduledJob, _ enabled: Bool) async throws
  /// Runs a job now; returns why it was skipped, if it was.
  func runJobNow(_ job: ScheduledJob) async throws -> String?
  /// Creates the job when its id is empty, else saves its name, prompt, schedule, time zone and
  /// whether it is on. Returns it as stored.
  func saveJob(_ job: ScheduledJob) async throws -> ScheduledJob
  func deleteJob(_ job: ScheduledJob) async throws

  /// Every rotation account on a machine; `refresh` has it probe each one's usage first.
  func agentAccounts(machineID: String, refresh: Bool) async throws -> [AgentAccountInfo]
  /// The account registry the caller's daemons share, and the links it suggests.
  func syncedAgentAccounts() async throws -> SyncedAccounts
  /// Registers an account on a machine. The credential goes once to its keyring and is never
  /// returned.
  func addAgentAccount(machineID: String, provider: String, label: String, priority: Int, credential: Data) async throws
  func updateAgentAccount(machineID: String, id: String, _ edit: AgentAccountEdit) async throws
  /// Deletes the account and its credential from the machine's keyring.
  func removeAgentAccount(machineID: String, id: String) async throws
  /// Checks the stored credential live with its provider.
  func testAgentAccount(machineID: String, id: String) async throws -> AccountTestResult
  /// Saves a synced account's shared settings against the version it was read at. When another
  /// change got there first nothing is saved, and the account as it now stands comes back to
  /// review.
  func updateSyncedAgentAccount(_ account: SyncedAgentAccount, _ edit: SyncedAccountEdit) async throws -> SyncedAgentAccount?
  /// Makes two registry accounts one, keeping `keepID`'s settings.
  func linkSyncedAgentAccounts(keepID: String, mergeID: String) async throws
  /// Records that two accounts are not the same, so the registry stops suggesting the link.
  func separateSyncedAgentAccounts(firstID: String, secondID: String) async throws
  /// The agent runners a machine has.
  func agents(machineID: String) async throws -> [String]
  /// The models an agent offers on a machine; empty where the backend cannot list them.
  func agentModels(machineID: String, agent: String) async throws -> [AgentModel]

  /// The public registry's agents this machine can add, and where it stands with each.
  func addableAgents(machineID: String) async throws -> [AddableAgent]
  /// Adds an agent, or gives one a key; returns the name it runs under. A download goes on after
  /// this returns, and `addableAgents` says how far it is.
  func saveAgent(machineID: String, _ change: AgentChange) async throws -> String
  /// Takes an added agent and its keys away. Its open chats end; their history stays.
  func removeAgent(machineID: String, name: String) async throws

  /// The Bossanova software a computer runs. It may look for a newer release first.
  func software(machineID: String) async throws -> MachineSoftware
  /// Starts installing the newest release, which restarts the computer's Bossanova; `software` says
  /// how it goes.
  func updateSoftware(machineID: String) async throws -> MachineSoftware
  /// Restarts a computer's Bossanova on the version it has.
  func restartMachine(id: String) async throws -> MachineSoftware
  /// Signs in to an agent's provider with the provider's own program on the machine. An
  /// `accountID` signs in to that account again; none adds one. Follow it with `agentSignIn`.
  func startAgentSignIn(machineID: String, provider: String, accountID: String) async throws -> AgentSignIn
  func agentSignIn(machineID: String, id: String) async throws -> AgentSignIn
  /// Passes on the code the provider's page showed.
  func submitAgentSignInCode(machineID: String, id: String, code: String) async throws -> AgentSignIn
  func cancelAgentSignIn(machineID: String, id: String) async throws

  func pullRequests(_ repo: Repository, machineID: String) async throws -> [PullRequestOption]
  func issues(_ repo: Repository, machineID: String, query: String) async throws -> [IssueOption]

  func machineSettings(machineID: String) async throws -> MachineSettings
  func updateMachineSettings(machineID: String, _ settings: MachineSettings) async throws
  /// Changes the machine's "encryption required" switch outside the settings form; returns the
  /// stored settings so callers can detect an older daemon that ignored the field.
  func setEncryptionRequired(machineID: String, _ on: Bool) async throws -> MachineSettings

  func repoSettings(_ repo: Repository, machineID: String) async throws -> RepoSettings
  func updateRepoSettings(_ repo: Repository, machineID: String, _ settings: RepoSettings) async throws
  /// How fast the repository's changes on GitHub show.
  func gitHubUpdates(_ repo: Repository) async throws -> GitHubUpdates
  /// GitHub's page for installing the GitHub App, or confirming it.
  func gitHubInstallURL() async throws -> URL
  /// `origin` as `GitHubUpdates.Speed.instant` names it.
  func turnOffInstantUpdates(origin: String) async throws

  func notes(organizationID: String) async throws -> [OrganizationNote]
  func addNote(organizationID: String, body: String) async throws
  func deleteNote(organizationID: String, id: String) async throws
  func members(organizationID: String) async throws -> [OrganizationMember]
  /// The organization's note writes this hour, and its hourly limit.
  func noteQuota(organizationID: String) async throws -> NoteQuota
  /// Refused for the caller's own role, or for the last owner; the error says which.
  func setMemberRole(organizationID: String, _ member: OrganizationMember, isOwner: Bool) async throws
  /// Removes a member, or revokes an invitation.
  func removeMember(organizationID: String, _ member: OrganizationMember) async throws
  func inviteMember(organizationID: String, email: String, isOwner: Bool) async throws
  func createOrganization(name: String) async throws -> Organization
  /// The preferences a signed-in person keeps with their account. Signed out they live on this Mac.
  func accountPreferences() async throws -> AccountPreferences
  /// The organization's triggers, by name.
  func triggers(organizationID: String) async throws -> [OrgTrigger]
  /// GitHub event ids to their display names, from the trigger catalog.
  func triggerEventNames() async throws -> [String: String]
  func setTriggerEnabled(id: String, _ on: Bool) async throws
  func deleteTrigger(id: String) async throws
  /// Replaces an HTTP trigger's signing secret and returns the new one, shown once.
  func rotateTriggerSecret(id: String) async throws -> String
  /// The trigger's latest runs, newest first.
  func triggerRuns(id: String) async throws -> [TriggerRun]
  /// The organization's session webhooks. Owners only.
  func webhooks(organizationID: String) async throws -> [OrgWebhook]
  /// The payload formats and the events a webhook can send.
  func webhookChoices(organizationID: String) async throws -> (formats: [WebhookChoice], events: [WebhookChoice])
  /// Creates a webhook and returns its signing secret, shown once, or saves changes to `existing`.
  func saveWebhook(organizationID: String, _ draft: WebhookDraft, existing: OrgWebhook?) async throws -> (webhook: OrgWebhook, secret: String?)
  func setWebhookEnabled(organizationID: String, id: String, _ on: Bool) async throws
  func deleteWebhook(organizationID: String, id: String) async throws
  /// Replaces the signing secret and returns the new one, shown once.
  func rotateWebhookSecret(organizationID: String, id: String) async throws -> String
  /// Sends one test event of `eventType` and returns its delivery.
  func sendWebhookTest(organizationID: String, id: String, eventType: String) async throws -> WebhookDelivery
  /// The latest deliveries, newest first.
  func webhookDeliveries(organizationID: String, id: String) async throws -> [WebhookDelivery]
  func renameOrganization(id: String, name: String) async throws
  /// Owners only.
  func billing(organizationID: String) async throws -> OrgBilling
  /// The person's Free plan; nil with paid access, or on a server without one.
  func freePlan() async throws -> FreePlan?
  /// Gives the place for a phone or browser to this device.
  func takeFreeDevicePlace() async throws -> FreePlan?
  /// Gives the place for a computer to this one.
  func showComputer(id: String) async throws -> FreePlan?
  /// A Stripe billing portal session, which returns to `returnURL`.
  func billingPortalURL(organizationID: String, returnURL: URL) async throws -> URL
  func proofHosting(organizationID: String) async throws -> ProofHosting
  /// Owners only. Returns the hosting as stored.
  func setProofHosting(organizationID: String, _ hosting: ProofHosting) async throws -> ProofHosting
  func setMemberSessionSharing(organizationID: String, _ on: Bool) async throws
  /// Refused for the last owner, or while members or a subscription remain; the error says which.
  func leaveOrganization(id: String) async throws
  func deleteOrganization(id: String) async throws
  /// The person's API tokens in every organization.
  func apiTokens() async throws -> [APIToken]
  /// Every permission, and those the person holds in their current organization.
  func permissions() async throws -> (all: [PermissionSpec], effective: [String])
  /// Creates a token and returns its plaintext, shown once.
  func createAPIToken(name: String, organizationID: String, permissions: [String], expiresAt: Date?) async throws -> String
  func revokeAPIToken(id: String) async throws
  /// The browsers the person registered for encrypted terminals. Registering is not approval:
  /// each machine approves a browser itself, through `ViewerApprovals`.
  func viewerDevices() async throws -> [ViewerDevice]
  /// Deletes a browser's registration; machines that approved it keep trusting it until revoked.
  func deleteViewerDevice(id: String) async throws
  /// The GitHub login linked to the person's account, or nil when none is.
  func githubLogin() async throws -> String?
  /// Renames the person; returns the name as stored.
  func renameUser(_ name: String) async throws -> String
  /// What deleting the signed-in account would do. Reading it changes nothing.
  func accountDeletion() async throws -> AccountDeletion
  /// Deletes the account for good. `email` is the address the person was shown; the cloud refuses
  /// when this backend is signed in to another, or signed in too long ago.
  func deleteAccount(email: String) async throws
  /// Saves the fields the patch sets.
  func updateAccountPreferences(_ patch: PreferencesPatch) async throws
  /// Sends this phone a notification when a session starts needing the person, or, for
  /// `.liveStatus`, keeps one Lock Screen card up to date and, for `.liveStatusStart`, starts one. `token` is the one Apple gave the app for
  /// it, and `isSandbox` says a development build asked.
  func registerPushDevice(token: String, isSandbox: Bool, purpose: PushPurpose) async throws
  func unregisterPushDevice(token: String) async throws
  /// The keys this phone opens encrypted sessions with, to leave for its notification extension.
  /// Empty when it holds none, and an error when that could not be learned.
  func contentKeys() async throws -> [KeyRef: Data]

  func savedViews() async throws -> SavedViews
  func createSavedView(
    name: String, description: String, filter: FacetFilter, display: ViewDisplayOptions
  ) async throws -> SavedView
  /// Saves `filter` over a saved view's own; returns the view as stored.
  func updateSavedViewFilter(id: String, filter: FacetFilter) async throws -> SavedView
  /// Saves `change` over a saved view's grouping and sub-sessions, taking `fallback` for a part it
  /// never held; returns the view as stored.
  func updateSavedViewDisplay(
    id: String, change: ViewDisplayOptions, fallback: ViewDisplayOptions
  ) async throws -> SavedView
  func deleteSavedView(id: String) async throws
  /// Puts the views' tabs in this order on every device: every view's target, built-in ones too.
  func reorderViewTabs(_ targets: [String]) async throws

  /// Favorite targets in sidebar order: `builtin:needs`, `quick:org=…&repo=…`, `view:<id>`.
  func favorites() async throws -> [String]
  func setFavorite(_ target: String) async throws
  func removeFavorite(_ target: String) async throws
}

/// Favorites kept on this Mac, for a backend with no account to sync them to.
public struct LocalFavorites: @unchecked Sendable {
  let defaults: UserDefaults
  let key = "favorites"

  public init(defaults: UserDefaults = .standard) {
    self.defaults = defaults
  }

  public func list() -> [String] { defaults.stringArray(forKey: key) ?? [] }

  public func add(_ target: String) {
    var l = list()
    if !l.contains(target) { l.append(target) }
    defaults.set(l, forKey: key)
  }

  public func remove(_ target: String) {
    defaults.set(list().filter { $0 != target }, forKey: key)
  }
}

public struct BackendError: Error, Sendable, Equatable, LocalizedError {
  public enum Kind: Sendable, Equatable {
    /// forbidden: signed in, but not allowed, such as a feature the organization's plan lacks.
    /// refused: a schedule write turned down for a failed precondition, an invalid argument or a
    /// spent allowance; its message says what to do.
    /// losesFiles: an archive that would delete files; the message says what would go.
    /// indefinite: it failed in a way that does not say whether the machine acted on it, as an
    /// internal error or a canceled call does.
    case unsupported, notFound, unauthenticated, forbidden, offline, refused, losesFiles, indefinite, failed
  }

  public var kind: Kind
  public var message: String
  /// The request never left this device: it had no network, or no bossd here to connect to. Nothing
  /// it asked for has happened.
  public var neverLeft: Bool

  public init(_ kind: Kind, _ message: String, neverLeft: Bool = false) {
    self.kind = kind
    self.message = PlainErrors.words(message)
    self.neverLeft = neverLeft
  }

  public var errorDescription: String? { message }

  public static func unsupported(_ what: String) -> BackendError {
    BackendError(.unsupported, "\(what) is not available here")
  }

  /// Another of the person's devices wrote something this Mac's version cannot read.
  public static let updateNeeded = BackendError(
    .failed, "Another of your devices is on a newer version of Bossanova. Update this Mac, then try again.")

  public static let questionStillShown = BackendError(
    .failed, "The answer was sent, but the agent still shows the question. Open its terminal to check.")

  /// The computer refused an answer because the agent no longer asks that.
  public var isQuestionGone: Bool { message.contains("no longer waiting on this question") }

  public static let questionMovedOn = BackendError(
    .failed, "That question is no longer open, so your answer wasn’t sent. The chat shows what’s next.")

  public static let answerMissed = BackendError(
    .failed, "Your answer didn’t get through. Try again, or answer in the terminal.")

  /// ErrHumanTaskClosed's words in services/bossd/internal/domain/human_task.go.
  private static let taskClosed = "already answered or canceled"

  /// Whether `close` closed the task; false when somebody or something else had.
  public static func unlessTaskClosed(_ close: () async throws -> Void) async throws -> Bool {
    do {
      try await close()
      return true
    } catch let error as BackendError where error.message.contains(taskClosed) {
      return false
    }
  }

  public static let deviceNotVerified = BackendError(
    .forbidden,
    "\(ThisDevice.subject) can’t open chats, terminals or transcripts on your other computers until you approve it. Open Settings → Security & access → Approve \(ThisDevice.words).")

  /// The account requires approved devices and none has approved this Mac yet.
  public static let deviceNotApproved = BackendError(
    .forbidden, "\(ThisDevice.subject) needs approval from one of your other devices before it can show sessions.")

  /// Another phone or browser has the Free plan's place, which can move here at any time.
  public static let deviceNeedsPlace = BackendError(
    .forbidden, "Another phone or browser is in use. Free covers one at a time.")
}

extension BossBackend {
  public var crossesNetwork: Bool { true }
  public func renewConnections() {}

  public func sessionChanges() -> AsyncThrowingStream<SessionList, Error>? { nil }

  public func archiveSession(id: String) async throws {
    try await archiveSession(id: id, discardFiles: false)
  }

  public func offlineMachines() async throws -> [Machine] { [] }

  /// Only a cloud records machines that are not connected.
  public func machinePresence(isListFailing: Bool) async -> OfflineMachines { OfflineMachines(facts: .known) }

  public func removeMachine(id: String) async throws { throw BackendError.unsupported("Removing a computer") }

  public func wakeChat(sessionID: String, chatID: String) async throws -> String? { nil }

  public func sendMessage(sessionID: String, chatID: String, text: String, uploadIDs: [String]) async throws -> SendOutcome {
    try await sendMessage(sessionID: sessionID, chatID: chatID, text: text, uploadIDs: uploadIDs, shouldHoldIfBlocked: false)
  }

  public func sendMessage(sessionID: String, chatID: String, text: String) async throws -> SendOutcome {
    try await sendMessage(sessionID: sessionID, chatID: chatID, text: text, uploadIDs: [])
  }
}

extension BossBackend {
  public func newChat(sessionID: String, title: String, firstMessage: String) async throws -> String {
    try await newChat(sessionID: sessionID, title: title, firstMessage: firstMessage, agent: AgentChoice())
  }

  public func newChat(sessionID: String, firstMessage: String) async throws -> String {
    try await newChat(sessionID: sessionID, title: "chat", firstMessage: firstMessage)
  }

  /// Starts a just-created session's first chat with the composer's message, as the web does once
  /// its create stream ends: bossd creates an interactive session idle, with no agent. The cloud
  /// routes a new session only after its daemon next reports and answers NotFound until then, so a
  /// NotFound is retried until `routeWait` runs out.
  public func startFirstChat(
    sessionID: String, firstMessage: String, agent: AgentChoice,
    routeWait: Duration = .seconds(5), poll: Duration = .milliseconds(250)
  ) async throws -> String {
    let deadline = ContinuousClock.now + routeWait
    while true {
      do {
        return try await newChat(sessionID: sessionID, title: "chat", firstMessage: firstMessage, agent: agent)
      } catch let e as BackendError where e.kind == .notFound && ContinuousClock.now < deadline {
        try await Task.sleep(for: poll)
      }
    }
  }
}

/// Records a chat whose id the caller derived, so it may already exist: as a row, or as a stopped
/// chat's saved conversation. Either is resumed; only a chat that never existed (NotFound) starts
/// fresh, since a fresh start under a used id discards its conversation. A fresh start that loses
/// a race to another client resumes the chat that client made.
public func recordDerivedChat(_ record: (_ resume: Bool) async throws -> Void) async throws {
  do {
    try await record(true)
    return
  } catch let e as BackendError where e.kind == .notFound {}
  do {
    try await record(false)
  } catch let fresh {
    do { try await record(true) } catch _ { throw fresh }
  }
}

/// Saved views kept on this Mac, for a backend with no account to sync them to.
public struct LocalSavedViews: @unchecked Sendable {
  let defaults: UserDefaults
  let key = "savedViews"
  let tabsKey = "viewTabs"

  public init(defaults: UserDefaults = .standard) {
    self.defaults = defaults
  }

  public func list() -> [SavedView] {
    guard let data = defaults.data(forKey: key) else { return [] }
    return (try? JSONDecoder().decode([SavedView].self, from: data)) ?? []
  }

  public func add(
    name: String, description: String, filter: FacetFilter, display: ViewDisplayOptions? = nil
  ) -> SavedView {
    let v = SavedView(
      id: UUID().uuidString.lowercased(), name: name, description: description, filter: filter, display: display)
    save(list() + [v])
    return v
  }

  public func remove(id: String) { save(list().filter { $0.id != id }) }

  /// The views with the order of every tab.
  public var ordered: SavedViews { SavedViews(list(), tabs: defaults.stringArray(forKey: tabsKey) ?? []) }

  /// Puts every tab in the order of `targets`.
  public func reorder(_ targets: [String]) { defaults.set(targets, forKey: tabsKey) }

  /// Replaces a view's filter; nil when no view has the id.
  public func update(id: String, filter: FacetFilter) -> SavedView? {
    var views = list()
    guard let i = views.firstIndex(where: { $0.id == id }) else { return nil }
    views[i].filter = filter
    save(views)
    return views[i]
  }

  /// Changes a view's grouping and sub-sessions; nil when no view has the id.
  public func update(id: String, change: ViewDisplayOptions, fallback: ViewDisplayOptions) -> SavedView? {
    var views = list()
    guard let i = views.firstIndex(where: { $0.id == id }) else { return nil }
    views[i].display = (views[i].display ?? ViewDisplayOptions()).applying(change, fallback: fallback)
    save(views)
    return views[i]
  }

  /// Moves the views saved on this Mac while signed out into the account, so they show on the web
  /// and other Macs. A view the account already has under the same name and filter is not saved
  /// twice; each local copy goes once the account has it, so a failed save keeps it for next time.
  public func moveAll(to account: any BossBackend) async {
    let local = list()
    guard !local.isEmpty, let existing = try? await account.savedViews() else { return }
    for v in local {
      var isSaved = existing.contains { $0.name == v.name && $0.filter == v.filter }
      if !isSaved {
        isSaved =
          (try? await account.createSavedView(
            name: v.name, description: v.description, filter: v.filter, display: v.display ?? ViewDisplayOptions())) != nil
      }
      if isSaved { remove(id: v.id) }
    }
  }

  func save(_ views: [SavedView]) {
    if let data = try? JSONEncoder().encode(views) { defaults.set(data, forKey: key) }
  }
}

extension BossBackend {
  public func notes(organizationID: String) async throws -> [OrganizationNote] { throw BackendError.unsupported("Notes") }
  public func addNote(organizationID: String, body: String) async throws { throw BackendError.unsupported("Notes") }
  public func deleteNote(organizationID: String, id: String) async throws { throw BackendError.unsupported("Notes") }
  public func members(organizationID: String) async throws -> [OrganizationMember] { throw BackendError.unsupported("Members") }
  public func assignTask(_ task: HumanTask, sessionID: String, to member: OrganizationMember) async throws {
    throw BackendError.unsupported("Assigning a task")
  }
  public func noteQuota(organizationID: String) async throws -> NoteQuota { throw BackendError.unsupported("Notes") }
  public func setMemberRole(organizationID: String, _ member: OrganizationMember, isOwner: Bool) async throws {
    throw BackendError.unsupported("Members")
  }
  public func removeMember(organizationID: String, _ member: OrganizationMember) async throws { throw BackendError.unsupported("Members") }
  public func inviteMember(organizationID: String, email: String, isOwner: Bool) async throws { throw BackendError.unsupported("Members") }
  public func createOrganization(name: String) async throws -> Organization { throw BackendError.unsupported("Organizations") }
  public func agentAccounts(machineID: String) async throws -> [AgentAccountInfo] { try await agentAccounts(machineID: machineID, refresh: false) }
  public func addableAgents(machineID: String) async throws -> [AddableAgent] { throw BackendError.unsupported("Adding agents") }
  public func saveAgent(machineID: String, _ change: AgentChange) async throws -> String { throw BackendError.unsupported("Adding agents") }
  public func removeAgent(machineID: String, name: String) async throws { throw BackendError.unsupported("Removing agents") }
  public func software(machineID: String) async throws -> MachineSoftware { throw BackendError.unsupported("Updating a computer") }
  public func updateSoftware(machineID: String) async throws -> MachineSoftware { throw BackendError.unsupported("Updating a computer") }
  public func restartMachine(id: String) async throws -> MachineSoftware { throw BackendError.unsupported("Restarting a computer") }
  public func startAgentSignIn(machineID: String, provider: String, accountID: String) async throws -> AgentSignIn {
    throw BackendError.unsupported("Signing in to agents")
  }
  public func agentSignIn(machineID: String, id: String) async throws -> AgentSignIn { throw BackendError.unsupported("Signing in to agents") }
  public func submitAgentSignInCode(machineID: String, id: String, code: String) async throws -> AgentSignIn {
    throw BackendError.unsupported("Signing in to agents")
  }
  public func cancelAgentSignIn(machineID: String, id: String) async throws { throw BackendError.unsupported("Signing in to agents") }
  public func syncedAgentAccounts() async throws -> SyncedAccounts { throw BackendError.unsupported("Synced accounts") }
  public func addAgentAccount(machineID: String, provider: String, label: String, priority: Int, credential: Data) async throws {
    throw BackendError.unsupported("Adding accounts")
  }
  public func updateAgentAccount(machineID: String, id: String, _ edit: AgentAccountEdit) async throws {
    throw BackendError.unsupported("Editing accounts")
  }
  public func removeAgentAccount(machineID: String, id: String) async throws { throw BackendError.unsupported("Removing accounts") }
  public func testAgentAccount(machineID: String, id: String) async throws -> AccountTestResult {
    throw BackendError.unsupported("Testing accounts")
  }
  public func updateSyncedAgentAccount(_ account: SyncedAgentAccount, _ edit: SyncedAccountEdit) async throws -> SyncedAgentAccount? {
    throw BackendError.unsupported("Synced accounts")
  }
  public func linkSyncedAgentAccounts(keepID: String, mergeID: String) async throws { throw BackendError.unsupported("Synced accounts") }
  public func separateSyncedAgentAccounts(firstID: String, secondID: String) async throws {
    throw BackendError.unsupported("Synced accounts")
  }
  public func triggers(organizationID: String) async throws -> [OrgTrigger] { throw BackendError.unsupported("Triggers") }
  public func triggerEventNames() async throws -> [String: String] { [:] }
  public func setTriggerEnabled(id: String, _ on: Bool) async throws { throw BackendError.unsupported("Triggers") }
  public func deleteTrigger(id: String) async throws { throw BackendError.unsupported("Triggers") }
  public func rotateTriggerSecret(id: String) async throws -> String { throw BackendError.unsupported("Triggers") }
  public func triggerRuns(id: String) async throws -> [TriggerRun] { throw BackendError.unsupported("Triggers") }
  /// Without an account the computer asks GitHub itself.
  public func gitHubUpdates(_ repo: Repository) async throws -> GitHubUpdates { GitHubUpdates(speed: .withinAMinute, needsCloud: true) }
  public func gitHubInstallURL() async throws -> URL { throw BackendError.unsupported("Instant updates") }
  public func turnOffInstantUpdates(origin: String) async throws { throw BackendError.unsupported("Instant updates") }
  public func webhooks(organizationID: String) async throws -> [OrgWebhook] { throw BackendError.unsupported("Webhooks") }
  public func webhookChoices(organizationID: String) async throws -> (formats: [WebhookChoice], events: [WebhookChoice]) {
    throw BackendError.unsupported("Webhooks")
  }
  public func saveWebhook(organizationID: String, _ draft: WebhookDraft, existing: OrgWebhook?) async throws -> (webhook: OrgWebhook, secret: String?) {
    throw BackendError.unsupported("Webhooks")
  }
  public func setWebhookEnabled(organizationID: String, id: String, _ on: Bool) async throws { throw BackendError.unsupported("Webhooks") }
  public func deleteWebhook(organizationID: String, id: String) async throws { throw BackendError.unsupported("Webhooks") }
  public func rotateWebhookSecret(organizationID: String, id: String) async throws -> String { throw BackendError.unsupported("Webhooks") }
  public func sendWebhookTest(organizationID: String, id: String, eventType: String) async throws -> WebhookDelivery {
    throw BackendError.unsupported("Webhooks")
  }
  public func webhookDeliveries(organizationID: String, id: String) async throws -> [WebhookDelivery] { throw BackendError.unsupported("Webhooks") }
  public func renameOrganization(id: String, name: String) async throws { throw BackendError.unsupported("Organizations") }
  public func billing(organizationID: String) async throws -> OrgBilling { throw BackendError.unsupported("Billing") }
  public func freePlan() async throws -> FreePlan? { nil }
  public func takeFreeDevicePlace() async throws -> FreePlan? { throw BackendError.unsupported("The Free plan") }
  public func showComputer(id: String) async throws -> FreePlan? { throw BackendError.unsupported("The Free plan") }
  public func billingPortalURL(organizationID: String, returnURL: URL) async throws -> URL { throw BackendError.unsupported("Billing") }
  public func proofHosting(organizationID: String) async throws -> ProofHosting { throw BackendError.unsupported("Review pages") }
  public func setProofHosting(organizationID: String, _ hosting: ProofHosting) async throws -> ProofHosting {
    throw BackendError.unsupported("Review pages")
  }
  public func setMemberSessionSharing(organizationID: String, _ on: Bool) async throws { throw BackendError.unsupported("Organizations") }
  public func leaveOrganization(id: String) async throws { throw BackendError.unsupported("Organizations") }
  public func deleteOrganization(id: String) async throws { throw BackendError.unsupported("Organizations") }
  public func apiTokens() async throws -> [APIToken] { throw BackendError.unsupported("API tokens") }
  public func permissions() async throws -> (all: [PermissionSpec], effective: [String]) { throw BackendError.unsupported("API tokens") }
  public func createAPIToken(name: String, organizationID: String, permissions: [String], expiresAt: Date?) async throws -> String {
    throw BackendError.unsupported("API tokens")
  }
  public func revokeAPIToken(id: String) async throws { throw BackendError.unsupported("API tokens") }
  public func viewerDevices() async throws -> [ViewerDevice] { throw BackendError.unsupported("Viewer devices") }
  public func deleteViewerDevice(id: String) async throws { throw BackendError.unsupported("Viewer devices") }
  public func githubLogin() async throws -> String? { throw BackendError.unsupported("Profile") }
  public func agentModels(machineID: String, agent: String) async throws -> [AgentModel] { [] }
  public func renameUser(_ name: String) async throws -> String { throw BackendError.unsupported("Profile") }
  public func accountDeletion() async throws -> AccountDeletion { throw BackendError.unsupported("Deleting an account") }
  public func deleteAccount(email: String) async throws { throw BackendError.unsupported("Deleting an account") }
  public func accountPreferences() async throws -> AccountPreferences { throw BackendError.unsupported("Synced preferences") }
  public func updateAccountPreferences(_ patch: PreferencesPatch) async throws { throw BackendError.unsupported("Synced preferences") }
  public func registerPushDevice(token: String, isSandbox: Bool, purpose: PushPurpose) async throws { throw BackendError.unsupported("Notifications") }
  public func unregisterPushDevice(token: String) async throws { throw BackendError.unsupported("Notifications") }
  public func contentKeys() async throws -> [KeyRef: Data] { [:] }
}

extension BossBackend {
  /// "Not now, until it changes".
  public func snoozeSession(id: String) async throws {
    try await snoozeSession(id: id, term: SnoozeTerm())
  }
}

extension BossBackend {
  public func transcript(sessionID: String, chatID: String, limit: Int) async throws -> Transcript {
    var t = try await transcript(sessionID: sessionID, chatID: chatID)
    t.messages = t.messages.suffix(limit)
    return t
  }

  public func transcript(sessionID: String, chatID: String, after last: TranscriptPage?) async throws -> TranscriptPage {
    TranscriptPage(try await transcript(sessionID: sessionID, chatID: chatID))
  }

  public func agentTurns(sessionID: String, chatID: String, id: String) async throws -> Transcript {
    throw BackendError.unsupported("This part of the chat")
  }
}
