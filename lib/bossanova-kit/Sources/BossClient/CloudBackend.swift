import BossCore
import BossProto
import Connect
import Foundation
import SwiftProtobuf

/// The signed-in backend: bosso's OrchestratorService, with the same RPCs, headers and cadences
/// as the web app (services/web/src/shared/lib/api/api.ts).
public struct CloudBackend: BossBackend {
  /// The orchestrator API version this client was built against, as the web sends it.
  public static let apiVersion = "2026-11-08"

  let client: Bossanova_V1_OrchestratorServiceClient
  let orchestrator: URL
  public let contentGate: CloudContentGate
  let sealedAttachCustody: (any SealedAttachCustody)?
  let sealer: SealedBodySealer?

  public init(
    environment: CloudEnvironment,
    auth: CloudAuth,
    contentGate: CloudContentGate = .keyless,
    sealedAttachCustody: (any SealedAttachCustody)? = nil
  ) {
    self.init(
      environment: environment,
      auth: auth,
      contentGate: contentGate,
      sealedAttachCustody: sealedAttachCustody,
      httpClient: URLSessionHTTPClient()
    )
  }

  init(
    environment: CloudEnvironment,
    auth: CloudAuth,
    contentGate: CloudContentGate = .keyless,
    sealedAttachCustody: (any SealedAttachCustody)? = nil,
    httpClient: any HTTPClientInterface,
    contentKeys: (any ContentKeyProvider)? = nil
  ) {
    let unsealed = CloudBackend(
      environment: environment, auth: auth, contentGate: contentGate, sealedAttachCustody: sealedAttachCustody,
      sealer: nil, httpClient: httpClient)
    guard contentGate.enrolment != nil, let deviceKeys = contentGate.deviceKeys else {
      self = unsealed
      return
    }
    let keys =
      contentKeys
      ?? EnrolledContentKeys(backend: unsealed, auth: auth, environment: environment, deviceKeys: deviceKeys)
    let sealer = SealedBodySealer(keys: keys, bases: CloudSealedSettingsBases(backend: unsealed)) {
      try await unsealed.sessionOrganization(id: $0)
    }
    self = CloudBackend(
      environment: environment, auth: auth, contentGate: contentGate, sealedAttachCustody: sealedAttachCustody,
      sealer: sealer, httpClient: httpClient)
  }

  private init(
    environment: CloudEnvironment,
    auth: CloudAuth,
    contentGate: CloudContentGate,
    sealedAttachCustody: (any SealedAttachCustody)?,
    sealer: SealedBodySealer?,
    httpClient: any HTTPClientInterface
  ) {
    orchestrator = environment.orchestratorURL
    self.contentGate = contentGate
    self.sealedAttachCustody = sealedAttachCustody
    self.sealer = sealer
    var interceptors: [InterceptorFactory] = [CloudContentGate.Interceptor.factory(contentGate)]
    if let sealer {
      interceptors.append(SealedBodyInterceptor.factory(sealer))
    }
    interceptors.append(
      HeaderInterceptor.factory {
        ["Authorization": "Bearer \(try await auth.accessToken())", "Bossanova-Version": CloudBackend.apiVersion]
      })
    if let keys = contentGate.deviceKeys {
      interceptors.append(RequestSigner.factory(orchestratorURL: environment.orchestratorURL, keys: keys))
    }
    let config = ProtocolClientConfig(
      host: environment.orchestratorURL.absoluteString,
      networkProtocol: .connect,
      codec: ProtoCodec(),
      interceptors: interceptors)
    client = Bossanova_V1_OrchestratorServiceClient(
      client: ProtocolClient(httpClient: httpClient, config: config))
  }

  private var activeSealedAttachCustody: (any SealedAttachCustody)? {
    guard
      let enrolment = contentGate.enrolment,
      let custody = sealedAttachCustody,
      !enrolment.deviceID.isEmpty,
      custody.viewerDeviceID == enrolment.deviceID
    else { return nil }
    return custody
  }

  func sessionOrganization(id: String) async throws -> String? {
    var req = Bossanova_V1_ProxyGetSessionRequest()
    req.id = id
    let organizationID = try call(await client.proxyGetSession(request: req, headers: [:])).session.organizationID
    return organizationID.isEmpty ? nil : organizationID
  }

