import BossCore
import Foundation
import Synchronization

/// An in-memory backend for tests, previews and screenshot runs. Writes change its state, and
/// live reads see the change, so a screen behaves as it would against a real daemon.
public final class FakeBackend: BossBackend, Sendable {
  public struct World: Sendable, Equatable {
    public var sessions: [Session] = []
    /// Archived sessions, in the Trash until restored or deleted.
    public var archivedSessions: [Session] = []
    public var chats: [String: [Chat]] = [:]
    public var trashedChats: [String: [Chat]] = [:]
    public var transcripts: [String: Transcript] = [:]
    /// What is inside each stretch between agents, by the stretch's id.
    public var agentTurns: [String: [ChatMessage]] = [:]
    /// How long a read of one takes.
    public var agentTurnsTake: Duration = .zero
    /// How many answers find the prompt's id moved on, as one that counts down does each second.
    public var movedPrompts = 0
    /// The files other devices sent, by the name in the transcript's path, and the most a read gives.
    public var chatFiles: [String: Data] = [:]
    public var chatFilePart = 1 << 20
    public var machines: [Machine] = []
    public var offlineMachines: [Machine] = []
    public var repositories: [Repository] = []
    public var organizations: [Organization] = []
    public var isDaemonOffline = false
    public var favorites: [String] = []
    public var labels: [SessionLabel] = []
    public var timelines: [String: [TimelineStep]] = [:]
    public var savedViews: [SavedView] = []
    public var viewTabs: [String] = []
    public var jobs: [ScheduledJob] = []
    public var notes: [String: [OrganizationNote]] = [:]
    public var members: [String: [OrganizationMember]] = [:]
    /// Each organization's note-write quota; one without an entry has no limit.
    public var noteQuotas: [String: NoteQuota] = [:]
    public var repoSettings: [String: RepoSettings] = [:]
    public var waitingPullRequests: [PullRequestOption] = []
    public var machineSettings: [String: MachineSettings] = [:]
    /// The registry's agents, the same on every machine; one being added is ready at the next look.
    public var addableAgents: [AddableAgent] = AddableAgent.preview
    /// What each computer runs, by machine id; one without an entry has an update to install.
    public var software: [String: MachineSoftware] = [:]
    /// How many looks at a computer that is updating or restarting find it offline.
    public var looksAway = 0
    public var agentSignIns: [String: AgentSignIn] = [:]
    public var agentLogins = [AgentLogin(agent: "claude", state: .signedIn), AgentLogin(agent: "codex", state: .signedOut)]
    /// The repositories this machine trusts, by id.
    public var trustedRepositories: Set<String> = []
    /// Each machine's rotation accounts, by machine id.
    public var agentAccounts: [String: [AgentAccountInfo]] = [:]
    /// The account registry; nil plays a backend that has none, as bossd has not.
    public var syncedAccounts: SyncedAccounts?
    /// What every send reports, to drive the composer's delivery notices.
    public var sendOutcome: SendOutcome = .delivered
    /// Makes sends and take backs time out, either before the daemon saw them or after it acted.
    public var lostCall: LostCall?
    /// The account's preferences; nil plays a backend that cannot keep them, as bossd cannot.
    public var accountPreferences: AccountPreferences?
    public var githubLogin: String?
    public var accountDeletion = AccountDeletion.preview
    public var accountDeletionError: BackendError?
    /// What closing a task throws.
    public var closeTaskError: BackendError?
    public var triggers: [OrgTrigger] = []
    public var triggerRuns: [String: [TriggerRun]] = [:]
    public var apiTokens: [APIToken] = []
    /// The browsers registered with the account; nil plays a backend with no account, as bossd.
    public var viewerDevices: [ViewerDevice]?
    /// This machine's daemon: whether it can approve browsers, and the requests and approvals it
    /// lists.
    public var viewerStatus = ViewerDeviceStatus()
    public var freePlanRefusal: FreePlanRefusal?
    public var freePlan: FreePlan?
    public var localViewerDevices: [LocalViewerDevice] = []
    public var pendingDeviceJoins: [PendingDeviceJoin] = []
    public var deviceJoinCodes: [String: String] = [:]
    public var deviceJoinClaims: [String: String] = [:]
    /// The verified roster's recovery key; empty until one is set.
    public var recoveryKey = Data()
    public var proofHosting: [String: ProofHosting] = [:]
    public var billing: [String: OrgBilling] = [:]
    public var webhooks: [OrgWebhook] = []
    /// By repository id; one with no entry has no GitHub App.
    public var gitHubUpdates: [String: GitHubUpdates] = [:]
    public var webhookDeliveries: [String: [WebhookDelivery]] = [:]
    /// Where every review page loads in place of the session's own: the snapshots' blank page for a
    /// fixture host they cannot reach, as the web's frame stays blank for it.
    public var proofPageStandIn: URL?

    /// Machines this device has not confirmed: files to them and their terminals are refused.
    public var unconfirmedMachines: Set<String> = []

    /// Sessions whose archive is refused without consent, with what it would delete.
    public var archiveRefusals: [String: String] = [:]
    /// By `MergePlace.id`; one without an entry has nothing to merge.
    public var mergeOrders: [String: MergeOrderReading] = [:]
    /// Why a session can't move, by its id.
    public var moveRefusals: [String: String] = [:]
    /// Sessions with an agent at work, which are archived only once it finishes.
    public var archivesLater: Set<String> = []

    public init() {}
  }

  public enum LostCall: Sendable, Equatable {
    case request, answer
  }

  private struct State {
    var world: World
    var chatListeners: [UUID: (String, AsyncThrowingStream<ChatList, Error>.Continuation)] = [:]
    var chatSubscriptions = 0
    var transcriptReads = 0
    var renewals = 0
    var calls: [String] = []
    var failure: BackendError?
    var firstMessageFailure: BackendError?
    var onUploadChannel: (@Sendable (String) -> any ChatUploadChannel)?
    var onSetEncryptionRequired: (@Sendable (String, Bool) throws -> MachineSettings)?
  }

  private let state: Mutex<State>
  public let capabilities: BackendCapabilities
  public let crossesNetwork: Bool

  public init(_ world: World = World(), capabilities: BackendCapabilities = .all, crossesNetwork: Bool = true) {
    state = Mutex(State(world: world))
    self.capabilities = capabilities
    self.crossesNetwork = crossesNetwork
  }

  /// How many times the connections were renewed.
  public var renewals: Int { state.withLock { $0.renewals } }
  public func renewConnections() { state.withLock { $0.renewals += 1 } }

  public var world: World { state.withLock { $0.world } }
  /// How many chat streams were opened, to prove readers share subscriptions.
  public var chatSubscriptions: Int { state.withLock { $0.chatSubscriptions } }
  /// How many transcript reads were made, to prove opening a chat reads it once.
  public var transcriptReads: Int { state.withLock { $0.transcriptReads } }
  /// The writes made, in order, e.g. `rename s1 New title`.
  public var calls: [String] { state.withLock { $0.calls } }

  /// Makes every read fail with `error` until cleared.
  public func fail(with error: BackendError?) { state.withLock { $0.failure = error } }

