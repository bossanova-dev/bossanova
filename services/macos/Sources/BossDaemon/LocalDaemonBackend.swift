import BossClient
import BossCore
import BossProto
import Connect
import Foundation

/// The signed-out backend: this Mac's bossd over its unix socket, as the TUI reaches it.
///
/// bossd's socket API has no organizations or snooze; those are left out of `capabilities`, and
/// screens hide them.
public struct LocalDaemonBackend: BossBackend {
  public static let machineID = "local"

  let endpoint: DaemonEndpoint
  let client: Bossanova_V1_DaemonServiceClient
  var pace = WatchPace()
  private(set) var sharedChats = SharedChats()

  public init(endpoint: DaemonEndpoint = .resolve()) {
    self.init(endpoint: endpoint, client: endpoint.client())
  }

  init(endpoint: DaemonEndpoint, client: Bossanova_V1_DaemonServiceClient) {
    self.endpoint = endpoint
    self.client = client
  }

  /// A unix socket on this Mac: a change of network cannot strand a read on it.
  public var crossesNetwork: Bool { false }

  public var capabilities: BackendCapabilities {
    [
      .answerQuestions, .stopChats, .localRepositories, .localFiles, .machineContent, .sessionActions,
      .proofLinks, .localSurface,
    ]
  }

  /// Unwraps a unary response, mapping Connect errors to the app's error kinds.
  func call<T>(_ response: ResponseMessage<T>) throws -> T {
    switch response.result {
    case .success(let m): return m
    case .failure(let e): throw Self.map(e)
    }
  }

  func scheduleCall<T>(_ r: ResponseMessage<T>) throws -> T {
    if case .failure(let e) = r.result, let refused = BackendError.refusal(e) { throw refused }
    return try call(r)
  }

  static func map(_ e: ConnectError) -> BackendError {
    let message = e.message ?? e.localizedDescription
    switch e.code {
    case .notFound: return BackendError(.notFound, message)
    case .unauthenticated, .permissionDenied: return BackendError(.unauthenticated, message)
    case .unimplemented:
      return BackendError(.unsupported, "This version of Bossanova can't do that yet. Update Bossanova to use it.")
    case .unavailable, .deadlineExceeded:
      return BackendError(.offline, "Bossanova isn’t answering on this Mac.", neverLeft: e.exception is DialFailure)
    default:
      if needsUpdate(message) { return .updateNeeded }
      return .other(e.code, message)
    }
  }

  public func sessions() async throws -> SessionList {
    let r = try call(await client.listSessions(request: .init(), headers: [:]))
    return SessionList(sessions: r.sessions.map(Self.local))
  }

  public func session(id: String) async throws -> Session {
    var req = Bossanova_V1_GetSessionRequest()
    req.id = id
    return Self.local(try call(await client.getSession(request: req, headers: [:])).session)
  }

  /// bossd leaves daemon_id empty on its own reads; every session here runs on this Mac, which
  /// `machines()` names `local`, so machine picks and labels match them.
  static func local(_ p: Bossanova_V1_Session) -> Session {
    var s = Session(p)
    if s.daemonID.isEmpty { s.daemonID = machineID }
    return s
  }

  static func unwrap<T>(_ r: ResponseMessage<T>) throws -> T {
    switch r.result {
    case .success(let m): return m
    case .failure(let e): throw map(e)
    }
  }

  public func transcript(sessionID: String, chatID: String) async throws -> Transcript {
    try await transcript(sessionID: sessionID, chatID: chatID, after: nil).transcript
  }

  public func transcript(sessionID: String, chatID: String, after last: TranscriptPage?) async throws -> TranscriptPage {
    try await sharedChats.read(chatID, after: last) { last, isFolded in
      let req = Self.transcriptRequest(sessionID: sessionID, chatID: chatID, after: last, isFolded: isFolded)
      return TranscriptPage(try call(await client.getChatTranscript(request: req, headers: [:])), after: last)
    }
  }

  public func agentTurns(sessionID: String, chatID: String, id: String) async throws -> Transcript {
    let req = Self.transcriptRequest(sessionID: sessionID, chatID: chatID, agentTurnsID: id)
    return TranscriptPage(try call(await client.getChatTranscript(request: req, headers: [:]))).transcript
  }