  /// The procedures behind `.fullMachineContent`'s views, which the enrolled gate still refuses.
  static let fullMachineContentProcedures: Set<String> = [
    "ProxyGetSessionTimeline",
    "ProxySendBackToRepair",
    "ProxyStartSessionServe",
    "ProxyStopSessionServe",
    "ProxyEmptyTrash",
    "ProxyResurrectSession",
    "ProxyRemoveSession",
    "MintProofViewLink",
    "ProxyListAgents",
    "ProxyListAgentModels",
    "ProxyListRepoPrs",
    "ProxyListTrackerIssues",
    "ProxyGetDaemonSettings",
    "ProxyUpdateDaemonSettings",
    "ProxyGetRepo",
    "ProxyUpdateRepo",
  ]

  public var capabilities: BackendCapabilities {
    var caps = BackendCapabilities.all.subtracting(.localRepositories)
    if !contentGate.admits(procedure: "ProxySendChatMessage") {
      caps.remove(.machineContent)
    }
    if !Self.fullMachineContentProcedures.allSatisfy(contentGate.admits(procedure:)) {
      caps.remove(.fullMachineContent)
    }
    if activeSealedAttachCustody == nil {
      caps.remove(.chatUploads)
    }
    if !contentGate.admitsSessionActions {
      caps.remove(.sessionActions)
    }
    return caps
  }

  func call<T>(_ r: ResponseMessage<T>) throws -> T { try Self.result(r) }

  static func result<T>(_ r: ResponseMessage<T>) throws -> T {
    switch r.result {
    case .success(let m): return m
    case .failure(let e): throw map(e)
    }
  }

  static func backendError(_ error: Error) -> Error {
    (error as? ConnectError).map(map) ?? error
  }

  static func map(_ e: ConnectError) -> BackendError {
    let message = e.message ?? e.localizedDescription
    if let exception = e.exception {
      if EnrolledDeviceCustody.isTransientTransportError(exception) {
        return BackendError(.offline, message.isEmpty ? "Bossanova Cloud is unreachable" : message)
      }
      if EnrolledDeviceCustody.isURLError(exception) {
        return BackendError(.failed, message)
      }
    }
    switch e.code {
    case .notFound: return BackendError(.notFound, message)
    case .unauthenticated: return BackendError(.unauthenticated, message)
    case .permissionDenied: return BackendError(.forbidden, message)
    case .unavailable, .deadlineExceeded:
      return BackendError(.offline, message.isEmpty ? "Bossanova Cloud is unreachable" : message)
    default: return BackendError(.failed, message)
    }
  }

  public func sessions() async throws -> SessionList {
    let r = try call(await client.proxyListSessions(request: .init(), headers: [:]))
    return SessionList(
      sessions: r.sessions.map { Session($0) },
      failedOrganizations: r.failedOrganizations.map(\.organizationID))
  }

  public func session(id: String) async throws -> Session {
    var req = Bossanova_V1_ProxyGetSessionRequest()
    req.id = id
    return Session(try call(await client.proxyGetSession(request: req, headers: [:])).session)
  }

  /// `ProxyStreamChats`: a snapshot, then chat, status and offline deltas folded into the list.
  public func chats(sessionID: String) -> AsyncThrowingStream<ChatList, Error> {
    let client = self.client
    return AsyncThrowingStream { continuation in
      let stream = client.proxyStreamChats(headers: [:])
      let task = Task {
        var req = Bossanova_V1_ProxyStreamChatsRequest()
        req.sessionID = sessionID
        do { try stream.send(req) } catch {
          continuation.finish(throwing: error)
          return
        }
        var list = ChatList()
        for await result in stream.results() {
          switch result {
          case .headers: break
          case .message(let m):
            list = Self.apply(m, to: list)
            continuation.yield(list)
          case .complete(let code, let error, _):
            if code == .ok {
              continuation.finish()
            } else {
              continuation.finish(throwing: (error as? ConnectError).map(Self.map) ?? BackendError(.offline, "Chat stream closed"))
            }
            return
          }
        }
        continuation.finish()
      }
      // Ending the read must end the HTTP stream too: a cancelled reader only closes the request
      // side, which leaves bosso streaming to nobody.
      continuation.onTermination = { _ in
        task.cancel()
        stream.cancel()
      }
    }
  }