  /// Makes a new chat start but refuse its first message, as an agent on a screen of its own does.
  public func failFirstMessages(with error: BackendError?) { state.withLock { $0.firstMessageFailure = error } }

  public func onSetEncryptionRequired(_ handler: (@Sendable (String, Bool) throws -> MachineSettings)?) {
    state.withLock { $0.onSetEncryptionRequired = handler }
  }

  /// What a chat's reply box uploads through, by its machine's id.
  public func onUploadChannel(_ open: @escaping @Sendable (String) -> any ChatUploadChannel) {
    state.withLock { $0.onUploadChannel = open }
  }

  public func update(_ change: (inout World) -> Void) {
    let notify = state.withLock { s -> [(AsyncThrowingStream<ChatList, Error>.Continuation, ChatList)] in
      change(&s.world)
      let w = s.world
      return s.chatListeners.values.map { ($0.1, ChatList(chats: w.chats[$0.0] ?? [], isDaemonOffline: w.isDaemonOffline)) }
    }
    for (c, list) in notify { c.yield(list) }
  }

  func read<T>(_ body: (World) throws -> T) throws -> T {
    try state.withLock { s in
      if let f = s.failure { throw f }
      return try body(s.world)
    }
  }

  func mutate<T>(_ body: (inout World) throws -> T) throws -> T {
    try state.withLock { s in
      if let f = s.failure { throw f }
      return try body(&s.world)
    }
  }

  func record(_ call: String) { state.withLock { $0.calls.append(call) } }

  public func sessions() async throws -> SessionList { try read { SessionList(sessions: $0.sessions) } }

  public func session(id: String) async throws -> Session {
    try read { w in
      guard let s = w.sessions.first(where: { $0.id == id }) else { throw BackendError(.notFound, "Session not found") }
      return s
    }
  }

  public func chats(sessionID: String) -> AsyncThrowingStream<ChatList, Error> {
    let (stream, continuation) = AsyncThrowingStream<ChatList, Error>.makeStream()
    let id = UUID()
    let first = state.withLock { s -> ChatList in
      s.chatSubscriptions += 1
      s.chatListeners[id] = (sessionID, continuation)
      return ChatList(chats: s.world.chats[sessionID] ?? [], isDaemonOffline: s.world.isDaemonOffline)
    }
    continuation.yield(first)
    continuation.onTermination = { [weak self] _ in self?.state.withLock { _ = $0.chatListeners.removeValue(forKey: id) } }
    return stream
  }

  public func transcript(sessionID: String, chatID: String) async throws -> Transcript {
    state.withLock { $0.transcriptReads += 1 }
    return try read { $0.transcripts[chatID] ?? Transcript(messages: [], exists: false, reason: "No transcript yet") }
  }

  public func agentTurns(sessionID: String, chatID: String, id: String) async throws -> Transcript {
    try await Task.sleep(for: read { $0.agentTurnsTake })
    return try read { Transcript(messages: $0.agentTurns[id] ?? []) }
  }

  public func machines() async throws -> [Machine] { try read(\.machines) }
  public func offlineMachines() async throws -> [Machine] { try read(\.offlineMachines) }

  public func machinePresence(isListFailing: Bool) async -> OfflineMachines {
    guard !isListFailing, let world = try? read({ $0 }) else { return OfflineMachines(facts: .unknown) }
    return OfflineMachines(
      facts: .known, machines: world.offlineMachines, isAnyConnected: world.machines.contains(where: \.isOnline),
      hasListedSessions: !world.sessions.isEmpty)
  }

  public func removeMachine(id: String) async throws {
    record("removeMachine \(id)")
    try mutate { $0.offlineMachines.removeAll { $0.id == id } }
  }
  public func repositories() async throws -> [Repository] { try read(\.repositories) }
  public func organizations() async throws -> [Organization] { try read(\.organizations) }

  private func mutateSession(_ id: String, _ change: @escaping (inout Session) -> Void) {
    update { w in
      if let i = w.sessions.firstIndex(where: { $0.id == id }) { change(&w.sessions[i]) }
    }
  }

  public func renameSession(id: String, title: String) async throws {
    record("rename \(id) \(title)")
    mutateSession(id) { $0.title = title }
  }

  public func setOrchestrator(id: String, on: Bool) async throws {
    record("orchestrator \(id) \(on ? "on" : "off")")
    mutateSession(id) { $0.isOrchestrator = on }
  }

  public func archiveSession(id: String, discardFiles: Bool) async throws -> Bool {
    record(discardFiles ? "archive \(id) discarding files" : "archive \(id)")
    if !discardFiles, let warning = world.archiveRefusals[id] { throw BackendError(.losesFiles, warning) }
    guard !world.archivesLater.contains(id) else { return false }
    update { w in
      guard let i = w.sessions.firstIndex(where: { $0.id == id }) else { return }
      var s = w.sessions.remove(at: i)
      s.archivedAt = Date()
      w.archivedSessions.append(s)
    }
    return true
  }

  /// The Trash holds the archived sessions on the world's machines, as the cloud keeps it to the
  /// caller's own.
  public func trashedSessions() async throws -> TrashedSessions {
    try read { w in TrashedSessions(sessions: SessionTrash.listed(w.archivedSessions, ownMachines: Set(w.machines.map(\.id)))) }
  }

  public func restoreSession(id: String) async throws -> RestoredSession {
    record("restore session \(id)")
    let restored = state.withLock { s -> Session? in
      guard let i = s.world.archivedSessions.firstIndex(where: { $0.id == id }) else { return nil }
      var session = s.world.archivedSessions.remove(at: i)
      session.archivedAt = nil
      s.world.sessions.append(session)
      return session
    }
    guard let restored else { throw BackendError(.notFound, "Session not found") }
    return RestoredSession(session: restored)
  }

  public func deleteSession(id: String) async throws {
    record("delete session \(id)")
    update { w in
      w.archivedSessions.removeAll { $0.id == id }
      w.chats[id] = nil
      w.trashedChats[id] = nil
    }
  }

  public func emptyTrash() async throws -> Int {
    record("empty trash")
    let own = Set(world.machines.map(\.id))
    let gone = state.withLock { s -> Int in
      let before = s.world.archivedSessions.count
      s.world.archivedSessions.removeAll { own.contains($0.daemonID) }
      return before - s.world.archivedSessions.count
    }
    return gone
  }

  public func merge(_ request: MergeRequest) async throws -> MergeOutcome {
    let approval = request.shouldApprove ? " approve" + request.waives.map { " \($0)" }.joined() : ""
    record("merge \(request.sessionID) \(request.expectedHeadSHA)\(approval)")
    mutateSession(request.sessionID) {
      $0.isMerging = true
      $0.attention = Attention(kind: .done, sentence: "Merged")
    }
    return MergeOutcome(pr: request.pr, isMerged: true, trackerWrites: "none")
  }

  public func pauseSession(id: String) async throws {
    record("pause repair \(id)")
    mutateSession(id) { $0.isRepairPaused = true }
  }

  public func resumeSession(id: String) async throws {
    record("resume repair \(id)")
    mutateSession(id) { $0.isRepairPaused = false }
  }

  public func resumeSessionRun(id: String) async throws { record("resume \(id)") }
  public func markPullRequestReady(sessionID: String) async throws { record("markReady \(sessionID)") }