  static func transcriptRequest(
    sessionID: String, chatID: String, after last: TranscriptPage? = nil, isFolded: Bool = false, agentTurnsID: String = ""
  ) -> Bossanova_V1_GetChatTranscriptRequest {
    var req = Bossanova_V1_GetChatTranscriptRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    req.maxMessages = Int32(Transcript.readLimit)
    req.shouldIncludeActivity = true
    req.shouldFoldAgentTurns = isFolded
    req.agentTurnsID = agentTurnsID
    if let last, !last.revision.isEmpty {
      req.knownRevision = last.revision
      req.maxWaitMs = TranscriptPage.holdMilliseconds
    }
    return req
  }

  /// This Mac's name as the system has it. `ProcessInfo.hostName` looks it up on the network, for
  /// which macOS asks a new person whether Bossanova may find devices there.
  static let hostName: String = {
    var name = [CChar](repeating: 0, count: 256)
    guard gethostname(&name, name.count - 1) == 0 else { return "This Mac" }
    return String(cString: name).split(separator: ".").first.map(String.init) ?? "This Mac"
  }()

  public func machines() async throws -> [Machine] {
    let online = (try? await sessions()) != nil
    let settings = try? call(await client.getSettings(request: .init(), headers: [:])).settings
    let host = Self.hostName
    return [Machine(id: Self.machineID, hostname: host, isOnline: online, isEncryptionRequired: settings?.isEncryptionRequired)]
  }

  public func repositories() async throws -> [Repository] {
    try call(await client.listRepos(request: .init(), headers: [:])).repos.map {
      Repository($0, machineID: Self.machineID)
    }
  }

  public func organizations() async throws -> [Organization] { [] }

  public func renameSession(id: String, title: String) async throws {
    var req = Bossanova_V1_UpdateSessionRequest()
    req.id = id
    req.title = title
    _ = try call(await client.updateSession(request: req, headers: [:]))
  }

  public func setOrchestrator(id: String, on: Bool) async throws {
    var req = Bossanova_V1_UpdateSessionRequest()
    req.id = id
    req.isOrchestrator = on
    _ = try call(await client.updateSession(request: req, headers: [:]))
  }

  public func archiveSession(id: String, discardFiles: Bool) async throws -> Bool {
    var req = Bossanova_V1_ArchiveSessionRequest()
    req.id = id
    req.shouldDiscardFiles = discardFiles
    let response = await client.archiveSession(request: req, headers: [:])
    if case .failure(let e) = response.result, let refused = BackendError.archiveRefusal(e) { throw refused }
    return try !call(response).isDeferred
  }

  /// Every session here runs on this Mac, so all of its archived sessions are the caller's own.
  public func trashedSessions() async throws -> TrashedSessions {
    var req = Bossanova_V1_ListSessionsRequest()
    req.includeArchived = true
    let all = try call(await client.listSessions(request: req, headers: [:])).sessions.map(Self.local)
    return TrashedSessions(sessions: SessionTrash.listed(all, ownMachines: [Self.machineID]))
  }

  /// bossd streams the setup script's output while the worktree comes back, then the session; a
  /// failed script still restores it, and its error is passed on.
  public func restoreSession(id: String) async throws -> RestoredSession {
    var req = Bossanova_V1_ResurrectSessionRequest()
    req.id = id
    let stream = client.resurrectSession(headers: [:])
    try stream.send(req)
    var restored: RestoredSession?
    for await result in stream.results() {
      switch result {
      case .headers: break
      case .message(let m):
        if case .sessionResurrected(let r) = m.event {
          restored = RestoredSession(session: Self.local(r.session), setupError: r.setupError)
        }
      case .complete(let code, let error, _):
        if code != .ok { throw (error as? ConnectError).map(Self.map) ?? BackendError(.failed, "Could not restore the session") }
      }
    }
    guard let restored else { throw BackendError(.failed, "The restore ended without the session") }
    return restored
  }

  public func deleteSession(id: String) async throws {
    var req = Bossanova_V1_RemoveSessionRequest()
    req.id = id
    _ = try call(await client.removeSession(request: req, headers: [:]))
  }

  public func emptyTrash() async throws -> Int {
    Int(try call(await client.emptyTrash(request: .init(), headers: [:])).deletedCount)
  }