  static func apply(_ e: Bossanova_V1_ProxyChatListEvent, to list: ChatList) -> ChatList {
    var list = list
    switch e.event {
    case .snapshot(let s):
      let statuses = Dictionary(s.statuses.map { ($0.agentSessionID, $0) }, uniquingKeysWith: { a, _ in a })
      list.chats = s.chats.map { m in
        var c = Chat(m)
        if let st = statuses[c.id] { c.apply(st) }
        return c
      }
      list.isDaemonOffline = false
    case .chatDelta(let d):
      let c = Chat(d.chat)
      switch d.kind {
      case .deleted: list.chats.removeAll { $0.id == c.id }
      default:
        if let i = list.chats.firstIndex(where: { $0.id == c.id }) {
          let status = list.chats[i].status
          list.chats[i] = c
          list.chats[i].status = status
        } else {
          list.chats.append(c)
        }
      }
    case .statusDelta(let d):
      if let i = list.chats.firstIndex(where: { $0.id == d.agentSessionID }) {
        list.chats[i].status = ChatStatus(d.status)
        list.chats[i].waitingReason = d.waitingReason
        if d.hasLastOutputAt { list.chats[i].lastOutputAt = d.lastOutputAt.dateValue }
      }
    case .daemonOffline:
      list.isDaemonOffline = true
    case .sessionDelta, .none:
      break
    }
    return list
  }

  public func transcript(sessionID: String, chatID: String) async throws -> Transcript {
    var req = Bossanova_V1_ProxyGetChatTranscriptRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    req.shouldIncludeActivity = true
    let r = try call(await client.proxyGetChatTranscript(request: req, headers: [:]))
    return Self.transcript(from: r)
  }

  static func transcript(from r: Bossanova_V1_ProxyGetChatTranscriptResponse) -> Transcript {
    if r.hasSealedBody {
      return Transcript(
        messages: [], exists: false,
        reason: "This transcript is end-to-end encrypted. This Mac can read it once it is a verified device.")
    }
    return Transcript(
      messages: r.messages.enumerated().map { ChatMessage(index: $0.offset, $0.element) }, exists: r.exists,
      reason: r.reason)
  }

  public func machines() async throws -> [Machine] {
    let r = try call(await client.listDaemons(request: .init(), headers: [:]))
    return r.daemons.map(Machine.init)
  }

  public func repositories() async throws -> [Repository] {
    try call(await client.proxyListReposAggregated(request: .init(), headers: [:])).repos.map(Repository.init)
  }

  public func organizations() async throws -> [Organization] {
    try call(await client.listOrganizations(request: .init(), headers: [:])).organizations.map(Organization.init)
  }

  /// bosso files a repository no organization claims under the personal organization, as the web
  /// does. Empty when the list cannot be read, so the sealer refuses.
  func personalOrganizationID() async -> String {
    ((try? await organizations()) ?? []).first(where: \.isPersonal)?.id ?? ""
  }

  private func viewerCommandHeaders(
    sessionID: String,
    command: Bossanova_V1_OrchestratorCommand,
    allowMissingDaemon: Bool = false
  ) async throws -> Headers {
    guard let keys = contentGate.deviceKeys else {
      throw BackendError.deviceNotVerified
    }
    var req = Bossanova_V1_ProxyGetSessionRequest()
    req.id = sessionID
    let daemonID: String
    do {
      daemonID = try call(await client.proxyGetSession(request: req, headers: [:])).session.daemonID
    } catch let error as BackendError where allowMissingDaemon && error.kind == .notFound {
      return [:]
    }
    guard !daemonID.isEmpty else {
      if allowMissingDaemon {
        return [:]
      }
      throw BackendError(.notFound, "Session has no target daemon")
    }
    return try viewerCommandHeaders(daemonID: daemonID, command: command, keys: keys)
  }