  public func snoozeSession(id: String, term: SnoozeTerm) async throws -> SnoozeTerm {
    let kind = term.isUntilPush ? " until push" : term.expiresAt == nil ? "" : " timed"
    record("snooze \(id)\(kind)")
    mutateSession(id) {
      $0.snoozedUntilChange = true
      $0.snooze = term
    }
    return term
  }

  public func unsnoozeSession(id: String) async throws {
    record("unsnooze \(id)")
    mutateSession(id) {
      $0.snoozedUntilChange = false
      $0.snooze = nil
    }
  }

  public func sendMessage(
    sessionID: String, chatID: String, text: String, uploadIDs: [String], shouldHoldIfBlocked: Bool
  ) async throws -> SendOutcome {
    record(uploadIDs.isEmpty ? "send \(chatID) \(text)" : "send \(chatID) \(text) files \(uploadIDs.joined(separator: ","))")
    try lose(.request)
    let outcome = world.sendOutcome
    if case .held(let id) = outcome {
      // As the daemon: a send that did not ask to hold is refused.
      guard shouldHoldIfBlocked else { throw BackendError(.failed, Self.blockedReason) }
      let reply = HeldReply(
        id: id.isEmpty ? UUID().uuidString : id, text: text,
        attachments: uploadIDs.map { HeldReply.Attachment(uploadID: $0, name: $0) }, reason: Self.blockedReason)
      update { w in w.transcripts[chatID, default: Transcript(messages: [], exists: false)].heldReplies.append(reply) }
      try lose(.answer)
      return .held(id: reply.id)
    }
    guard outcome == .delivered else { return outcome }
    update { w in
      var t = w.transcripts[chatID] ?? Transcript()
      // As the daemon: it stores each upload under a name of its own and types their paths first.
      let files = uploadIDs.enumerated().map { at, id in
        let fileExtension = URL(fileURLWithPath: id).pathExtension
        return "/tmp/bossd-chat-uploads/upload-\(at)" + (fileExtension.isEmpty ? "" : ".\(fileExtension)")
      }
      let typed = (files + [text]).filter { !$0.isEmpty }.joined(separator: " ")
      t.messages.append(ChatMessage(id: t.messages.count, role: .user, text: typed))
      t.exists = true
      w.transcripts[chatID] = t
    }
    try lose(.answer)
    return outcome
  }

  private func lose(_ half: LostCall) throws {
    if let failure = state.withLock({ $0.failure }) { throw failure }
    if world.lostCall == half { throw BackendError(.offline, "The connection timed out") }
  }

  static let blockedReason = "The agent is waiting on a prompt in its terminal"

  public func withdrawHeldReply(sessionID: String, chatID: String, replyID: String) async throws -> HeldReply? {
    record("withdraw \(chatID) \(replyID)")
    try lose(.request)
    var taken: HeldReply?
    try mutate { w in
      guard let at = w.transcripts[chatID]?.heldReplies.firstIndex(where: { $0.id == replyID }) else { return }
      guard w.transcripts[chatID]?.heldReplies[at].state != .delivering else {
        throw BackendError(.failed, "The reply is being sent, so it can no longer be taken back.")
      }
      taken = w.transcripts[chatID]?.heldReplies.remove(at: at)
    }
    try lose(.answer)
    return taken
  }

  public func readChatFile(sessionID: String, chatID: String, name: String, offset: Int) async throws -> ChatFilePart {
    record("read \(chatID) \(name) \(offset)")
    try lose(.request)
    guard let file = world.chatFiles[name] else { throw BackendError(.notFound, "This file is no longer on the computer") }
    return ChatFilePart(data: file.dropFirst(offset).prefix(world.chatFilePart), total: file.count)
  }

  public func trashedChats(sessionID: String) async throws -> [Chat] { world.trashedChats[sessionID] ?? [] }

  public func restoreChat(sessionID: String, chatID: String) async throws {
    record("restore \(chatID)")
    update { w in
      guard let at = w.trashedChats[sessionID]?.firstIndex(where: { $0.id == chatID }) else { return }
      w.chats[sessionID, default: []].append(w.trashedChats[sessionID]!.remove(at: at))
    }
  }

  /// A terminal that shows the chat's last words and echoes what is typed.
  public func terminalChannel(sessionID: String, chatID: String, daemonID: String) -> (any ChatTerminalChannel)? {
    let preview = world.chats[sessionID]?.first { $0.id == chatID }?.preview ?? ""
    return FakeTerminalChannel(greeting: "$ claude\r\n\(preview)\r\n> ") { [weak self] in
      self?.world.unconfirmedMachines.contains(daemonID) == true ? SealedAttachCustodyError.daemonUnconfirmed.localizedDescription : nil
    }
  }

  /// Wakes a chat into a tmux session named after it.
  public func wakeChat(sessionID: String, chatID: String) async throws -> String? {
    record("wake \(chatID)")
    let name = "boss-\(chatID)"
    update { w in
      if let i = w.chats[sessionID]?.firstIndex(where: { $0.id == chatID }) { w.chats[sessionID]?[i].tmuxSessionName = name }
    }
    return name
  }

  /// Takes every file at once and names it by its file name.
  public func uploadChannel(sessionID: String, chatID: String, daemonID: String) -> (any ChatUploadChannel)? {
    guard capabilities.contains(.chatUploads) else { return nil }
    if let open = state.withLock({ $0.onUploadChannel }) { return open(daemonID) }
    return FakeUploadChannel { [weak self] in
      self?.world.unconfirmedMachines.contains(daemonID) == true ? SealedAttachCustodyError.daemonUnconfirmed.localizedDescription : nil
    }
  }

  public func answerQuestion(sessionID: String, chatID: String, questionID: String, answer: QuestionAnswer) async throws {
    let words: String
    switch answer {
    case .option(let i): words = String(i)
    case .text(let t): words = t
    case .choices(let indexes, let t): words = indexes.map(String.init).joined(separator: ",") + (t.isEmpty ? "" : " \(t)")
    }
    record("answer \(chatID) \(questionID) \(words)")
    if try read(\.movedPrompts) > 0 {
      update { w in
        w.movedPrompts -= 1
        if let i = w.transcripts[chatID]?.messages.lastIndex(where: { $0.question != nil }) { w.transcripts[chatID]?.messages[i].question?.id += "'" }
      }
      throw BackendError(.failed, "failed_precondition: the agent is no longer waiting on this question: the agent is no longer waiting on this permission prompt")
    }
    update { w in
      if let i = w.chats[sessionID]?.firstIndex(where: { $0.id == chatID }) { w.chats[sessionID]?[i].status = .working }
    }
  }

  public func closeTask(_ task: HumanTask, sessionID: String, answer: String?) async throws -> Bool {
    record("\(answer == nil ? "dismiss" : "answer") task \(task.id)\(answer.map { " \($0)" } ?? "")")
    if let error = world.closeTaskError { throw error }
    var wasOpen = false
    update { w in
      guard let i = w.sessions.firstIndex(where: { $0.id == sessionID }) else { return }
      wasOpen = w.sessions[i].humanTasks.contains { $0.id == task.id }
      w.sessions[i].humanTasks.removeAll { $0.id == task.id }
      w.sessions[i].askNextTask(after: task.id)
    }
    return wasOpen
  }