  /// The operator merge the TUI and `boss merge --approve` use: it approves a review park first,
  /// refuses a FIX, and runs the tracker's mark-merged bookkeeping.
  public func merge(_ request: MergeRequest) async throws -> MergeOutcome {
    var req = Bossanova_V1_OperatorMergeSessionRequest()
    req.id = request.sessionID
    req.expectedHeadSha = request.expectedHeadSHA
    req.shouldApprove = request.shouldApprove
    req.waives = request.waives
    return MergeOutcome(pr: request.pr, try call(await client.operatorMergeSession(request: req, headers: [:])))
  }

  public func pauseSession(id: String) async throws {
    var req = Bossanova_V1_PauseSessionRequest()
    req.id = id
    _ = try call(await client.pauseSession(request: req, headers: [:]))
  }

  public func resumeSession(id: String) async throws {
    var req = Bossanova_V1_ResumeSessionRequest()
    req.id = id
    _ = try call(await client.resumeSession(request: req, headers: [:]))
  }

  public func resumeSessionRun(id: String) async throws {
    var req = Bossanova_V1_ResumeSessionRunRequest()
    req.sessionID = id
    _ = try call(await client.resumeSessionRun(request: req, headers: [:]))
  }

  public func markPullRequestReady(sessionID: String) async throws {
    var req = Bossanova_V1_MarkDraftReadyRequest()
    req.sessionID = sessionID
    _ = try call(await client.markDraftReady(request: req, headers: [:]))
  }

  public func snoozeSession(id: String, term: SnoozeTerm) async throws -> SnoozeTerm {
    throw BackendError.unsupported("Snooze")
  }
  public func unsnoozeSession(id: String) async throws { throw BackendError.unsupported("Snooze") }

  /// Files reach a local agent as paths in the message (`.localFiles`), so no upload is named.
  public func sendMessage(
    sessionID: String, chatID: String, text: String, uploadIDs: [String], shouldHoldIfBlocked: Bool
  ) async throws -> SendOutcome {
    var req = Bossanova_V1_SendChatMessageRequest()
    req.agentSessionID = chatID
    req.message = text
    req.wakeIfAsleep = true
    req.submit = true
    req.shouldHoldIfBlocked = shouldHoldIfBlocked
    return SendOutcome(try call(await client.sendChatMessage(request: req, headers: [:])))
  }

  public func withdrawHeldReply(sessionID: String, chatID: String, replyID: String) async throws -> HeldReply? {
    var req = Bossanova_V1_WithdrawHeldReplyRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    req.heldReplyID = replyID
    let r = try call(await client.withdrawHeldReply(request: req, headers: [:]))
    return r.isWithdrawn ? HeldReply(r.reply) : nil
  }

  public func readChatFile(sessionID: String, chatID: String, name: String, offset: Int) async throws -> ChatFilePart {
    var req = Bossanova_V1_ReadChatFileRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    req.fileName = name
    req.offset = Int64(offset)
    let part = try call(await client.readChatFile(request: req, headers: [:])).part
    return ChatFilePart(data: part.data, total: Int(part.totalBytes))
  }

  public func uploadChannel(sessionID: String, chatID: String, daemonID: String) -> (any ChatUploadChannel)? { nil }

  public func trashedChats(sessionID: String) async throws -> [Chat] {
    var req = Bossanova_V1_ListTrashedChatsRequest()
    req.sessionID = sessionID
    return try call(await client.listTrashedChats(request: req, headers: [:])).chats.map { Chat($0) }
  }

  public func restoreChat(sessionID: String, chatID: String) async throws {
    var req = Bossanova_V1_RestoreChatRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    _ = try call(await client.restoreChat(request: req, headers: [:]))
  }
  /// A local chat's terminal is its tmux session, which the app attaches to directly.
  public func terminalChannel(sessionID: String, chatID: String, daemonID: String) -> (any ChatTerminalChannel)? { nil }

  /// Restarts the chat's agent in a new tmux session, resuming its transcript, as the web wakes a
  /// chat before attaching to it.
  public func wakeChat(sessionID: String, chatID: String) async throws -> String? {
    var req = Bossanova_V1_WakeChatRequest()
    req.agentSessionID = chatID
    let name = try call(await client.wakeChat(request: req, headers: [:])).tmuxSessionName
    return name.isEmpty ? nil : name
  }