  private func viewerCommandHeaders(
    daemonID: String,
    command: Bossanova_V1_OrchestratorCommand,
    keys: DeviceKeys
  ) throws -> Headers {
    let value = try ViewerCommand.header(daemonID: daemonID, command: command, keys: keys)
    return [ViewerCommand.headerName: [value]]
  }

  public func renameSession(id: String, title: String) async throws {
    var req = Bossanova_V1_ProxyUpdateSessionRequest()
    req.id = id
    req.title = title
    let headers = try await viewerCommandHeaders(sessionID: id, command: ViewerCommand.updateSession(req))
    _ = try call(await client.proxyUpdateSession(request: req, headers: headers))
  }

  public func setOrchestrator(id: String, on: Bool) async throws {
    var req = Bossanova_V1_ProxyUpdateSessionRequest()
    req.id = id
    req.isOrchestrator = on
    let headers = try await viewerCommandHeaders(sessionID: id, command: ViewerCommand.updateSession(req))
    _ = try call(await client.proxyUpdateSession(request: req, headers: headers))
  }

  public func archiveSession(id: String) async throws {
    var req = Bossanova_V1_ProxyArchiveSessionRequest()
    req.id = id
    let headers = try await viewerCommandHeaders(
      sessionID: id, command: ViewerCommand.archiveSession(req), allowMissingDaemon: true)
    _ = try call(await client.proxyArchiveSession(request: req, headers: headers))
  }

  /// The web's Trash read (useSessionTrash): every session with the archived ones, kept to the
  /// caller's own machines, beside the organizations either read missed.
  public func trashedSessions() async throws -> TrashedSessions {
    var req = Bossanova_V1_ProxyListSessionsRequest()
    req.includeArchived = true
    async let listed = client.proxyListSessions(request: req, headers: [:])
    async let daemons = client.listDaemons(request: .init(), headers: [:])
    let (l, d) = try await (call(listed), call(daemons))
    let unread =
      l.failedOrganizations.map { OrganizationReadFailure(id: $0.organizationID, name: $0.organizationName, reason: $0.reason) }
      + d.failedOrganizations.map { OrganizationReadFailure(id: $0.organizationID, name: $0.organizationName, reason: $0.reason) }
    return TrashedSessions(
      sessions: SessionTrash.listed(l.sessions.map { Session($0) }, ownMachines: Set(d.daemons.map(\.daemonID))),
      unread: SessionTrash.onePerOrganization(unread))
  }

  /// bosso's restore answers once the session is back; it does not pass on a setup failure.
  public func restoreSession(id: String) async throws -> RestoredSession {
    var req = Bossanova_V1_ProxyResurrectSessionRequest()
    req.id = id
    return RestoredSession(session: Session(try call(await client.proxyResurrectSession(request: req, headers: [:])).session))
  }

  public func deleteSession(id: String) async throws {
    var req = Bossanova_V1_ProxyRemoveSessionRequest()
    req.id = id
    _ = try call(await client.proxyRemoveSession(request: req, headers: [:]))
  }

  /// Empties the trash on every ready machine of every organization; a machine that is offline
  /// keeps its archived sessions, so the caller reads the trash again rather than assume it empty.
  public func emptyTrash() async throws -> Int {
    Int(try call(await client.proxyEmptyTrash(request: .init(), headers: [:])).deletedCount)
  }

  /// The operator merge the web uses for a session waiting on review or merge; `approve` approves
  /// the PR first when the session was waiting on a review.
  public func merge(_ request: MergeRequest) async throws -> MergeOutcome {
    var req = Bossanova_V1_ProxyOperatorMergeSessionRequest()
    req.id = request.sessionID
    req.expectedHeadSha = request.expectedHeadSHA
    req.shouldApprove = request.shouldApprove
    req.waives = request.waives
    let headers = try await viewerCommandHeaders(
      sessionID: request.sessionID, command: ViewerCommand.operatorMergeSession(req))
    return MergeOutcome(pr: request.pr, try call(await client.proxyOperatorMergeSession(request: req, headers: headers)))
  }

  public func pauseSession(id: String) async throws {
    var req = Bossanova_V1_ProxyPauseSessionRequest()
    req.id = id
    let headers = try await viewerCommandHeaders(sessionID: id, command: ViewerCommand.pauseSession(req))
    _ = try call(await client.proxyPauseSession(request: req, headers: headers))
  }