  public func assignTask(_ task: HumanTask, sessionID: String, to member: OrganizationMember) async throws {
    record("assign task \(task.id) \(member.userID)")
    update { w in
      guard let i = w.sessions.firstIndex(where: { $0.id == sessionID }),
        let j = w.sessions[i].humanTasks.firstIndex(where: { $0.id == task.id })
      else { return }
      (w.sessions[i].humanTasks[j].assigneeUserID, w.sessions[i].humanTasks[j].assigneeName) = (member.userID, member.name)
      w.sessions[i].askNextTask(after: task.id)
    }
  }

  public func newChat(sessionID: String, title: String, firstMessage: String, agent: AgentChoice) async throws -> String {
    let id = "chat-\(UUID().uuidString.prefix(8).lowercased())"
    record("newChat \(sessionID) \(title)\(agent.agent.isEmpty ? "" : " \(agent.agent)")\(agent.model.isEmpty ? "" : " \(agent.model)")")
    if let refused = state.withLock({ $0.firstMessageFailure }), !firstMessage.isEmpty {
      update { $0.chats[sessionID, default: []].append(Chat(id: id, sessionID: sessionID, title: title, status: .idle, createdAt: Date())) }
      throw refused
    }
    update { w in
      w.chats[sessionID, default: []].append(Chat(id: id, sessionID: sessionID, title: title, status: .working, createdAt: Date()))
      if !firstMessage.isEmpty { w.transcripts[id] = Transcript(messages: [ChatMessage(id: 0, role: .user, text: firstMessage)]) }
    }
    return id
  }

  public func recordChat(sessionID: String, chatID: String, title: String, agent: AgentChoice) async throws {
    record("recordChat \(sessionID) \(chatID) \(title)")
    update { w in
      if w.chats[sessionID]?.contains(where: { $0.id == chatID }) != true {
        w.chats[sessionID, default: []].append(Chat(id: chatID, sessionID: sessionID, title: title, status: .idle, createdAt: Date()))
      }
    }
  }

  public func stopChat(sessionID: String, chatID: String) async throws {
    record("stop \(chatID)")
    update { w in
      if let i = w.chats[sessionID]?.firstIndex(where: { $0.id == chatID }) { w.chats[sessionID]?[i].status = .stopped }
    }
  }

  public func renameChat(sessionID: String, chatID: String, title: String) async throws {
    record("renameChat \(chatID) \(title)")
    update { w in
      if let i = w.chats[sessionID]?.firstIndex(where: { $0.id == chatID }) { w.chats[sessionID]?[i].title = title }
    }
  }

  public func deleteChat(sessionID: String, chatID: String) async throws {
    record("deleteChat \(chatID)")
    // A deleted chat waits in its session's trash, as the daemon keeps it.
    update { w in
      guard let at = w.chats[sessionID]?.firstIndex(where: { $0.id == chatID }) else { return }
      w.trashedChats[sessionID, default: []].append(w.chats[sessionID]!.remove(at: at))
    }
  }

  public func startSession(_ request: NewSession) -> AsyncThrowingStream<SessionStartEvent, Error> {
    record("start \(request.repository.displayName) \(request.name)\(request.accountID.map { " on \($0)" } ?? "")")
    let session = Session(
      id: "s-\(UUID().uuidString.prefix(8).lowercased())",
      title: request.name,
      repoDisplayName: request.repository.displayName, repoOriginURL: request.repository.originURL,
      daemonID: request.machineID, branchName: "boss/new-session", baseBranch: request.baseBranch,
      hasActiveChat: true, attention: Attention(kind: .inProgress, progressLabel: "starting"),
      createdAt: Date(), updatedAt: Date())
    update { $0.sessions.insert(session, at: 0) }
    return AsyncThrowingStream { c in
      c.yield(.output("Creating worktree…"))
      c.yield(.created(session))
      c.finish()
    }
  }

  public func setServing(sessionID: String, on: Bool) async throws {
    record("serve \(sessionID) \(on)")
    mutateSession(sessionID) {
      ($0.isServeRunning, $0.serveError) = (on, "")
      $0.serviceLinks = on ? [ServiceLink(label: "app", url: "https://harbour.example.com/"), ServiceLink(label: "api", url: "https://harbour.example.com/api")] : []
    }
  }

  public func favorites() async throws -> [String] { try read(\.favorites) }

  public func githubLogin() async throws -> String? { try read(\.githubLogin) }

  public func triggers(organizationID: String) async throws -> [OrgTrigger] { try read(\.triggers) }

  public func webhooks(organizationID: String) async throws -> [OrgWebhook] { try read(\.webhooks) }

  public func gitHubUpdates(_ repo: Repository) async throws -> GitHubUpdates {
    try read { $0.gitHubUpdates[repo.id] ?? GitHubUpdates(speed: .withinAMinute) }
  }

  public func gitHubInstallURL() async throws -> URL {
    record("github install")
    return URL(string: "https://github.com/apps/bossanova-dev/installations/new")!
  }

  public func turnOffInstantUpdates(origin: String) async throws {
    record("github off \(origin)")
    update { $0.gitHubUpdates = $0.gitHubUpdates.filter { $0.value.speed != .instant(origin: origin) } }
  }

  public func apiTokens() async throws -> [APIToken] { try read(\.apiTokens) }

  public func agents(machineID: String) async throws -> [String] {
    try read { w in ["claude", "codex"] + (w.machineSettings[machineID]?.addedAgents.map(\.name) ?? []) }
  }

  public func agentModels(machineID: String, agent: String) async throws -> [AgentModel] {
    agent == "codex"
      ? [AgentModel(id: "gpt-5.5-codex", displayName: "GPT-5.5 Codex", supportedEfforts: ["low", "medium", "high"], defaultEffort: "medium", isDefault: true)]
      : [
        AgentModel(id: "claude-opus-5-5", displayName: "Opus 5.5", supportedEfforts: ["low", "medium", "high", "max"], defaultEffort: "high", isDefault: true),
        AgentModel(id: "claude-sonnet-5-5", displayName: "Sonnet 5.5", supportedEfforts: ["low", "medium", "high"], defaultEffort: "medium"),
      ]
  }

  public func proofHosting(organizationID: String) async throws -> ProofHosting {
    try read { $0.proofHosting[organizationID] ?? ProofHosting(isEnabled: true, isLinkSharingEnabled: false) }
  }

  public func setProofHosting(organizationID: String, _ hosting: ProofHosting) async throws -> ProofHosting {
    record("hosting \(organizationID) \(hosting.isEnabled ? "on" : "off") \(hosting.isLinkSharingEnabled ? "anyone" : "members")")
    update { $0.proofHosting[organizationID] = hosting }
    return hosting
  }

  public func billing(organizationID: String) async throws -> OrgBilling { try read { $0.billing[organizationID] ?? OrgBilling() } }