  public func answerQuestion(sessionID: String, chatID: String, questionID: String, answer: QuestionAnswer) async throws {
    var req = Bossanova_V1_AnswerChatRequest()
    req.agentSessionID = chatID
    req.questionID = questionID
    answer.apply(to: &req)
    if try !call(await client.answerChat(request: req, headers: [:])).isAnswered {
      throw BackendError.questionStillShown
    }
  }

  public func closeTask(_ task: HumanTask, sessionID: String, answer: String?) async throws -> Bool {
    try await BackendError.unlessTaskClosed {
      guard let answer else {
        var req = Bossanova_V1_CancelHumanTaskRequest()
        (req.id, req.agentSessionID) = (task.id, task.chatID)
        _ = try call(await client.cancelHumanTask(request: req, headers: [:]))
        return
      }
      var req = Bossanova_V1_AnswerHumanTaskRequest()
      (req.id, req.agentSessionID, req.answer) = (task.id, task.chatID, answer)
      _ = try call(await client.answerHumanTask(request: req, headers: [:]))
    }
  }

  public func newChat(sessionID: String, title: String, firstMessage: String, agent: AgentChoice) async throws -> String {
    let id = try await record(sessionID: sessionID, chatID: UUID().uuidString.lowercased(), title: title, agent: agent)
    if !firstMessage.isEmpty { _ = try await sendMessage(sessionID: sessionID, chatID: id, text: firstMessage) }
    return id
  }

  public func recordChat(sessionID: String, chatID: String, title: String, agent: AgentChoice) async throws {
    try await recordDerivedChat { resume in
      _ = try await record(sessionID: sessionID, chatID: chatID, title: title, agent: agent, resume: resume)
    }
  }

  func record(
    sessionID: String, chatID: String, title: String, agent: AgentChoice = AgentChoice(), resume: Bool = false
  ) async throws -> String {
    var req = Bossanova_V1_RecordChatRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    req.title = title
    req.resume = resume
    if !agent.agent.isEmpty { req.agentName = agent.agent }
    if !agent.model.isEmpty { req.model = agent.model }
    if !agent.effort.isEmpty { req.effort = agent.effort }
    let chat = try call(await client.recordChat(request: req, headers: [:])).chat
    return chat.agentSessionID.isEmpty ? chatID : chat.agentSessionID
  }

  public func stopChat(sessionID: String, chatID: String) async throws {
    var req = Bossanova_V1_StopChatAgentRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    _ = try call(await client.stopChatAgent(request: req, headers: [:]))
  }

  public func renameChat(sessionID: String, chatID: String, title: String) async throws {
    var req = Bossanova_V1_UpdateChatTitleRequest()
    req.agentSessionID = chatID
    req.title = title
    _ = try call(await client.updateChatTitle(request: req, headers: [:]))
  }

  public func deleteChat(sessionID: String, chatID: String) async throws {
    var req = Bossanova_V1_DeleteChatRequest()
    req.agentSessionID = chatID
    req.sessionID = sessionID
    req.reason = .userRequested
    _ = try call(await client.deleteChat(request: req, headers: [:]))
  }

  public func startSession(_ request: NewSession) -> AsyncThrowingStream<SessionStartEvent, Error> {
    let client = self.client
    return AsyncThrowingStream { continuation in
      let task = Task {
        var req = Bossanova_V1_CreateSessionRequest()
        req.repoID = request.repository.machineRepoIDs[Self.machineID] ?? request.repository.machineRepoIDs.values.first ?? ""
        req.title = request.name
        req.plan = request.firstMessage
        req.baseBranch = request.baseBranch
        req.isQuickChat = request.kind == .quickChat
        if !request.agent.agent.isEmpty { req.agentName = request.agent.agent }
        if !request.agent.model.isEmpty { req.model = request.agent.model }
        if !request.agent.effort.isEmpty { req.effort = request.agent.effort }
        if let account = request.accountID { req.accountID = account }
        if let pr = request.pullRequest { req.prNumber = Int32(pr) }
        if let issue = request.issue {
          req.trackerIssue = issue.proto
          req.trackerID = issue.id
          req.trackerURL = issue.url
        }
        let stream = client.createSession(headers: [:])
        do {
          try stream.send(req)
        } catch {
          continuation.finish(throwing: error)
          return
        }
        for await result in stream.results() {
          switch result {
          case .headers: break
          case .message(let m):
            switch m.event {
            case .setupOutput(let o): continuation.yield(.output(o.text))
            case .sessionCreated(let c): continuation.yield(.created(Session(c.session)))
            case .none: break
            }
          case .complete(let code, let error, _):
            if code != .ok {
              continuation.finish(
                throwing: (error as? ConnectError).map(Self.map) ?? BackendError(.failed, "Could not start the session"))
              return
            }
          }
        }
        continuation.finish()
      }
      continuation.onTermination = { _ in task.cancel() }
    }
  }