  public func resumeSession(id: String) async throws {
    var req = Bossanova_V1_ProxyResumeSessionRequest()
    req.id = id
    let headers = try await viewerCommandHeaders(sessionID: id, command: ViewerCommand.resumeSession(req))
    _ = try call(await client.proxyResumeSession(request: req, headers: headers))
  }

  public func resumeSessionRun(id: String) async throws {
    var req = Bossanova_V1_ProxyResumeSessionRunRequest()
    req.id = id
    let headers = try await viewerCommandHeaders(sessionID: id, command: ViewerCommand.resumeSessionRun(req))
    _ = try call(await client.proxyResumeSessionRun(request: req, headers: headers))
  }

  public func snoozeSession(id: String) async throws {
    var req = Bossanova_V1_SnoozeSessionRequest()
    req.sessionID = id
    _ = try call(await client.snoozeSession(request: req, headers: [:]))
  }

  public func unsnoozeSession(id: String) async throws {
    var req = Bossanova_V1_UnsnoozeSessionRequest()
    req.sessionID = id
    _ = try call(await client.unsnoozeSession(request: req, headers: [:]))
  }

  public func sendMessage(sessionID: String, chatID: String, text: String, uploadIDs: [String]) async throws -> SendOutcome {
    var req = Bossanova_V1_ProxySendChatMessageRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    req.message = text
    req.attachmentUploadIds = uploadIDs
    req.wakeIfAsleep = true
    req.submit = true
    return SendOutcome(try call(await client.proxySendChatMessage(request: req, headers: [:])))
  }

  private func attachTokenProvider(
    sessionID: String,
    chatID: String,
    scope: Bossanova_V1_AttachScope,
    viewerDeviceID: String
  ) -> @Sendable () async throws -> String {
    let client = self.client
    return {
      var req = Bossanova_V1_IssueAttachTokenRequest()
      req.sessionID = sessionID
      req.chatID = chatID
      req.scope = scope
      req.viewerDeviceID = viewerDeviceID
      return try CloudBackend.result(await client.issueAttachToken(request: req, headers: [:])).token
    }
  }

  private static func makeSeal(
    custody: any SealedAttachCustody,
    daemonID: String,
    chatID: String
  ) -> @Sendable (_ nonce: String) async throws -> SealedAttach {
    let viewerDeviceID = custody.viewerDeviceID
    return { nonce in
      let viewerKey = try custody.viewerKey()
      let daemonIdentity = try await custody.daemonIdentity(daemonID: daemonID)
      return SealedAttach(
        daemonID: daemonID,
        chatID: chatID,
        viewerDeviceID: viewerDeviceID,
        viewerKey: viewerKey,
        daemonIdentity: daemonIdentity,
        nonce: nonce
      )
    }
  }

  /// A sealed upload-only attach to the chat, authorised by a token minted for each connection.
  public func uploadChannel(sessionID: String, chatID: String, daemonID: String) -> (any ChatUploadChannel)? {
    guard let custody = activeSealedAttachCustody else { return nil }
    return AttachUploadChannel(
      orchestrator: orchestrator,
      token: attachTokenProvider(
        sessionID: sessionID,
        chatID: chatID,
        scope: .upload,
        viewerDeviceID: custody.viewerDeviceID
      ),
      seal: Self.makeSeal(custody: custody, daemonID: daemonID, chatID: chatID)
    )
  }

  public func trashedChats(sessionID: String) async throws -> [Chat] {
    var req = Bossanova_V1_ProxyListTrashedChatsRequest()
    req.sessionID = sessionID
    return try call(await client.proxyListTrashedChats(request: req, headers: [:])).chats.map { Chat($0) }
  }

  public func restoreChat(sessionID: String, chatID: String) async throws {
    var req = Bossanova_V1_ProxyRestoreChatRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    _ = try call(await client.proxyRestoreChat(request: req, headers: [:]))
  }