  // Both answer a device without a place, as the cloud does.
  public func freePlan() async throws -> FreePlan? {
    try state.withLock {
      if let failure = $0.failure, failure != .deviceNeedsPlace { throw failure }
      return $0.world.freePlan
    }
  }
  public func takeFreeDevicePlace() async throws -> FreePlan? {
    record("take the free place here")
    state.withLock { if $0.failure == .deviceNeedsPlace { $0.failure = nil } }
    try mutate {
      guard var plan = $0.freePlan else { return }
      plan.isThisDeviceLeftOut = false
      for i in plan.devices.indices { plan.devices[i].isIncluded = plan.devices[i].isThisDevice }
      $0.freePlan = plan
    }
    return try read(\.freePlan)
  }
  public func showComputer(id: String) async throws -> FreePlan? {
    record("show \(id)")
    try mutate {
      guard var plan = $0.freePlan else { return }
      for i in plan.computers.indices { plan.computers[i].isIncluded = plan.computers[i].id == id }
      $0.freePlan = plan
    }
    return try read(\.freePlan)
  }

  public func billingPortalURL(organizationID: String, returnURL: URL) async throws -> URL {
    record("portal \(organizationID)")
    return URL(string: "https://billing.stripe.com/p/session/preview")!
  }

  public func createOrganization(name: String) async throws -> Organization {
    record("createOrg \(name)")
    let made = Organization(id: "org-\(UUID().uuidString.prefix(6).lowercased())", name: name)
    try mutate { $0.organizations.append(made) }
    return made
  }

  public func renameOrganization(id: String, name: String) async throws {
    record("renameOrg \(id) \(name)")
    update { w in
      if let i = w.organizations.firstIndex(where: { $0.id == id }) { w.organizations[i].name = name }
    }
  }

  public func setMemberSessionSharing(organizationID: String, _ on: Bool) async throws {
    record("sharing \(organizationID) \(on ? "on" : "off")")
    update { w in
      if let i = w.organizations.firstIndex(where: { $0.id == organizationID }) { w.organizations[i].isMemberSessionSharingEnabled = on }
    }
  }

  public func leaveOrganization(id: String) async throws {
    record("leaveOrg \(id)")
    update { $0.organizations.removeAll { $0.id == id } }
  }

  public func deleteOrganization(id: String) async throws {
    record("deleteOrg \(id)")
    update { $0.organizations.removeAll { $0.id == id } }
  }

  public func permissions() async throws -> (all: [PermissionSpec], effective: [String]) {
    (
      [
        PermissionSpec(slug: "sessions:read", isReadOnly: true), PermissionSpec(slug: "sessions:write", isReadOnly: false),
        PermissionSpec(slug: "repos:read", isReadOnly: true),
      ],
      ["sessions:read", "repos:read"]
    )
  }

  public func createAPIToken(name: String, organizationID: String, permissions: [String], expiresAt: Date?) async throws -> String {
    record("createToken \(name) \(organizationID) \(permissions.joined(separator: ","))")
    update { $0.apiTokens.append(APIToken(id: "tok-\($0.apiTokens.count)", name: name, organizationID: organizationID, permissions: permissions, expiresAt: expiresAt)) }
    return "bos_preview_\(name)"
  }

  public func revokeAPIToken(id: String) async throws {
    record("revokeToken \(id)")
    update { w in
      if let i = w.apiTokens.firstIndex(where: { $0.id == id }) { w.apiTokens[i].revokedAt = Date() }
    }
  }

  public func webhookChoices(organizationID: String) async throws -> (formats: [WebhookChoice], events: [WebhookChoice]) {
    try read { _ in
      (
        [.init(id: "raw", label: "Raw JSON", detail: "The event as Bossanova sends it"), .init(id: "slack", label: "Slack", detail: "Posts to a Slack incoming webhook")],
        [
          .init(id: "session.created", label: "session.created", detail: "A session started"),
          .init(id: "session.merged", label: "session.merged", detail: "A session’s pull request merged"),
          .init(id: "session.needs_attention", label: "session.needs_attention", detail: "A session needs a person"),
        ]
      )
    }
  }

  public func saveWebhook(organizationID: String, _ draft: WebhookDraft, existing: OrgWebhook?) async throws -> (webhook: OrgWebhook, secret: String?) {
    record("saveWebhook \(existing?.id ?? "new") \(draft.name)")
    let saved = OrgWebhook(
      id: existing?.id ?? "wh-\(UUID().uuidString.prefix(6))", url: draft.url, description: draft.name, eventTypes: draft.eventTypes.sorted(),
      isEnabled: draft.isEnabled, format: draft.format, isFullContent: draft.isFullContent)
    try mutate { w in if let i = w.webhooks.firstIndex(where: { $0.id == saved.id }) { w.webhooks[i] = saved } else { w.webhooks.append(saved) } }
    return (saved, existing == nil ? "whsec_preview_\(saved.id)" : nil)
  }

  public func setWebhookEnabled(organizationID: String, id: String, _ on: Bool) async throws {
    record("webhook \(id) \(on ? "on" : "off")")
    update { w in
      if let i = w.webhooks.firstIndex(where: { $0.id == id }) { w.webhooks[i].isEnabled = on }
    }
  }

  public func deleteWebhook(organizationID: String, id: String) async throws {
    record("deleteWebhook \(id)")
    update { $0.webhooks.removeAll { $0.id == id } }
  }

  public func rotateWebhookSecret(organizationID: String, id: String) async throws -> String {
    record("rotateWebhook \(id)")
    return "whsec_preview_\(id)"
  }

  public func sendWebhookTest(organizationID: String, id: String, eventType: String) async throws -> WebhookDelivery {
    record("testWebhook \(id) \(eventType)")
    let d = WebhookDelivery(id: "d-\(UUID().uuidString.prefix(6))", eventType: eventType, isTest: true, status: "pending")
    update { $0.webhookDeliveries[id, default: []].insert(d, at: 0) }
    return d
  }

  public func webhookDeliveries(organizationID: String, id: String) async throws -> [WebhookDelivery] {
    try read { $0.webhookDeliveries[id] ?? [] }
  }

  public func triggerEventNames() async throws -> [String: String] {
    ["pull_request.opened": "Pull request opened", "issues.labeled": "Issue labeled"]
  }

  public func setTriggerEnabled(id: String, _ on: Bool) async throws {
    record("trigger \(id) \(on ? "on" : "off")")
    update { w in
      if let i = w.triggers.firstIndex(where: { $0.id == id }) { w.triggers[i].isEnabled = on }
    }
  }

  public func deleteTrigger(id: String) async throws {
    record("deleteTrigger \(id)")
    update { $0.triggers.removeAll { $0.id == id } }
  }

  public func rotateTriggerSecret(id: String) async throws -> String {
    record("rotate \(id)")
    return "whsec_preview_\(id)"
  }

  public func triggerRuns(id: String) async throws -> [TriggerRun] { try read { $0.triggerRuns[id] ?? [] } }

  public func renameUser(_ name: String) async throws -> String {
    let trimmed = name.trimmingCharacters(in: .whitespaces)
    guard (1...100).contains(trimmed.count) else { throw BackendError(.failed, "A name is 1 to 100 characters") }
    record("renameUser \(trimmed)")
    return trimmed
  }

  public func accountPreferences() async throws -> AccountPreferences {
    guard let p = try read(\.accountPreferences) else { throw BackendError.unsupported("Synced preferences") }
    return p
  }