  public func setServing(sessionID: String, on: Bool) async throws {
    if on {
      var req = Bossanova_V1_StartSessionServeRequest()
      req.sessionID = sessionID
      _ = try call(await client.startSessionServe(request: req, headers: [:]))
    } else {
      var req = Bossanova_V1_StopSessionServeRequest()
      req.sessionID = sessionID
      _ = try call(await client.stopSessionServe(request: req, headers: [:]))
    }
  }

  public func switchAccount(sessionID: String, chatID: String, accountID: String) async throws {
    var req = Bossanova_V1_SwitchSessionAgentAccountRequest()
    (req.sessionID, req.agentSessionID, req.accountID, req.force) = (sessionID, chatID, accountID, true)
    _ = try call(await client.switchSessionAgentAccount(request: req, headers: [:]))
  }

  public func continueChat(sessionID: String, chatID: String, with agentName: String, force: Bool) async throws {
    var req = Bossanova_V1_SwitchSessionAgentAccountRequest()
    (req.sessionID, req.agentSessionID, req.continueWithAgent, req.force) = (sessionID, chatID, agentName, force)
    _ = try call(await client.switchSessionAgentAccount(request: req, headers: [:]))
  }

  public func favorites() async throws -> [String] { LocalFavorites().list() }
  public func setFavorite(_ target: String) async throws { LocalFavorites().add(target) }
  public func removeFavorite(_ target: String) async throws { LocalFavorites().remove(target) }

  public func timeline(sessionID: String) async throws -> [TimelineStep] {
    var req = Bossanova_V1_GetSessionTimelineRequest()
    req.sessionID = sessionID
    return try call(await client.getSessionTimeline(request: req, headers: [:])).steps.enumerated()
      .map { TimelineStep(index: $0.offset, $0.element) }
  }

  public func labels(machineID: String) async throws -> [SessionLabel] {
    try call(await client.listSessionLabels(request: .init(), headers: [:])).labels
      .map { SessionLabel(id: $0.id, name: $0.name, color: $0.color) }
  }

  public func setLabels(sessionID: String, labelIDs: [String]) async throws {
    var req = Bossanova_V1_SetSessionLabelsRequest()
    req.sessionID = sessionID
    req.labelIds = labelIDs
    _ = try call(await client.setSessionLabels(request: req, headers: [:]))
  }

  public func createLabel(machineID: String, name: String, color: String) async throws -> SessionLabel {
    var req = Bossanova_V1_CreateSessionLabelRequest()
    req.name = name
    req.color = color
    let l = try call(await client.createSessionLabel(request: req, headers: [:])).label
    return SessionLabel(id: l.id, name: l.name, color: l.color)
  }

  public func sendBack(_ session: Session, note: String) async throws {
    var req = Bossanova_V1_SendBackToRepairRequest()
    req.id = session.id
    req.expectedHeadSha = session.prHeadSHA
    req.expectedProofDigest = session.prProofDigest
    req.note = note
    let r = try call(await client.sendBackToRepair(request: req, headers: [:]))
    if !r.isSentBack { throw BackendError(.failed, r.reason.isEmpty ? "The session was not sent back" : r.reason) }
  }

  public func checkRepository(path: String) async throws -> RepoCheck {
    var req = Bossanova_V1_ValidateRepoPathRequest()
    req.localPath = path
    let r = try call(await client.validateRepoPath(request: req, headers: [:]))
    return RepoCheck(
      isValid: r.isValid, error: r.errorMessage, originURL: r.originURL,
      defaultBranch: r.defaultBranch.isEmpty ? "main" : r.defaultBranch)
  }