  /// A sealed editor attach to the chat's terminal; the machine itself makes it read-only unless
  /// its cloud control is full.
  public func terminalChannel(sessionID: String, chatID: String, daemonID: String) -> (any ChatTerminalChannel)? {
    guard let custody = activeSealedAttachCustody else { return nil }
    return AttachTerminalChannel(
      orchestrator: orchestrator,
      token: attachTokenProvider(
        sessionID: sessionID,
        chatID: chatID,
        scope: .editor,
        viewerDeviceID: custody.viewerDeviceID
      ),
      seal: Self.makeSeal(custody: custody, daemonID: daemonID, chatID: chatID)
    )
  }

  public func answerQuestion(sessionID: String, chatID: String, questionID: String, answer: QuestionAnswer) async throws {
    var req = Bossanova_V1_ProxyAnswerChatQuestionRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    req.questionID = questionID
    answer.apply(to: &req)
    if try !call(await client.proxyAnswerChatQuestion(request: req, headers: [:])).isAnswered {
      throw BackendError.questionStillShown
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
    var req = Bossanova_V1_ProxyRecordChatRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    req.title = title
    req.resume = resume
    if !agent.agent.isEmpty { req.agentName = agent.agent }
    if !agent.model.isEmpty { req.model = agent.model }
    if !agent.effort.isEmpty { req.effort = agent.effort }
    let chat = try call(await client.proxyRecordChat(request: req, headers: [:])).chat
    return chat.agentSessionID.isEmpty ? chatID : chat.agentSessionID
  }

  public func stopChat(sessionID: String, chatID: String) async throws {
    var req = Bossanova_V1_ProxyStopChatRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    _ = try call(await client.proxyStopChat(request: req, headers: [:]))
  }

  public func renameChat(sessionID: String, chatID: String, title: String) async throws {
    var req = Bossanova_V1_ProxyUpdateChatTitleRequest()
    req.agentSessionID = chatID
    req.title = title
    _ = try call(await client.proxyUpdateChatTitle(request: req, headers: [:]))
  }

  public func deleteChat(sessionID: String, chatID: String) async throws {
    var req = Bossanova_V1_ProxyDeleteChatRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    _ = try call(await client.proxyDeleteChat(request: req, headers: [:]))
  }

  public func startSession(_ request: NewSession) -> AsyncThrowingStream<SessionStartEvent, Error> {
    let client = self.client
    let sealer = self.sealer
    return AsyncThrowingStream { continuation in
      let task = Task {
        var req = Bossanova_V1_ProxyCreateSessionRequest()
        req.daemonID = request.machineID
        req.repoID = request.repository.machineRepoIDs[request.machineID] ?? ""
        req.title = request.title
        req.plan = request.firstMessage
        req.baseBranch = request.baseBranch
        req.isQuickChat = request.kind == .quickChat
        if !request.agent.agent.isEmpty { req.agentName = request.agent.agent }
        if !request.agent.model.isEmpty { req.model = request.agent.model }
        if !request.agent.effort.isEmpty { req.effort = request.agent.effort }
        if let pr = request.pullRequest { req.prNumber = Int32(pr) }
        if let issue = request.issue {
          req.trackerIssue = issue.proto
          req.trackerID = issue.id
          req.trackerURL = issue.url
        }
        req.organizationID = request.repository.organizationID
        // The stream hook cannot refuse an input, so the root is sealed before the stream opens.
        if let sealer {
          if req.organizationID.isEmpty { req.organizationID = await personalOrganizationID() }
          do {
            req = try await sealer.seal(req)
          } catch {
            continuation.finish(throwing: Self.backendError(error))
            return
          }
        }
        let stream = client.proxyCreateSession(headers: [:])
        do { try stream.send(req) } catch {
          continuation.finish(throwing: error)
          return
        }
        for await result in stream.results() {
          switch result {
          case .headers: break
          case .message(let m):
            switch m.body {
            case .setupOutput(let line): continuation.yield(.output(line))
            case .created(let s): continuation.yield(.created(Session(s)))
            case .error(let e):
              continuation.finish(throwing: BackendError(.failed, e))
              return
            case .none: break
            }
          case .complete(let code, let error, _):
            if code != .ok {
              continuation.finish(throwing: (error as? ConnectError).map(Self.map) ?? BackendError(.failed, "Could not start the session"))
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
      var req = Bossanova_V1_ProxyStartSessionServeRequest()
      req.id = sessionID
      _ = try call(await client.proxyStartSessionServe(request: req, headers: [:]))
    } else {
      var req = Bossanova_V1_ProxyStopSessionServeRequest()
      req.id = sessionID
      _ = try call(await client.proxyStopSessionServe(request: req, headers: [:]))
    }
  }

  public func favorites() async throws -> [String] {
    try call(await client.listFavorites(request: .init(), headers: [:])).favorites
      .sorted { $0.position < $1.position }.map(\.target)
  }

  public func setFavorite(_ target: String) async throws {
    var req = Bossanova_V1_SetFavoriteRequest()
    req.target = target
    _ = try call(await client.setFavorite(request: req, headers: [:]))
  }

  public func removeFavorite(_ target: String) async throws {
    var req = Bossanova_V1_RemoveFavoriteRequest()
    req.target = target
    _ = try call(await client.removeFavorite(request: req, headers: [:]))
  }

  public func timeline(sessionID: String) async throws -> [TimelineStep] {
    var req = Bossanova_V1_ProxyGetSessionTimelineRequest()
    req.sessionID = sessionID
    return try call(await client.proxyGetSessionTimeline(request: req, headers: [:])).steps.enumerated()
      .map { TimelineStep(index: $0.offset, $0.element) }
  }

  public func labels(machineID: String) async throws -> [SessionLabel] {
    var req = Bossanova_V1_ProxyListSessionLabelsRequest()
    req.daemonID = machineID
    return try call(await client.proxyListSessionLabels(request: req, headers: [:])).labels
      .map { SessionLabel(id: $0.id, name: $0.name, color: $0.color) }
  }

  public func setLabels(sessionID: String, labelIDs: [String]) async throws {
    var req = Bossanova_V1_ProxySetSessionLabelsRequest()
    req.sessionID = sessionID
    req.labelIds = labelIDs
    let headers = try await viewerCommandHeaders(
      sessionID: sessionID, command: ViewerCommand.setSessionLabels(req))
    _ = try call(await client.proxySetSessionLabels(request: req, headers: headers))
  }

  public func createLabel(machineID: String, name: String, color: String) async throws -> SessionLabel {
    guard let keys = contentGate.deviceKeys else {
      throw BackendError.deviceNotVerified
    }
    guard !machineID.isEmpty else {
      throw BackendError(.notFound, "Machine ID is required to create a label")
    }
    var req = Bossanova_V1_ProxyCreateSessionLabelRequest()
    req.daemonID = machineID
    req.name = name
    req.color = color
    let headers = try viewerCommandHeaders(
      daemonID: machineID, command: ViewerCommand.createSessionLabel(req), keys: keys)
    let l = try call(await client.proxyCreateSessionLabel(request: req, headers: headers)).label
    return SessionLabel(id: l.id, name: l.name, color: l.color)
  }

  public func sendBack(_ session: Session, note: String) async throws {
    var req = Bossanova_V1_ProxySendBackToRepairRequest()
    req.id = session.id
    req.expectedHeadSha = session.prHeadSHA
    req.expectedProofDigest = session.prProofDigest
    req.note = note
    let r = try call(await client.proxySendBackToRepair(request: req, headers: [:]))
    if !r.isSentBack { throw BackendError(.failed, r.reason.isEmpty ? "The session was not sent back" : r.reason) }
  }

  /// The review page as the web frames it: a page the session names in its own bucket opens as it
  /// is; the session's own hosted review address opens through a view link minted for this
  /// viewer, carrying the page key from the session's address. An address without that key
  /// throws ProofKeyMissing, since the page would open only to say its key is missing.
  public func proofViewURL(_ session: Session) async throws -> URL? {
    guard let href = ProofLink.href(session) else { return nil }
    guard ProofLink.isHostedReview(href, of: session), let req = Self.mintRequest(session) else { return httpsURL(href) }
    if ProofLink.isMissingKey(session) { throw ProofKeyMissing() }
    do {
      let r = try call(await client.mintProofViewLink(request: req, headers: [:]))
      return httpsURL(r.viewURL).map { ProofLink.with(fragment: ProofLink.keyFragment(href), $0) }
    } catch let e as BackendError where e.kind == .notFound {
      return nil
    }
  }

  /// The view link for the session's own proof: its head, so the link opens the upload whose key
  /// the session's address carries, not a newer one the session has yet to hear of.
  static func mintRequest(_ s: Session) -> Bossanova_V1_MintProofViewLinkRequest? {
    guard let pr = s.prNumber else { return nil }
    var req = Bossanova_V1_MintProofViewLinkRequest()
    req.repoOriginURL = s.repoOriginURL
    req.prNumber = Int32(pr)
    req.headSha = s.prProofHeadSHA
    return req
  }

  /// Setup checks and registering folders happen on each machine, not through the cloud.
  public func setupFindings() async throws -> [SetupFinding] { [] }
  public func checkRepository(path: String) async throws -> RepoCheck { throw BackendError.unsupported("Adding a folder from the cloud") }
  public func registerRepository(path: String, name: String) async throws -> Repository {
    throw BackendError.unsupported("Adding a folder from the cloud")
  }
  public func cloneRepository(_ repository: Repository, to path: String) async throws -> Repository {
    throw BackendError.unsupported("Cloning a repository from the cloud")
  }

  public func savedViews() async throws -> [SavedView] {
    try call(await client.listSavedViews(request: .init(), headers: [:])).views
      .sorted { $0.position < $1.position }
      .map(Self.savedView)
  }

  static func savedView(_ v: Bossanova_V1_SavedView) -> SavedView {
    var f = FacetFilter()
    for c in v.filter.clauses {
      guard let facet = SessionFacet(wireName: c.facet), !c.values.isEmpty else { continue }
      f.selection[facet] = Set(c.values)
      if c.isNegated { f.negated.insert(facet) }
    }
    return SavedView(id: v.id, name: v.name, description: v.description_p, filter: f)
  }

  static func wire(_ f: FacetFilter) -> Bossanova_V1_ViewFilter {
    var w = Bossanova_V1_ViewFilter()
    w.clauses = SessionFacet.allCases.compactMap { facet in
      guard let values = f.selection[facet], !values.isEmpty else { return nil }
      var c = Bossanova_V1_ViewFilterClause()
      c.facet = facet.wireName
      c.isNegated = f.negated.contains(facet)
      c.values = values.sorted()
      return c
    }
    return w
  }

  public func createSavedView(name: String, description: String, filter: FacetFilter) async throws -> SavedView {
    var req = Bossanova_V1_CreateSavedViewRequest()
    req.name = name
    req.description_p = description
    req.filter = Self.wire(filter)
    return Self.savedView(try call(await client.createSavedView(request: req, headers: [:])).view)
  }

  public func updateSavedViewFilter(id: String, filter: FacetFilter) async throws -> SavedView {
    var req = Bossanova_V1_UpdateSavedViewRequest()
    req.id = id
    req.filter = Self.wire(filter)
    return Self.savedView(try call(await client.updateSavedView(request: req, headers: [:])).view)
  }

  public func deleteSavedView(id: String) async throws {
    var req = Bossanova_V1_DeleteSavedViewRequest()
    req.id = id
    _ = try call(await client.deleteSavedView(request: req, headers: [:]))
  }

  public func pullRequests(_ repo: Repository, machineID: String) async throws -> [PullRequestOption] {
    var req = Bossanova_V1_ProxyListRepoPRsRequest()
    req.daemonID = machineID
    req.repoID = repo.machineRepoIDs[machineID] ?? ""
    return try call(await client.proxyListRepoPrs(request: req, headers: [:])).pullRequests.map(PullRequestOption.init)
  }

  public func issues(_ repo: Repository, machineID: String, query: String) async throws -> [IssueOption] {
    var req = Bossanova_V1_ProxyListTrackerIssuesRequest()
    req.daemonID = machineID
    req.repoID = repo.machineRepoIDs[machineID] ?? ""
    req.query = query
    return try call(await client.proxyListTrackerIssues(request: req, headers: [:])).issues.map(IssueOption.init)
  }
}