  public func updateAccountPreferences(_ patch: PreferencesPatch) async throws {
    guard world.accountPreferences != nil else { throw BackendError.unsupported("Synced preferences") }
    record("prefs \(patch)")
    // Applied to what is stored at the time, as the server applies each patch.
    update { w in w.accountPreferences = w.accountPreferences.map(patch.applied) }
  }

  public func registerPushDevice(token: String, isSandbox: Bool, purpose: PushPurpose) async throws {
    record("push on \(token)\(isSandbox ? " sandbox" : "")\(purpose == .liveStatus ? " live" : purpose == .liveStatusStart ? " live start" : "")")
  }

  public func unregisterPushDevice(token: String) async throws { record("push off \(token)") }

  public func timeline(sessionID: String) async throws -> [TimelineStep] { try read { $0.timelines[sessionID] ?? [] } }
  public func labels(machineID: String) async throws -> [SessionLabel] { try read(\.labels) }

  public func setLabels(sessionID: String, labelIDs: [String]) async throws {
    record("labels \(sessionID) \(labelIDs.joined(separator: ","))")
    update { w in
      let chosen = w.labels.filter { labelIDs.contains($0.id) }
      if let i = w.sessions.firstIndex(where: { $0.id == sessionID }) { w.sessions[i].labels = chosen }
    }
  }

  public func createLabel(machineID: String, name: String, color: String) async throws -> SessionLabel {
    let l = SessionLabel(id: "l-\(name)", name: name, color: color)
    record("createLabel \(name)")
    update { $0.labels.append(l) }
    return l
  }

  public func savedViews() async throws -> SavedViews { try read { SavedViews($0.savedViews, tabs: $0.viewTabs) } }

  public func scheduledJobs() async throws -> [ScheduledJob] { try read(\.jobs) }

  public func pullRequests(_ repo: Repository, machineID: String) async throws -> [PullRequestOption] {
    [
      PullRequestOption(number: 4790, title: "Speed up the session list query", branch: "perf/session-list", author: "sam"),
      PullRequestOption(number: 4801, title: "Add keyboard shortcuts sheet", branch: "boss/s-merge", author: "dave", sessionID: "s-merge"),
    ]
  }

  public func issues(_ repo: Repository, machineID: String, query: String) async throws -> [IssueOption] {
    let all = [
      IssueOption(id: "BOS-2811", title: "Retry webhook deliveries with backoff", url: "https://linear.app/acme/issue/BOS-2811"),
      IssueOption(id: "BOS-2812", title: "Show the merge policy in the inspector", url: "https://linear.app/acme/issue/BOS-2812"),
    ]
    return query.isEmpty ? all : all.filter { ($0.id + " " + $0.title).localizedCaseInsensitiveContains(query) }
  }

  static func defaultMachineSettings(for machineID: String, in world: World) -> MachineSettings {
    let machine = world.machines.first { $0.id == machineID }
    return MachineSettings(
      name: machine?.hostname, worktreeBaseDir: "~/.bossanova/worktrees", pollIntervalSeconds: 60,
      defaultAgent: "claude", isNotificationsEnabled: true, isAccountRotationEnabled: true,
      isProofPagesEnabled: true, isErrorTrackingEnabled: true, cloudControl: CloudAccess.full.label,
      isEncryptionRequired: machine?.isEncryptionRequired)
  }

  public func machineSettings(machineID: String) async throws -> MachineSettings {
    try read { $0.machineSettings[machineID] ?? Self.defaultMachineSettings(for: machineID, in: $0) }
  }

  public func updateMachineSettings(machineID: String, _ settings: MachineSettings) async throws {
    record("machineSettings \(machineID)")
    update { $0.machineSettings[machineID] = settings }
  }

  public func setEncryptionRequired(machineID: String, _ on: Bool) async throws -> MachineSettings {
    record("encryption \(machineID) \(on ? "on" : "off")")
    let (failure, handler) = state.withLock { ($0.failure, $0.onSetEncryptionRequired) }
    if let failure { throw failure }
    if let handler { return try handler(machineID, on) }
    return try mutate { w in
      var current = w.machineSettings[machineID] ?? Self.defaultMachineSettings(for: machineID, in: w)
      current.isEncryptionRequired = on
      w.machineSettings[machineID] = current
      if let i = w.machines.firstIndex(where: { $0.id == machineID }) {
        w.machines[i].isEncryptionRequired = on
      }
      return current
    }
  }

  public func repoSettings(_ repo: Repository, machineID: String) async throws -> RepoSettings {
    try read {
      if let settings = $0.repoSettings[repo.id] { return settings }
      var settings = RepoSettings(displayName: repo.displayName, mergeStrategy: .squash, canAutoRepair: true, isTrusted: true)
      settings.shouldStackSameCode = true
      return settings
    }
  }

  public func updateRepoSettings(_ repo: Repository, machineID: String, _ settings: RepoSettings) async throws {
    record("repoSettings \(repo.id)")
    update { $0.repoSettings[repo.id] = settings }
  }

  public func notes(organizationID: String) async throws -> [OrganizationNote] { try read { $0.notes[organizationID] ?? [] } }

  /// Spends one of the hour's writes, or refuses the note as the server does once they are spent.
  public func addNote(organizationID: String, body: String) async throws {
    record("note \(organizationID)")
    if let quota = world.noteQuotas[organizationID], quota.isSpent { throw NoteQuotaExceeded(quota: quota) }
    update {
      $0.noteQuotas[organizationID]?.usedCount += 1
      $0.notes[organizationID, default: []].insert(OrganizationNote(id: UUID().uuidString, body: body, createdAt: Date()), at: 0)
    }
  }

  public func noteQuota(organizationID: String) async throws -> NoteQuota {
    try read { w in
      guard let quota = w.noteQuotas[organizationID] else { throw BackendError.unsupported("The note quota") }
      return quota
    }
  }

  public func deleteNote(organizationID: String, id: String) async throws {
    record("deleteNote \(id)")
    update { $0.notes[organizationID]?.removeAll { $0.id == id } }
  }

  public func members(organizationID: String) async throws -> [OrganizationMember] { try read { $0.members[organizationID] ?? [] } }

  public func setMemberRole(organizationID: String, _ member: OrganizationMember, isOwner: Bool) async throws {
    record("role \(member.id) \(isOwner ? "owner" : "member")")
    update { w in
      if let i = w.members[organizationID]?.firstIndex(where: { $0.id == member.id }) { w.members[organizationID]?[i].isOwner = isOwner }
    }
  }

  public func inviteMember(organizationID: String, email: String, isOwner: Bool) async throws {
    record("invite \(email) \(isOwner ? "owner" : "member")")
    try mutate {
      $0.members[organizationID, default: []].append(
        OrganizationMember(id: "inv-\(email)", name: "", email: email, isOwner: isOwner, isInvitePending: true, invitationID: "inv-\(email)"))
    }
  }

  public func removeMember(organizationID: String, _ member: OrganizationMember) async throws {
    record("\(member.isInvitePending ? "revoke" : "remove") \(member.id)")
    update { $0.members[organizationID]?.removeAll { $0.id == member.id } }
  }

  public func setJobEnabled(_ job: ScheduledJob, _ enabled: Bool) async throws {
    record("job \(job.id) \(enabled)")
    try read { _ in }
    update { w in if let i = w.jobs.firstIndex(where: { $0.id == job.id }) { w.jobs[i].isEnabled = enabled } }
  }