  public func registerRepository(path: String, name: String) async throws -> Repository {
    let check = try await checkRepository(path: path)
    guard check.isValid else { throw BackendError(.failed, check.error.isEmpty ? "Not a git repository" : check.error) }
    var req = Bossanova_V1_RegisterRepoRequest()
    req.localPath = path
    req.displayName = name
    req.defaultBaseBranch = check.defaultBranch
    req.shouldDetectSetupScript = true
    return Repository(try call(await client.registerRepo(request: req, headers: [:])).repo, machineID: Self.machineID)
  }

  public func cloneRepository(_ repository: Repository, to path: String) async throws -> Repository {
    var req = Bossanova_V1_CloneAndRegisterRepoRequest()
    req.cloneURL = repository.cloneURL
    req.localPath = path
    req.displayName = repository.displayName
    req.defaultBaseBranch = repository.defaultBranch
    req.shouldDetectSetupScript = true
    return Repository(try call(await client.cloneAndRegisterRepo(request: req, headers: [:])).repo, machineID: Self.machineID)
  }

  /// A page this daemon published itself comes first; a hosted page is minted through the
  /// daemon's own sign-in; otherwise the server's link.
  public func proofViewURL(_ session: Session) async throws -> URL? {
    guard let pr = session.prNumber else { return nil }
    var local = Bossanova_V1_GetProofPageLinkRequest()
    local.repoID = session.repoID
    local.prNumber = Int32(pr)
    if case .success(let r) = await client.getProofPageLink(request: local, headers: [:]).result, let u = URL(string: r.pageURL) {
      // A hosted upload is recorded as the web app's review route, which would load the web app
      // around the page; it opens through a view link minted for that page's head, with its key.
      guard let mint = Self.mintRequest(page: r.pageURL, head: r.headSha, session) else { return u }
      return await minted(mint, key: r.pageURL)
    }
    let href = ProofLink.href(session) ?? ""
    if let mint = Self.mintRequest(page: href, head: session.prProofHeadSHA, session) ?? Self.mintRequest(session),
      let url = await minted(mint, key: href)
    {
      return url
    }
    return session.attention.proofURL.isEmpty ? nil : URL(string: session.attention.proofURL)
  }

  /// A view link from the daemon's sign-in, carrying the page key from `key`'s address.
  func minted(_ req: Bossanova_V1_MintHostedProofViewLinkRequest, key: String) async -> URL? {
    guard case .success(let r) = await client.mintHostedProofViewLink(request: req, headers: [:]).result,
      let url = URL(string: r.viewURL)
    else { return nil }
    return ProofLink.with(fragment: ProofLink.keyFragment(key), url)
  }

  /// The mint for a recorded page that is the session's own hosted review route, for that page's
  /// head; nil for any other page, which opens as it is.
  static func mintRequest(page: String, head: String, _ s: Session) -> Bossanova_V1_MintHostedProofViewLinkRequest? {
    guard ProofLink.isHostedReview(page, of: s) else { return nil }
    return mintRequest(s, head: head)
  }

  /// The mint for the session's newest hosted page, at its proof's head.
  static func mintRequest(_ s: Session, head: String? = nil) -> Bossanova_V1_MintHostedProofViewLinkRequest? {
    guard let pr = s.prNumber else { return nil }
    var req = Bossanova_V1_MintHostedProofViewLinkRequest()
    req.repoOriginURL = s.repoOriginURL
    req.prNumber = Int32(pr)
    req.headSha = head ?? s.prProofHeadSHA
    return req
  }

  public func savedViews() async throws -> SavedViews { LocalSavedViews().ordered }
  public func createSavedView(
    name: String, description: String, filter: FacetFilter, display: ViewDisplayOptions
  ) async throws -> SavedView {
    LocalSavedViews().add(name: name, description: description, filter: filter, display: display)
  }
  public func updateSavedViewFilter(id: String, filter: FacetFilter) async throws -> SavedView {
    guard let v = LocalSavedViews().update(id: id, filter: filter) else { throw BackendError(.notFound, "View not found") }
    return v
  }
  public func updateSavedViewDisplay(
    id: String, change: ViewDisplayOptions, fallback: ViewDisplayOptions
  ) async throws -> SavedView {
    guard let v = LocalSavedViews().update(id: id, change: change, fallback: fallback) else {
      throw BackendError(.notFound, "View not found")
    }
    return v
  }
  public func deleteSavedView(id: String) async throws { LocalSavedViews().remove(id: id) }
  public func reorderViewTabs(_ targets: [String]) async throws { LocalSavedViews().reorder(targets) }