  public func runJobNow(_ job: ScheduledJob) async throws -> String? {
    record("run \(job.id)")
    try read { _ in }
    update { w in if let i = w.jobs.firstIndex(where: { $0.id == job.id }) { w.jobs[i].lastRun = .running } }
    return nil
  }

  public func saveJob(_ job: ScheduledJob) async throws -> ScheduledJob {
    var stored = job
    if stored.id.isEmpty { stored.id = "j-\(UUID().uuidString.prefix(6).lowercased())" }
    record("saveJob \(job.id.isEmpty ? "new" : job.id) \(job.name) \(job.schedule)")
    update { w in
      if let i = w.jobs.firstIndex(where: { $0.id == stored.id }) { w.jobs[i] = stored } else { w.jobs.append(stored) }
    }
    return stored
  }

  public func deleteJob(_ job: ScheduledJob) async throws {
    record("deleteJob \(job.id)")
    update { $0.jobs.removeAll { $0.id == job.id } }
  }

  public func createSavedView(
    name: String, description: String, filter: FacetFilter, display: ViewDisplayOptions
  ) async throws -> SavedView {
    let v = SavedView(
      id: "v-\(name.lowercased().replacingOccurrences(of: " ", with: "-"))", name: name, description: description,
      filter: filter, display: display)
    record("createView \(name)")
    update { $0.savedViews.append(v) }
    return v
  }

  public func updateSavedViewFilter(id: String, filter: FacetFilter) async throws -> SavedView {
    record("updateView \(id)")
    guard var v = world.savedViews.first(where: { $0.id == id }) else { throw BackendError(.notFound, "View not found") }
    v.filter = filter
    update { w in w.savedViews = w.savedViews.map { $0.id == id ? v : $0 } }
    return v
  }

  public func updateSavedViewDisplay(
    id: String, change: ViewDisplayOptions, fallback: ViewDisplayOptions
  ) async throws -> SavedView {
    record("updateViewDisplay \(id)")
    guard var v = world.savedViews.first(where: { $0.id == id }) else { throw BackendError(.notFound, "View not found") }
    v.display = (v.display ?? ViewDisplayOptions()).applying(change, fallback: fallback)
    update { w in w.savedViews = w.savedViews.map { $0.id == id ? v : $0 } }
    return v
  }

  public func deleteSavedView(id: String) async throws {
    record("deleteView \(id)")
    update { $0.savedViews.removeAll { $0.id == id } }
  }

  public func reorderViewTabs(_ targets: [String]) async throws {
    record("reorderViewTabs \(targets.joined(separator: " "))")
    update { $0.viewTabs = targets }
  }

  public func proofViewURL(_ session: Session) async throws -> URL? {
    guard !session.attention.proofURL.isEmpty else { return nil }
    if ProofLink.isMissingKey(session) { throw ProofKeyMissing() }
    return world.proofPageStandIn ?? URL(string: session.attention.proofURL)
  }

  public func checkRepository(path: String) async throws -> RepoCheck {
    path.hasSuffix(".git") || path.contains("not-a-repo")
      ? RepoCheck(isValid: false, error: "Not a git repository")
      : RepoCheck(isValid: true, originURL: "https://github.com/acme/\((path as NSString).lastPathComponent)")
  }

  public func cloneRepository(_ repository: Repository, to path: String) async throws -> Repository {
    record("clone \(repository.id) \(path)")
    var r = repository
    r.machineRepoIDs["d-studio"] = "r-\(repository.displayName)"
    update { w in
      if let i = w.repositories.firstIndex(where: { $0.id == r.id }) { w.repositories[i] = r } else { w.repositories.append(r) }
    }
    return r
  }

  public func registerRepository(path: String, name: String) async throws -> Repository {
    record("register \(path)")
    let r = Repository(
      id: "github.com/acme/\(name)", displayName: name, originURL: "https://github.com/acme/\(name)",
      machineRepoIDs: ["d-studio": "r-\(name)"])
    update { $0.repositories.append(r) }
    return r
  }

  public func sendBack(_ session: Session, note: String) async throws {
    record("sendBack \(session.id) \(note)")
    mutateSession(session.id) {
      $0.attention = Attention(kind: .inProgress, progressLabel: "repairing")
      $0.hasActiveChat = true
    }
  }

  public func setFavorite(_ target: String) async throws {
    record("favorite \(target)")
    update { if !$0.favorites.contains(target) { $0.favorites.append(target) } }
  }

  public func removeFavorite(_ target: String) async throws {
    record("unfavorite \(target)")
    update { $0.favorites.removeAll { $0 == target } }
  }
}