  public func scheduledJobs() async throws -> [ScheduledJob] {
    let host = Self.hostName
    return try call(await client.listCronJobs(request: .init(), headers: [:])).cronJobs.map {
      ScheduledJob($0, machineID: Self.machineID, machineName: host)
    }
  }

  public func setJobEnabled(_ job: ScheduledJob, _ enabled: Bool) async throws {
    var req = Bossanova_V1_UpdateCronJobRequest()
    req.id = job.id
    req.isEnabled = enabled
    _ = try scheduleCall(await client.updateCronJob(request: req, headers: [:]))
  }

  public func runJobNow(_ job: ScheduledJob) async throws -> String? {
    var req = Bossanova_V1_RunCronJobNowRequest()
    req.id = job.id
    let r = try scheduleCall(await client.runCronJobNow(request: req, headers: [:]))
    return r.skippedReason.isEmpty ? nil : r.skippedReason
  }

  /// The daemon's agents, the one it runs when none is chosen first.
  public func agents(machineID: String) async throws -> [String] {
    let names = try call(await client.listAgents(request: .init(), headers: [:])).agents.map(\.name)
    let preferred = (try? call(await client.getSettings(request: .init(), headers: [:])).settings.defaultAgent) ?? ""
    return AgentChoice.defaultFirst(names, defaultAgent: preferred)
  }

  public func saveJob(_ job: ScheduledJob) async throws -> ScheduledJob {
    let stored: Bossanova_V1_CronJob
    if job.id.isEmpty {
      var req = Bossanova_V1_CreateCronJobRequest()
      req.repoID = job.repoID
      req.name = job.name
      req.prompt = job.prompt
      req.schedule = job.schedule
      req.timezone = job.timezone
      req.isEnabled = job.isEnabled
      req.targetChatID = job.targetChatID
      job.writeLimits(to: &req)
      stored = try call(await client.createCronJob(request: req, headers: [:])).cronJob
      if stored.targetChatID != job.targetChatID {
        try await deleteJob(ScheduledJob(stored, machineID: job.machineID, machineName: job.machineName))
        throw ScheduledJob.targetDropped
      }
      let saved = ScheduledJob(stored, machineID: job.machineID, machineName: job.machineName)
      if !job.hasLimits(in: saved) {
        // Deleted, so a second press of Add makes one job and not two.
        try await deleteJob(saved)
        throw ScheduledJob.limitsDropped
      }
    } else {
      var req = Bossanova_V1_UpdateCronJobRequest()
      req.id = job.id
      req.name = job.name
      req.prompt = job.prompt
      req.schedule = job.schedule
      req.timezone = job.timezone
      req.isEnabled = job.isEnabled
      if let target = job.changedTargetChatID {
        req.targetChatID = target
        if !target.isEmpty && job.cancelsInProgress { req.concurrencyPolicy = .skip }
      }
      job.writeLimits(to: &req)
      stored = try call(await client.updateCronJob(request: req, headers: [:])).cronJob
      if let target = job.changedTargetChatID, stored.targetChatID != target { throw ScheduledJob.targetDropped }
      if !job.hasLimits(in: ScheduledJob(stored, machineID: job.machineID, machineName: job.machineName)) {
        if let back = job.withoutDroppedLimit { _ = try await saveJob(back) }
        throw ScheduledJob.limitsDropped
      }
    }
    return ScheduledJob(stored, machineID: job.machineID, machineName: job.machineName)
  }

  public func deleteJob(_ job: ScheduledJob) async throws {
    var req = Bossanova_V1_DeleteCronJobRequest()
    req.id = job.id
    _ = try call(await client.deleteCronJob(request: req, headers: [:]))
  }

  public func repoSettings(_ repo: Repository, machineID: String) async throws -> RepoSettings {
    var req = Bossanova_V1_GetRepoSettingsRequest()
    req.id = repo.machineRepoIDs[Self.machineID] ?? repo.machineRepoIDs.values.first ?? ""
    return RepoSettings(try call(await client.getRepoSettings(request: req, headers: [:])).settings)
  }

  public func updateRepoSettings(_ repo: Repository, machineID: String, _ s: RepoSettings) async throws {
    var req = Bossanova_V1_UpdateRepoRequest()
    req.id = repo.machineRepoIDs[Self.machineID] ?? repo.machineRepoIDs.values.first ?? ""
    req.displayName = s.displayName
    req.mergeStrategy = s.mergeStrategy.rawValue
    req.canAutoMerge = s.canAutoMerge
    req.canAutoMergeDependabot = s.canAutoMergeDependabot
    req.canAutoRepair = s.canAutoRepair
    req.shouldKeepBranchesCurrent = s.shouldKeepBranchesCurrent
    req.shouldArchiveSessionsAfterMerge = s.shouldArchiveSessionsAfterMerge
    req.shouldArchiveSessionsAfterPrClose = s.shouldArchiveSessionsAfterPrClose
    req.shouldArchiveIdleSessions = s.shouldArchiveIdleSessions
    req.shouldCopyEnvFiles = s.shouldCopyEnvFiles
    if let v = s.shouldStackSameCode { req.shouldStackSameCode = v }
    req.canAutoDeleteBranches = s.canAutoDeleteBranches
    req.canAutoRotate = s.canAutoRotate
    if let v = s.lookAfter, v.choice != .unanswered { req.lookAfterPrs = .init(v) }
    req.setupScript = s.setupScript
    req.serveScript = s.serveScript
    if let u = s.updatedAt { req.expectedUpdatedAt = .init(millisecondsOf: u) }
    _ = try call(await client.updateRepo(request: req, headers: [:]))
  }

  static func machineSettings(from g: Bossanova_V1_GlobalSettings) -> MachineSettings {
    MachineSettings(
      worktreeBaseDir: g.worktreeBaseDir, pollIntervalSeconds: Int(g.pollIntervalSeconds), defaultAgent: g.defaultAgent,
      isErrorTrackingEnabled: g.errorTrackingEnabled, isEventTracingEnabled: g.eventTracingEnabled,
      isEncryptionRequired: g.isEncryptionRequired, addedAgents: addedAgents(g))
  }

  static func settingsUpdateRequest(_ s: MachineSettings) -> Bossanova_V1_UpdateSettingsRequest {
    var req = Bossanova_V1_UpdateSettingsRequest()
    req.worktreeBaseDir = s.worktreeBaseDir
    req.pollIntervalSeconds = Int32(s.pollIntervalSeconds)
    req.defaultAgent = s.defaultAgent
    req.errorTrackingEnabled = s.isErrorTrackingEnabled
    req.eventTracingEnabled = s.isEventTracingEnabled
    return req
  }

  static func encryptionUpdateRequest(_ on: Bool) -> Bossanova_V1_UpdateSettingsRequest {
    var req = Bossanova_V1_UpdateSettingsRequest()
    req.isEncryptionRequired = on
    return req
  }

  /// This Mac's daemon settings; its name, notifications, rotation and review pages are set
  /// with `boss settings` and stay out of this view.
  public func machineSettings(machineID: String) async throws -> MachineSettings {
    Self.machineSettings(from: try call(await client.getSettings(request: .init(), headers: [:])).settings)
  }

  public func updateMachineSettings(machineID: String, _ s: MachineSettings) async throws {
    _ = try call(await client.updateSettings(request: Self.settingsUpdateRequest(s), headers: [:]))
  }

  public func setEncryptionRequired(machineID: String, _ on: Bool) async throws -> MachineSettings {
    let g = try call(await client.updateSettings(request: Self.encryptionUpdateRequest(on), headers: [:])).settings
    return Self.machineSettings(from: g)
  }

  public func pullRequests(_ repo: Repository, machineID: String) async throws -> [PullRequestOption] {
    var req = Bossanova_V1_ListRepoPRsRequest()
    req.repoID = repo.machineRepoIDs[Self.machineID] ?? repo.machineRepoIDs.values.first ?? ""
    return try call(await client.listRepoPrs(request: req, headers: [:])).pullRequests.map(PullRequestOption.init)
  }

  public func issues(_ repo: Repository, machineID: String, query: String) async throws -> [IssueOption] {
    var req = Bossanova_V1_ListTrackerIssuesRequest()
    req.repoID = repo.machineRepoIDs[Self.machineID] ?? repo.machineRepoIDs.values.first ?? ""
    req.query = query
    return try call(await client.listTrackerIssues(request: req, headers: [:])).issues.map(IssueOption.init)
  }
}