/// The backend before the app has chosen one. Every call fails with a clear message.
public struct UnconfiguredBackend: BossBackend {
  public init() {}
  public var capabilities: BackendCapabilities { [] }
  static let error = BackendError(.offline, "Not connected to Bossanova yet")
  public func sessions() async throws -> SessionList { throw Self.error }
  public func session(id: String) async throws -> Session { throw Self.error }
  public func chats(sessionID: String) -> AsyncThrowingStream<ChatList, Error> { AsyncThrowingStream { $0.finish(throwing: Self.error) } }
  public func transcript(sessionID: String, chatID: String) async throws -> Transcript { throw Self.error }
  public func machines() async throws -> [Machine] { throw Self.error }
  public func offlineMachines() async throws -> [Machine] { throw Self.error }
  public func removeMachine(id: String) async throws { throw Self.error }
  public func repositories() async throws -> [Repository] { throw Self.error }
  public func organizations() async throws -> [Organization] { throw Self.error }
  public func renameSession(id: String, title: String) async throws { throw Self.error }
  public func setOrchestrator(id: String, on: Bool) async throws { throw Self.error }
  public func archiveSession(id: String, discardFiles: Bool) async throws -> Bool { throw Self.error }
  public func merge(_ request: MergeRequest) async throws -> MergeOutcome { throw Self.error }
  public func pauseSession(id: String) async throws { throw Self.error }
  public func resumeSession(id: String) async throws { throw Self.error }
  public func resumeSessionRun(id: String) async throws { throw Self.error }
  public func markPullRequestReady(sessionID: String) async throws { throw Self.error }
  public func snoozeSession(id: String, term: SnoozeTerm) async throws -> SnoozeTerm { throw Self.error }
  public func unsnoozeSession(id: String) async throws { throw Self.error }
  public func sendMessage(
    sessionID: String, chatID: String, text: String, uploadIDs: [String], shouldHoldIfBlocked: Bool
  ) async throws -> SendOutcome { throw Self.error }
  public func withdrawHeldReply(sessionID: String, chatID: String, replyID: String) async throws -> HeldReply? { throw Self.error }
  public func readChatFile(sessionID: String, chatID: String, name: String, offset: Int) async throws -> ChatFilePart { throw Self.error }
  public func uploadChannel(sessionID: String, chatID: String, daemonID: String) -> (any ChatUploadChannel)? { nil }
  public func terminalChannel(sessionID: String, chatID: String, daemonID: String) -> (any ChatTerminalChannel)? { nil }
  public func trashedChats(sessionID: String) async throws -> [Chat] { throw Self.error }
  public func restoreChat(sessionID: String, chatID: String) async throws { throw Self.error }
  public func trashedSessions() async throws -> TrashedSessions { throw Self.error }
  public func restoreSession(id: String) async throws -> RestoredSession { throw Self.error }
  public func deleteSession(id: String) async throws { throw Self.error }
  public func emptyTrash() async throws -> Int { throw Self.error }
  public func answerQuestion(sessionID: String, chatID: String, questionID: String, answer: QuestionAnswer) async throws { throw Self.error }
  public func closeTask(_ task: HumanTask, sessionID: String, answer: String?) async throws -> Bool { throw Self.error }
  public func newChat(sessionID: String, title: String, firstMessage: String, agent: AgentChoice) async throws -> String { throw Self.error }
  public func recordChat(sessionID: String, chatID: String, title: String, agent: AgentChoice) async throws { throw Self.error }
  public func timeline(sessionID: String) async throws -> [TimelineStep] { throw Self.error }
  public func labels(machineID: String) async throws -> [SessionLabel] { throw Self.error }
  public func setLabels(sessionID: String, labelIDs: [String]) async throws { throw Self.error }
  public func createLabel(machineID: String, name: String, color: String) async throws -> SessionLabel { throw Self.error }
  public func sendBack(_ session: Session, note: String) async throws { throw Self.error }
  public func savedViews() async throws -> SavedViews { throw Self.error }
  public func scheduledJobs() async throws -> [ScheduledJob] { throw Self.error }
  public func repoSettings(_ repo: Repository, machineID: String) async throws -> RepoSettings { throw Self.error }
  public func machineSettings(machineID: String) async throws -> MachineSettings { throw Self.error }
  public func pullRequests(_ repo: Repository, machineID: String) async throws -> [PullRequestOption] { throw Self.error }
  public func agentAccounts(machineID: String, refresh: Bool) async throws -> [AgentAccountInfo] { throw Self.error }
  public func agents(machineID: String) async throws -> [String] { throw Self.error }
  public func issues(_ repo: Repository, machineID: String, query: String) async throws -> [IssueOption] { throw Self.error }
  public func addableAgents(machineID: String) async throws -> [AddableAgent] { throw Self.error }
  public func saveAgent(machineID: String, _ change: AgentChange) async throws -> String { throw Self.error }
  public func removeAgent(machineID: String, name: String) async throws { throw Self.error }
  public func software(machineID: String) async throws -> MachineSoftware { throw Self.error }
  public func updateSoftware(machineID: String) async throws -> MachineSoftware { throw Self.error }
  public func restartMachine(id: String) async throws -> MachineSoftware { throw Self.error }
  public func updateMachineSettings(machineID: String, _ settings: MachineSettings) async throws { throw Self.error }
  public func setEncryptionRequired(machineID: String, _ on: Bool) async throws -> MachineSettings { throw Self.error }
  public func updateRepoSettings(_ repo: Repository, machineID: String, _ settings: RepoSettings) async throws { throw Self.error }
  public func setJobEnabled(_ job: ScheduledJob, _ enabled: Bool) async throws { throw Self.error }
  public func runJobNow(_ job: ScheduledJob) async throws -> String? { throw Self.error }
  public func saveJob(_ job: ScheduledJob) async throws -> ScheduledJob { throw Self.error }
  public func deleteJob(_ job: ScheduledJob) async throws { throw Self.error }
  public func createSavedView(
    name: String, description: String, filter: FacetFilter, display: ViewDisplayOptions
  ) async throws -> SavedView { throw Self.error }
  public func updateSavedViewDisplay(
    id: String, change: ViewDisplayOptions, fallback: ViewDisplayOptions
  ) async throws -> SavedView { throw Self.error }
  public func updateSavedViewFilter(id: String, filter: FacetFilter) async throws -> SavedView { throw Self.error }
  public func deleteSavedView(id: String) async throws { throw Self.error }
  public func reorderViewTabs(_ targets: [String]) async throws { throw Self.error }
  public func proofViewURL(_ session: Session) async throws -> URL? { throw Self.error }
  public func checkRepository(path: String) async throws -> RepoCheck { throw Self.error }
  public func registerRepository(path: String, name: String) async throws -> Repository { throw Self.error }
  public func cloneRepository(_ repository: Repository, to path: String) async throws -> Repository { throw Self.error }
  public func stopChat(sessionID: String, chatID: String) async throws { throw Self.error }
  public func renameChat(sessionID: String, chatID: String, title: String) async throws { throw Self.error }
  public func deleteChat(sessionID: String, chatID: String) async throws { throw Self.error }
  public func startSession(_ request: NewSession) -> AsyncThrowingStream<SessionStartEvent, Error> { AsyncThrowingStream { $0.finish(throwing: Self.error) } }
  public func setServing(sessionID: String, on: Bool) async throws { throw Self.error }
  public func switchAccount(sessionID: String, chatID: String, accountID: String) async throws { throw Self.error }
  public func favorites() async throws -> [String] { throw Self.error }
  public func setFavorite(_ target: String) async throws { throw Self.error }
  public func removeFavorite(_ target: String) async throws { throw Self.error }
}

/// The fake backend's uploads: each file is acknowledged whole and named `upload-<file name>`.
public struct FakeUploadChannel: ChatUploadChannel {
  /// Why the next file is refused, if it is.
  let refusal: @Sendable () -> String?

  public init(refusal: @escaping @Sendable () -> String? = { nil }) { self.refusal = refusal }

  public func upload(_ file: URL, progress: @escaping @Sendable (Double) -> Void) async -> UploadResult {
    if let why = refusal() { return .failed(why) }
    progress(1)
    return .uploaded(id: "upload-\(file.lastPathComponent)")
  }

  public func close() async {}
}

/// The fake backend's terminal: a greeting, then each typed byte echoed back.
public final class FakeTerminalChannel: ChatTerminalChannel, @unchecked Sendable {
  let greeting: String
  let refusal: @Sendable () -> String?
  let lock = NSLock()
  var continuation: AsyncStream<TerminalEvent>.Continuation?

  public init(greeting: String, refusal: @escaping @Sendable () -> String? = { nil }) {
    self.greeting = greeting
    self.refusal = refusal
  }

  public func events() async -> AsyncStream<TerminalEvent> {
    let (stream, c) = AsyncStream.makeStream(of: TerminalEvent.self)
    lock.withLock { continuation = c }
    if let why = refusal() {
      c.yield(.ended(why))
      return stream
    }
    c.yield(.connected)
    c.yield(.output(Data(greeting.utf8)))
    return stream
  }

  public func send(_ bytes: Data) async { _ = lock.withLock { continuation?.yield(.output(bytes)) } }
  public func resize(cols: Int, rows: Int) async {}
  public func close() async { lock.withLock { continuation?.finish() } }
}

extension Session {
  /// Moves an ask that was a task to the reader's next one, if any, as bossd does.
  fileprivate mutating func askNextTask(after id: String) {
    guard attention.humanTaskID == id else { return }
    guard let next = humanTasks.first(where: isForReader) else { return attention = Attention(kind: .inProgress) }
    (attention.humanTaskID, attention.sentence, attention.targetChatID) = (next.id, next.title, next.chatID)
  }
}
