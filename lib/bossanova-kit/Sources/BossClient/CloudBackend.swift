import BossCore
import BossCrypto
import BossProto
import Connect
import Foundation
import SwiftProtobuf
import Synchronization

/// The signed-in backend: bosso's OrchestratorService, with the same RPCs, headers and cadences
/// as the web app (services/web/src/shared/lib/api/api.ts).
public struct CloudBackend: BossBackend {
  /// The orchestrator API version this client was built against, as the web sends it
  /// (services/web/src/shared/lib/api/api.ts). lib/bossalib/apiversion/macversion_test.go keeps it
  /// at or past every version at which bosso serves sealed bodies instead of stripping them.
  public static let apiVersion = "2026-11-12"

  let client: Bossanova_V1_OrchestratorServiceClient
  let transport: RenewableHTTPClient?
  let orchestrator: URL
  public let contentGate: CloudContentGate
  let sealedAttachCustody: (any SealedAttachCustody)?
  let sealer: SealedBodySealer?
  let attachmentOwner: AttachmentOwner
  let auth: CloudAuth
  var presence = MachinePresence()
  private(set) var heldSessions = HeldSessions()
  private(set) var sharedChats = SharedChats()
  private(set) var awaitedNames = AwaitedNames()
  /// When a read was answered; a test sets it.
  var now: @Sendable () -> Date = { Date() }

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
      httpClient: RenewableHTTPClient { URLSessionHTTPClient() }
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

  /// Headers for a call only an owner may make. bosso takes it only with a token for the
  /// organization the call names, so an owner of several is signed in to that one for the call.
  func owner(of organizationID: String) async throws -> Headers {
    var req = Bossanova_V1_PrepareOrganizationSwitchRequest()
    req.organizationID = organizationID
    let r = try call(await client.prepareOrganizationSwitch(request: req, headers: [:]))
    guard !r.workosOrgID.isEmpty else {
      throw BackendError(.failed, r.reason.isEmpty ? "This organization could not be opened for changes. Try again." : r.reason)
    }
    return ["Authorization": ["Bearer \(try await auth.accessToken(organization: r.workosOrgID))"]]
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
    self.auth = auth
    transport = httpClient as? RenewableHTTPClient
    self.contentGate = contentGate
    self.sealedAttachCustody = sealedAttachCustody
    self.sealer = sealer
    attachmentOwner = AttachmentOwner()
    var interceptors: [InterceptorFactory] = [CloudContentGate.Interceptor.factory(contentGate)]
    if let sealer {
      interceptors.append(SealedBodyInterceptor.factory(sealer))
    }
    interceptors.append(
      HeaderInterceptor.factory {
        var headers = ["Authorization": "Bearer \(try await auth.accessToken())", "Bossanova-Version": CloudBackend.apiVersion]
        headers["Bossanova-Client"] = CloudBackend.countedKind
        return headers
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

  public var capabilities: BackendCapabilities {
    var caps = BackendCapabilities.all.subtracting(.localRepositories)
    if !contentGate.admits(procedure: "ProxySendChatMessage") {
      caps.remove(.machineContent)
    }
    if !contentGate.admits(procedure: "MintProofViewLink") {
      caps.remove(.proofLinks)
    }
    if activeSealedAttachCustody == nil {
      caps.remove(.chatUploads)
    }
    if !contentGate.admitsSessionActions {
      caps.remove(.sessionActions)
    }
    return caps
  }

  /// The API's requests move to new connections, and so do the token refresh and the terminal,
  /// which use the shared session. What is already in flight is left to finish.
  public func renewConnections() {
    // After a wake or a lost connection the registered machines may be old news.
    presence.forgetRegistered()
    transport?.renew()
    URLSession.shared.flush {}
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
        let noNetwork: [URLError.Code] = [.notConnectedToInternet, .dataNotAllowed, .cannotFindHost, .dnsLookupFailed]
        let neverLeft = (exception as? URLError).map { noNetwork.contains($0.code) } ?? (exception as? BackendError)?.neverLeft
        return BackendError(
          .offline, message.isEmpty ? "Bossanova Cloud is unreachable" : message, neverLeft: neverLeft ?? false)
      }
      if EnrolledDeviceCustody.isURLError(exception) {
        return BackendError(.indefinite, message)
      }
    }
    switch e.code {
    case .notFound: return BackendError(.notFound, message)
    case .unauthenticated: return BackendError(.unauthenticated, message)
    case .permissionDenied:
      return isDeviceNotApproved(e) ? .deviceNotApproved : BackendError(.forbidden, message)
    case .resourceExhausted where isPlaceNeeded(e): return .deviceNeedsPlace
    case .unavailable, .deadlineExceeded:
      return BackendError(.offline, message.isEmpty ? "Bossanova Cloud is unreachable" : message)
    default: return .other(e.code, message)
    }
  }

  /// What the Free plan counts this app as. The Mac app is not a phone or browser, so it says nothing.
  #if os(iOS)
  static let countedKind: String? = "iphone"
  #else
  static let countedKind: String? = nil
  #endif

  static func isPlaceNeeded(_ e: ConnectError) -> Bool {
    let details: [Bossanova_V1_ClientLimitExceeded] = e.unpackedDetails()
    return !details.isEmpty
  }

  /// Whether bosso refused this Mac as an unapproved device: a `google.rpc.ErrorInfo` detail with
  /// reason (field 1) `DEVICE_NOT_APPROVED` in domain (field 2) `bossanova.dev`. There are no Swift
  /// bindings for ErrorInfo, so its two strings are read off the wire.
  static func isDeviceNotApproved(_ e: ConnectError) -> Bool {
    e.details.contains { detail in
      guard detail.type == "google.rpc.ErrorInfo", let payload = detail.payload,
        let fields = try? ProtoWireReader.decodeFields(payload)
      else { return false }
      func string(_ number: UInt32) -> String? {
        guard case .lengthDelimited(let bytes)? = fields.last(where: { $0.number == number })?.value else { return nil }
        return String(data: bytes, encoding: .utf8)
      }
      return string(1) == "DEVICE_NOT_APPROVED" && string(2) == "bossanova.dev"
    }
  }

  public func sessions() async throws -> SessionList {
    let r = try call(await client.proxyListSessions(request: .init(), headers: [:]))
    presence.heard(sessions: r.sessions.map(\.daemonID), at: now())
    return SessionList(
      sessions: r.sessions.map { Self.session($0, awaitedNames) },
      failedOrganizations: r.failedOrganizations.map(\.organizationID))
  }

  public func session(id: String) async throws -> Session {
    var req = Bossanova_V1_ProxyGetSessionRequest()
    req.id = id
    return Self.session(try call(await client.proxyGetSession(request: req, headers: [:])).session, awaitedNames)
  }

  private static func session(_ row: Bossanova_V1_Session, _ names: AwaitedNames) -> Session {
    var session = Session(row)
    session.isNameLoading = names.isOnItsWay(row.hasSealedBody)
    return session
  }

  /// `ProxyStreamSessions`: the rows that changed since the ones held, then each change.
  public func sessionChanges() -> AsyncThrowingStream<SessionList, Error>? {
    var req = Bossanova_V1_ProxyStreamSessionsRequest()
    req.list = .init()
    req.known = heldSessions.known.map { row in
      var known = Bossanova_V1_SessionRevision()
      (known.sessionID, known.revision) = (row.id, row.revision)
      return known
    }
    let (held, names, presence, now) = (heldSessions, awaitedNames, presence, now)
    return Self.values(
      of: { [client] in client.proxyStreamSessions(headers: [:]) }, asking: req, from: (), rereadsWhile: { held.isAnyNameLoading }
    ) { change, _ in
      // The stream opened again names no locked row, so each is read again with the keys there are now.
      if change.isKeepalive, held.isAnyLocked { return .end }
      let rows = zip(change.sessions, change.revisions).map { row, revision in
        HeldSessions.Row(session: Self.session(row, names), daemonID: row.daemonID, revision: revision, isLocked: row.hasSealedBody)
      }
      let (list, daemonIDs) = held.apply(
        rows, order: change.hasSessionIds_p ? change.sessionIds : nil,
        failedOrganizations: change.isKeepalive ? nil : change.failedOrganizations.map(\.organizationID))
      if !held.isAnyLocked { names.allArrived() }
      presence.heard(sessions: daemonIDs, at: now())
      return .value(list)
    }
  }

  /// `ProxyStreamChats`: a snapshot, then chat, status and offline deltas folded into the list.
  public func chats(sessionID: String) -> AsyncThrowingStream<ChatList, Error> {
    var req = Bossanova_V1_ProxyStreamChatsRequest()
    req.sessionID = sessionID
    let names = awaitedNames
    let isNameLoading = Mutex(false)
    return Self.values(
      of: { [client] in client.proxyStreamChats(headers: [:]) }, asking: req, from: ChatList(),
      rereadsWhile: { isNameLoading.withLock { $0 } }
    ) { event, list in
      list = Self.apply(event, to: list, names)
      isNameLoading.withLock { $0 = list.chats.contains(where: \.isNameLoading) }
      // An offline machine's snapshot names no machine and holds nothing; the offline marker
      // right behind it is what says so. Shown alone it would read as no chats yet.
      if case .snapshot(let s)? = event.event, s.daemonID.isEmpty, s.chats.isEmpty { return .nothing }
      return .value(list)
    }
  }

  private enum Streamed<Value> {
    case value(Value), nothing, end
  }

  /// What `read` makes of each message the stream answers `request` with, beginning from `state`.
  private static func values<Request: SwiftProtobuf.Message, Response: SwiftProtobuf.Message, State: Sendable, Value: Sendable>(
    of open: @escaping @Sendable () -> any ServerOnlyAsyncStreamInterface<Request, Response>, asking request: Request, from state: State,
    rereadsWhile isNameLoading: @escaping @Sendable () -> Bool,
    _ read: @escaping @Sendable (Response, inout State) -> Streamed<Value>
  ) -> AsyncThrowingStream<Value, Error> {
    AsyncThrowingStream { continuation in
      let stream = open()
      let task = Task {
        do { try stream.send(request) } catch {
          continuation.finish(throwing: error)
          return
        }
        var state = state
        for await result in stream.results() {
          switch result {
          case .headers: break
          case .message(let message):
            switch read(message, &state) {
            case .value(let value): continuation.yield(value)
            case .nothing: break
            case .end:
              continuation.finish()
              return
            }
          case .complete(let code, let error, _):
            if code == .ok {
              continuation.finish()
            } else if code == .unimplemented {
              continuation.finish(throwing: BackendError.unsupported("This live view"))
            } else {
              continuation.finish(throwing: (error as? ConnectError).map(Self.map) ?? BackendError(.offline, "The live view closed"))
            }
            return
          }
        }
        continuation.finish()
      }
      // A stream opened again is sent the names it lacks once more, with the keys there are by then.
      let rereading = Task {
        repeat { try await Task.sleep(for: AwaitedNames.retry) } while !isNameLoading()
        continuation.finish()
      }
      // Ending the read must end the HTTP stream too: a cancelled reader only closes the request
      // side, which leaves bosso streaming to nobody.
      continuation.onTermination = { _ in
        task.cancel()
        rereading.cancel()
        stream.cancel()
      }
    }
  }

  private static func chat(_ row: Bossanova_V1_AgentChatMetadata, _ names: AwaitedNames) -> Chat {
    var chat = Chat(row)
    chat.isNameLoading = names.isOnItsWay(row.hasSealedBody)
    return chat
  }

  static func apply(_ e: Bossanova_V1_ProxyChatListEvent, to list: ChatList, _ names: AwaitedNames = AwaitedNames()) -> ChatList {
    var list = list
    switch e.event {
    case .snapshot(let s):
      let statuses = Dictionary(s.statuses.map { ($0.agentSessionID, $0) }, uniquingKeysWith: { a, _ in a })
      list.chats = s.chats.map { m in
        var c = Self.chat(m, names)
        if let st = statuses[c.id] { c.apply(st) }
        return c
      }
      list.isDaemonOffline = false
    case .chatDelta(let d):
      list.hasStreamedChange = true
      let c = Self.chat(d.chat, names)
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
      list.hasStreamedChange = true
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
    try await transcript(sessionID: sessionID, chatID: chatID, limit: Transcript.readLimit)
  }

  public func transcript(sessionID: String, chatID: String, limit: Int) async throws -> Transcript {
    try await transcript(sessionID: sessionID, chatID: chatID, limit: limit, after: nil).transcript
  }

  public func transcript(sessionID: String, chatID: String, after last: TranscriptPage?) async throws -> TranscriptPage {
    try await sharedChats.read(chatID, after: last) {
      try await transcript(sessionID: sessionID, chatID: chatID, limit: Transcript.readLimit, after: $0, isFolded: $1)
    }
  }

  public func agentTurns(sessionID: String, chatID: String, id: String) async throws -> Transcript {
    try await transcript(sessionID: sessionID, chatID: chatID, limit: Transcript.readLimit, after: nil, agentTurnsID: id).transcript
  }

  private func transcript(
    sessionID: String, chatID: String, limit: Int, after last: TranscriptPage?, isFolded: Bool = false, agentTurnsID: String = ""
  ) async throws -> TranscriptPage {
    var req = Bossanova_V1_ProxyGetChatTranscriptRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    req.maxMessages = Int32(limit)
    req.shouldIncludeActivity = true
    req.shouldFoldAgentTurns = isFolded
    req.agentTurnsID = agentTurnsID
    // Both are signed, and a server that does not know them refuses the signature, so they go only
    // to one that has named an answer.
    if let last, !last.revision.isEmpty {
      req.knownRevision = last.revision
      req.maxWaitMs = TranscriptPage.holdMilliseconds
    }
    let headers = try await signed(ViewerCommand.getChatTranscript(req), for: .session(sessionID))
    let r = try call(await client.proxyGetChatTranscript(request: req, headers: headers))
    return TranscriptPage(r, after: last)
  }

  public func machines() async throws -> [Machine] {
    let r = try call(await client.listDaemons(request: .init(), headers: [:]))
    let listed = Set(r.daemons.map(\.daemonID))
    let connecting = Set(r.daemons.filter { !$0.online }.map(\.daemonID))
    presence.heard(
      machines: r.failedOrganizations.isEmpty
        ? .answered(.init(ids: listed, connecting: connecting, at: now())) : .unreadable)
    return r.daemons.map(Machine.init)
  }

  public func machinePresence(isListFailing: Bool) async -> OfflineMachines {
    await presence.tell(isListFailing: isListFailing) {
      let status = try call(await client.getCloudAccessStatus(request: .init(), headers: [:])).status
      return status.daemons.filter { !$0.isParked }.map(Machine.init(offline:))
    }
  }

  public func offlineMachines() async throws -> [Machine] {
    async let access = client.getCloudAccessStatus(request: .init(), headers: [:])
    async let daemons = client.listDaemons(request: .init(), headers: [:])
    let (status, connected) = try await (call(access).status, call(daemons).daemons)
    let ids = Set(connected.map(\.daemonID))
    return status.daemons.filter { !ids.contains($0.daemonID) }.map(Machine.init(offline:))
  }

  public func removeMachine(id: String) async throws {
    var req = Bossanova_V1_RemoveDaemonRequest()
    req.daemonID = id
    _ = try call(await client.removeDaemon(request: req, headers: [:]))
    presence.forgetRegistered()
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

  /// The machine bosso relays a command to, which its viewer signature must name
  /// (`AttachViewerSignature` in `services/bosso/internal/daemonproxy/command_results.go`).
  enum CommandTarget {
    /// The session's machine, read from `ProxyGetSession` as the web's `sessionTarget` does.
    case session(String)
    /// The machine the request names.
    case machine(String)
    /// Every machine of the caller: bosso fans the command out and each machine takes the
    /// signature naming it, as the web's `fleetOptions` sends them.
    case everyMachine
  }

  private struct ResolvedTarget {
    var daemonIDs: [String]
    /// The session's organization when the target is a session, so sealing needs no second read.
    var organizationID = ""
  }

  /// `allowMissingSession` lets a command for a session bosso no longer knows leave unsigned.
  private func resolve(_ target: CommandTarget, allowMissingSession: Bool) async throws -> ResolvedTarget {
    switch target {
    case .machine(let daemonID):
      guard !daemonID.isEmpty else { throw BackendError(.notFound, "Computer ID is required to sign this command") }
      return ResolvedTarget(daemonIDs: [daemonID])
    case .everyMachine:
      let daemons = try call(await client.listDaemons(request: .init(), headers: [:])).daemons
      return ResolvedTarget(daemonIDs: daemons.map(\.daemonID).filter { !$0.isEmpty })
    case .session(let sessionID):
      var req = Bossanova_V1_ProxyGetSessionRequest()
      req.id = sessionID
      let session: Bossanova_V1_Session
      do {
        session = try call(await client.proxyGetSession(request: req, headers: [:])).session
      } catch let error as BackendError where allowMissingSession && error.kind == .notFound {
        return ResolvedTarget(daemonIDs: [])
      }
      guard !session.daemonID.isEmpty else {
        if allowMissingSession { return ResolvedTarget(daemonIDs: []) }
        throw BackendError(.notFound, "Session has no target computer")
      }
      return ResolvedTarget(daemonIDs: [session.daemonID], organizationID: session.organizationID)
    }
  }

  /// The `Bossanova-Viewer-Command` header authorizing `command` for `target`, one signature per
  /// machine. A Mac without device keys sends unsigned; its gate decides what it may send at all.
  func signed(
    _ command: Bossanova_V1_OrchestratorCommand,
    for target: CommandTarget,
    allowMissingSession: Bool = false
  ) async throws -> Headers {
    guard let keys = contentGate.deviceKeys else { return [:] }
    let resolved = try await resolve(target, allowMissingSession: allowMissingSession)
    return try Self.viewerCommandHeaders(daemonIDs: resolved.daemonIDs, command: command, keys: keys)
  }

  /// Seals `request` when this Mac seals, then signs the arm bosso relays from the sealed request:
  /// the daemon checks the signature against the command it receives, sealed body included
  /// (`verifyViewerCommandArm` in `services/bossd/internal/streamseal/command.go`), as the web's
  /// `unary` in `signedControlApi.ts` seals before it signs. The sealed-body interceptor passes a
  /// request that already carries its sealed body through unchanged.
  func sealedAndSigned<M: SwiftProtobuf.Message>(
    _ request: M,
    for target: CommandTarget,
    arm: (M) -> Bossanova_V1_OrchestratorCommand
  ) async throws -> (request: M, headers: Headers) {
    guard sealer != nil || contentGate.deviceKeys != nil else { return (request, [:]) }
    let resolved = try await resolve(target, allowMissingSession: false)
    var request = request
    if var scoped = request as? any OrganizationSealedRequest, scoped.organizationID.isEmpty,
      !resolved.organizationID.isEmpty
    {
      scoped.organizationID = resolved.organizationID
      if let scoped = scoped as? M { request = scoped }
    }
    if let sealer {
      do {
        request = try await sealer.seal(request)
      } catch {
        throw Self.backendError(error)
      }
    }
    guard let keys = contentGate.deviceKeys else { return (request, [:]) }
    return (request, try Self.viewerCommandHeaders(daemonIDs: resolved.daemonIDs, command: arm(request), keys: keys))
  }

  /// Runs what a call needs before it leaves this device. A failure here proves the machine was
  /// asked for nothing, so it must not have a kind that leaves that open.
  private static func beforeLeaving<T>(_ prepare: () async throws -> T) async throws -> T {
    do {
      return try await prepare()
    } catch {
      guard var refusal = backendError(error) as? BackendError else {
        throw BackendError(.failed, error.localizedDescription)
      }
      if refusal.kind == .offline || refusal.kind == .indefinite { refusal.kind = .failed }
      throw refusal
    }
  }

  private static func viewerCommandHeaders(
    daemonIDs: [String],
    command: Bossanova_V1_OrchestratorCommand,
    keys: DeviceKeys
  ) throws -> Headers {
    let values = try daemonIDs.map { try ViewerCommand.header(daemonID: $0, command: command, keys: keys) }
    return values.isEmpty ? [:] : [ViewerCommand.headerName: [values.joined(separator: ",")]]
  }

  public func renameSession(id: String, title: String) async throws {
    var req = Bossanova_V1_ProxyUpdateSessionRequest()
    req.id = id
    req.title = title
    let headers = try await signed(ViewerCommand.updateSession(req), for: .session(id))
    _ = try call(await client.proxyUpdateSession(request: req, headers: headers))
  }

  public func setOrchestrator(id: String, on: Bool) async throws {
    var req = Bossanova_V1_ProxyUpdateSessionRequest()
    req.id = id
    req.isOrchestrator = on
    let headers = try await signed(ViewerCommand.updateSession(req), for: .session(id))
    _ = try call(await client.proxyUpdateSession(request: req, headers: headers))
  }

  public func archiveSession(id: String, discardFiles: Bool) async throws -> Bool {
    var req = Bossanova_V1_ProxyArchiveSessionRequest()
    req.id = id
    req.shouldDiscardFiles = discardFiles
    let headers = try await signed(ViewerCommand.archiveSession(req), for: .session(id), allowMissingSession: true)
    let response = await client.proxyArchiveSession(request: req, headers: headers)
    if case .failure(let e) = response.result, let refused = await archiveRefusal(e) { throw refused }
    return try !call(response).session.archivePending
  }

  /// The refusal with its sealed sentence opened where this Mac holds the key: the relay's own
  /// message carries no file name.
  private func archiveRefusal(_ e: ConnectError) async -> BackendError? {
    guard var refusal = BackendError.archiveRefusal(e) else { return nil }
    let sealed: [Bossanova_V1_SealedCommandError] = e.unpackedDetails()
    if let sealer, let first = sealed.first {
      let opened = await sealer.open(first)
      if !opened.error.isEmpty { refusal.message = opened.error }
    }
    return refusal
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
    let headers = try await signed(ViewerCommand.resurrectSession(req), for: .session(id))
    return RestoredSession(session: Session(try call(await client.proxyResurrectSession(request: req, headers: headers)).session))
  }

  public func deleteSession(id: String) async throws {
    var req = Bossanova_V1_ProxyRemoveSessionRequest()
    req.id = id
    let headers = try await signed(ViewerCommand.removeSession(req), for: .session(id))
    _ = try call(await client.proxyRemoveSession(request: req, headers: headers))
  }

  /// Empties the trash on every ready machine of every organization; a machine that is offline
  /// keeps its archived sessions, so the caller reads the trash again rather than assume it empty.
  public func emptyTrash() async throws -> Int {
    let req = Bossanova_V1_ProxyEmptyTrashRequest()
    let headers = try await signed(ViewerCommand.emptyTrash(req), for: .everyMachine)
    return Int(try call(await client.proxyEmptyTrash(request: req, headers: headers)).deletedCount)
  }

  /// The operator merge the web uses for a session waiting on review or merge; `approve` approves
  /// the PR first when the session was waiting on a review.
  public func merge(_ request: MergeRequest) async throws -> MergeOutcome {
    var req = Bossanova_V1_ProxyOperatorMergeSessionRequest()
    req.id = request.sessionID
    req.expectedHeadSha = request.expectedHeadSHA
    req.shouldApprove = request.shouldApprove
    req.waives = request.waives
    let headers = try await signed(ViewerCommand.operatorMergeSession(req), for: .session(request.sessionID))
    return MergeOutcome(pr: request.pr, try call(await client.proxyOperatorMergeSession(request: req, headers: headers)))
  }

  public func pauseSession(id: String) async throws {
    var req = Bossanova_V1_ProxyPauseSessionRequest()
    req.id = id
    let headers = try await signed(ViewerCommand.pauseSession(req), for: .session(id))
    _ = try call(await client.proxyPauseSession(request: req, headers: headers))
  }

  public func resumeSession(id: String) async throws {
    var req = Bossanova_V1_ProxyResumeSessionRequest()
    req.id = id
    let headers = try await signed(ViewerCommand.resumeSession(req), for: .session(id))
    _ = try call(await client.proxyResumeSession(request: req, headers: headers))
  }

  public func resumeSessionRun(id: String) async throws {
    var req = Bossanova_V1_ProxyResumeSessionRunRequest()
    req.id = id
    let headers = try await signed(ViewerCommand.resumeSessionRun(req), for: .session(id))
    _ = try call(await client.proxyResumeSessionRun(request: req, headers: headers))
  }

  public func markPullRequestReady(sessionID: String) async throws {
    var req = Bossanova_V1_ProxyMarkDraftReadyRequest()
    req.id = sessionID
    let headers = try await signed(ViewerCommand.markDraftReady(req), for: .session(sessionID))
    _ = try call(await client.proxyMarkDraftReady(request: req, headers: headers))
  }

  public func snoozeSession(id: String, term: SnoozeTerm) async throws -> SnoozeTerm {
    var req = Bossanova_V1_SnoozeSessionRequest()
    req.sessionID = id
    if let at = term.expiresAt { req.expiresAt = .init(date: at) }
    req.isUntilPush = term.isUntilPush
    return SnoozeTerm(try call(await client.snoozeSession(request: req, headers: [:])).snooze)
  }

  public func unsnoozeSession(id: String) async throws {
    var req = Bossanova_V1_UnsnoozeSessionRequest()
    req.sessionID = id
    _ = try call(await client.unsnoozeSession(request: req, headers: [:]))
  }

  /// The message the web's reply box sends; one naming attachments also names their uploader, so
  /// the signed arm matches the one bosso relays (`attachmentUploader` in
  /// `services/bosso/api/orchestrator/chats/proxy.go`).
  public func sendMessage(
    sessionID: String, chatID: String, text: String, uploadIDs: [String], shouldHoldIfBlocked: Bool
  ) async throws -> SendOutcome {
    var req = Bossanova_V1_ProxySendChatMessageRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    req.message = text
    req.attachmentUploadIds = uploadIDs
    req.wakeIfAsleep = true
    req.submit = true
    req.shouldHoldIfBlocked = shouldHoldIfBlocked
    if !uploadIDs.isEmpty {
      if let owner = attachmentOwner.userID {
        req.actingUserID = owner
      } else if contentGate.deviceKeys != nil {
        throw BackendError(.failed, Self.attachmentOwnerUnknownMessage)
      }
    }
    let (sealed, headers) = try await Self.beforeLeaving {
      try await sealedAndSigned(req, for: .session(sessionID), arm: ViewerCommand.sendChatMessage)
    }
    return SendOutcome(try call(await client.proxySendChatMessage(request: sealed, headers: headers)))
  }

  public func withdrawHeldReply(sessionID: String, chatID: String, replyID: String) async throws -> HeldReply? {
    var req = Bossanova_V1_ProxyWithdrawHeldReplyRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    req.heldReplyID = replyID
    let headers = try await Self.beforeLeaving {
      try await signed(ViewerCommand.withdrawHeldReply(req), for: .session(sessionID))
    }
    let r = try call(await client.proxyWithdrawHeldReply(request: req, headers: headers))
    return r.isWithdrawn ? HeldReply(r.reply) : nil
  }

  public func readChatFile(sessionID: String, chatID: String, name: String, offset: Int) async throws -> ChatFilePart {
    var req = Bossanova_V1_ProxyReadChatFileRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    req.fileName = name
    req.offset = Int64(offset)
    let headers = try await signed(ViewerCommand.readChatFile(req), for: .session(sessionID))
    let response = await client.proxyReadChatFile(request: req, headers: headers)
    // From before the call, the computer or the cloud says it does not have it.
    if response.error?.code == .unimplemented { throw BackendError.unsupported("Opening a file from another device") }
    let part = try call(response).part
    // A part this device has no key for comes out empty.
    guard !part.hasSealedBody || !part.data.isEmpty || part.totalBytes <= req.offset else { throw BackendError(.failed, "\(ThisDevice.subject) could not decrypt the file.") }
    return ChatFilePart(data: part.data, total: Int(part.totalBytes))
  }

  /// The web's `AttachmentOwnerUnknown` (`services/web/src/features/terminal-encryption/lib/signedCall.ts`).
  static let attachmentOwnerUnknownMessage = "Re-attach the files to send them to this computer."

  func attachTokenProvider(
    sessionID: String,
    chatID: String,
    scope: Bossanova_V1_AttachScope,
    viewerDeviceID: String
  ) -> @Sendable () async throws -> String {
    let client = self.client
    let owner = attachmentOwner
    return {
      var req = Bossanova_V1_IssueAttachTokenRequest()
      req.sessionID = sessionID
      req.chatID = chatID
      req.scope = scope
      req.viewerDeviceID = viewerDeviceID
      let response = try CloudBackend.result(await client.issueAttachToken(request: req, headers: [:]))
      owner.record(response.actingUserID)
      return response.token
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
    let headers = try await signed(ViewerCommand.restoreChat(req), for: .session(sessionID))
    _ = try call(await client.proxyRestoreChat(request: req, headers: headers))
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
    let (sealed, headers) = try await sealedAndSigned(req, for: .session(sessionID), arm: ViewerCommand.answerChatQuestion)
    if try !call(await client.proxyAnswerChatQuestion(request: sealed, headers: headers)).isAnswered {
      throw BackendError.questionStillShown
    }
  }

  public func closeTask(_ task: HumanTask, sessionID: String, answer: String?) async throws -> Bool {
    try await BackendError.unlessTaskClosed {
      guard let answer else {
        var req = Bossanova_V1_ProxyCancelHumanTaskRequest()
        (req.sessionID, req.agentSessionID, req.humanTaskID) = (sessionID, task.chatID, task.id)
        let headers = try await signed(ViewerCommand.cancelHumanTask(req), for: .session(sessionID))
        _ = try call(await client.proxyCancelHumanTask(request: req, headers: headers))
        return
      }
      var req = Bossanova_V1_ProxyAnswerHumanTaskRequest()
      (req.sessionID, req.agentSessionID, req.humanTaskID, req.answer) = (sessionID, task.chatID, task.id, answer)
      let (sealed, headers) = try await sealedAndSigned(req, for: .session(sessionID), arm: ViewerCommand.answerHumanTask)
      _ = try call(await client.proxyAnswerHumanTask(request: sealed, headers: headers))
    }
  }

  public func assignTask(_ task: HumanTask, sessionID: String, to member: OrganizationMember) async throws {
    var req = Bossanova_V1_ProxyAssignHumanTaskRequest()
    (req.sessionID, req.agentSessionID, req.humanTaskID, req.assignee) = (sessionID, task.chatID, task.id, member.userID)
    let headers = try await signed(ViewerCommand.assignHumanTask(req), for: .session(sessionID))
    _ = try call(await client.proxyAssignHumanTask(request: req, headers: headers))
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
    let headers = try await signed(ViewerCommand.recordChat(req), for: .session(sessionID))
    let chat = try call(await client.proxyRecordChat(request: req, headers: headers)).chat
    return chat.agentSessionID.isEmpty ? chatID : chat.agentSessionID
  }

  public func stopChat(sessionID: String, chatID: String) async throws {
    var req = Bossanova_V1_ProxyStopChatRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    let headers = try await signed(ViewerCommand.stopChat(req), for: .session(sessionID))
    _ = try call(await client.proxyStopChat(request: req, headers: headers))
  }

  public func renameChat(sessionID: String, chatID: String, title: String) async throws {
    var req = Bossanova_V1_ProxyUpdateChatTitleRequest()
    req.agentSessionID = chatID
    req.title = title
    let headers = try await signed(ViewerCommand.updateChatTitle(req), for: .session(sessionID))
    _ = try call(await client.proxyUpdateChatTitle(request: req, headers: headers))
  }

  public func deleteChat(sessionID: String, chatID: String) async throws {
    var req = Bossanova_V1_ProxyDeleteChatRequest()
    req.sessionID = sessionID
    req.agentSessionID = chatID
    let headers = try await signed(ViewerCommand.deleteChat(req), for: .session(sessionID))
    _ = try call(await client.proxyDeleteChat(request: req, headers: headers))
  }

  public func startSession(_ request: NewSession) -> AsyncThrowingStream<SessionStartEvent, Error> {
    let backend = self
    return AsyncThrowingStream { continuation in
      let task = Task {
        var req = Bossanova_V1_ProxyCreateSessionRequest()
        req.daemonID = request.machineID
        req.repoID = request.repository.machineRepoIDs[request.machineID] ?? ""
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
        req.organizationID = request.repository.organizationID
        // The stream hook cannot refuse an input, so the root is sealed, and its signature made,
        // before the stream opens.
        if backend.sealer != nil, req.organizationID.isEmpty { req.organizationID = await backend.personalOrganizationID() }
        let headers: Headers
        do {
          (req, headers) = try await backend.sealedAndSigned(
            req, for: .machine(request.machineID), arm: ViewerCommand.createSession)
        } catch {
          continuation.finish(throwing: Self.backendError(error))
          return
        }
        let stream = backend.client.proxyCreateSession(headers: headers)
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
      let headers = try await signed(ViewerCommand.startSessionServe(req), for: .session(sessionID))
      _ = try call(await client.proxyStartSessionServe(request: req, headers: headers))
    } else {
      var req = Bossanova_V1_ProxyStopSessionServeRequest()
      req.id = sessionID
      let headers = try await signed(ViewerCommand.stopSessionServe(req), for: .session(sessionID))
      _ = try call(await client.proxyStopSessionServe(request: req, headers: headers))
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
    let headers = try await signed(ViewerCommand.getSessionTimeline(req), for: .session(sessionID))
    return try call(await client.proxyGetSessionTimeline(request: req, headers: headers)).steps.enumerated()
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
    let headers = try await signed(ViewerCommand.setSessionLabels(req), for: .session(sessionID))
    _ = try call(await client.proxySetSessionLabels(request: req, headers: headers))
  }

  public func createLabel(machineID: String, name: String, color: String) async throws -> SessionLabel {
    guard !machineID.isEmpty else {
      throw BackendError(.notFound, "Computer ID is required to create a label")
    }
    var req = Bossanova_V1_ProxyCreateSessionLabelRequest()
    req.daemonID = machineID
    req.name = name
    req.color = color
    let headers = try await signed(ViewerCommand.createSessionLabel(req), for: .machine(machineID))
    let l = try call(await client.proxyCreateSessionLabel(request: req, headers: headers)).label
    return SessionLabel(id: l.id, name: l.name, color: l.color)
  }

  public func sendBack(_ session: Session, note: String) async throws {
    var req = Bossanova_V1_ProxySendBackToRepairRequest()
    req.id = session.id
    req.expectedHeadSha = session.prHeadSHA
    req.expectedProofDigest = session.prProofDigest
    req.note = note
    let headers = try await signed(ViewerCommand.sendBackToRepair(req), for: .session(session.id))
    let r = try call(await client.proxySendBackToRepair(request: req, headers: headers))
    if !r.isSentBack { throw BackendError(.failed, r.reason.isEmpty ? "The session was not sent back" : r.reason) }
  }

  /// The review page as the web frames it: a page the session names in its own bucket opens as it
  /// is; the session's own hosted review address opens through a view link minted for this
  /// viewer, carrying the page key from the session's address, or from the session's machine when
  /// the address has none. Without a key it throws ProofKeyMissing, since the page would open only
  /// to say its key is missing.
  public func proofViewURL(_ session: Session) async throws -> URL? {
    guard let href = ProofLink.href(session) else { return nil }
    guard ProofLink.isHostedReview(href, of: session), let req = Self.mintRequest(session) else { return httpsURL(href) }
    let own = ProofLink.keyFragment(href)
    let key = own.isEmpty ? try await proofPageKey(session) : own
    do {
      let r = try call(await client.mintProofViewLink(request: req, headers: [:]))
      return httpsURL(r.viewURL).map { ProofLink.with(fragment: key, $0) }
    } catch let e as BackendError where e.kind == .notFound {
      return nil
    }
  }

  /// Asks the session's machine for its review page's key, as the web's proofPageKeyRequest does.
  /// The request is signed by this device, and the answer is sealed to it and signed by the
  /// machine's pinned identity, so bosso never sees the key.
  private func proofPageKey(_ s: Session) async throws -> String {
    guard let custody = activeSealedAttachCustody, let keys = contentGate.deviceKeys, let pr = s.prNumber,
      !s.prProofHeadSHA.isEmpty
    else { throw ProofKeyMissing() }
    var arm = Bossanova_V1_GetProofPageKeyCommand()
    arm.sessionID = s.id
    arm.headSha = s.prProofHeadSHA
    var command = Bossanova_V1_OrchestratorCommand()
    command.getProofPageKey = arm
    var req = Bossanova_V1_GetProofPageKeyRequest()
    req.sessionID = s.id
    req.headSha = s.prProofHeadSHA
    do {
      let identity = try await custody.daemonIdentity(daemonID: s.daemonID)
      let nonce = try ViewerCommand.generateNonce()
      req.viewerSignature = try ViewerCommand.envelope(daemonID: s.daemonID, command: command, keys: keys, nonce: nonce)
      let r = try call(await client.getProofPageKey(request: req, headers: [:]))
      return try ProofPageKey.open(
        box: r.box, signature: r.signature, viewer: try custody.viewerKey(), daemonIdentity: identity,
        context: ProofPageKeyContext(
          daemonID: s.daemonID, viewerDeviceID: keys.deviceID, sessionID: s.id, prNumber: pr, headSHA: s.prProofHeadSHA,
          requestNonce: nonce))
    } catch is CancellationError {
      throw CancellationError()
    } catch let e as SealedAttachCustodyError where e == .daemonUnconfirmed || e == .daemonKeyChanged {
      throw e
    } catch {
      if let e = Self.backendError(error) as? BackendError, e.kind == .offline { throw e }
      throw ProofKeyMissing()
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

  /// Registering folders happens on each machine, not through the cloud.
  public func checkRepository(path: String) async throws -> RepoCheck { throw BackendError.unsupported("Adding a folder from the cloud") }
  public func registerRepository(path: String, name: String) async throws -> Repository {
    throw BackendError.unsupported("Adding a folder from the cloud")
  }
  public func cloneRepository(_ repository: Repository, to path: String) async throws -> Repository {
    throw BackendError.unsupported("Cloning a repository from the cloud")
  }

  public func savedViews() async throws -> SavedViews {
    Self.savedViews(try call(await client.listSavedViews(request: .init(), headers: [:])))
  }

  static func savedViews(_ r: Bossanova_V1_ListSavedViewsResponse) -> SavedViews {
    SavedViews(r.views.sorted { $0.position < $1.position }.map(savedView), tabs: r.tabTargets)
  }

  static func savedView(_ v: Bossanova_V1_SavedView) -> SavedView {
    var f = FacetFilter()
    for c in v.filter.clauses {
      guard let facet = SessionFacet(wireName: c.facet), !c.values.isEmpty else { continue }
      f.selection[facet] = Set(c.values)
      if c.isNegated { f.negated.insert(facet) }
    }
    return SavedView(
      id: v.id, name: v.name, description: v.description_p, filter: f, display: ViewDisplayOptions(v.display),
      place: v.isPlaced ? Int(v.position) : nil)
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

  public func createSavedView(
    name: String, description: String, filter: FacetFilter, display: ViewDisplayOptions
  ) async throws -> SavedView {
    var req = Bossanova_V1_CreateSavedViewRequest()
    req.name = name
    req.description_p = description
    req.filter = Self.wire(filter)
    req.display = Bossanova_V1_ViewDisplay().applying(display, fallback: ViewDisplayOptions())
    return Self.savedView(try call(await client.createSavedView(request: req, headers: [:])).view)
  }

  public func updateSavedViewFilter(id: String, filter: FacetFilter) async throws -> SavedView {
    var req = Bossanova_V1_UpdateSavedViewRequest()
    req.id = id
    req.filter = Self.wire(filter)
    return Self.savedView(try call(await client.updateSavedView(request: req, headers: [:])).view)
  }

  public func updateSavedViewDisplay(
    id: String, change: ViewDisplayOptions, fallback: ViewDisplayOptions
  ) async throws -> SavedView {
    let views = try call(await client.listSavedViews(request: .init(), headers: [:])).views
    guard let view = views.first(where: { $0.id == id }) else { throw BackendError(.notFound, "View not found") }
    var req = Bossanova_V1_UpdateSavedViewRequest()
    req.id = id
    req.display = view.display.applying(change, fallback: fallback)
    return Self.savedView(try call(await client.updateSavedView(request: req, headers: [:])).view)
  }

  public func deleteSavedView(id: String) async throws {
    var req = Bossanova_V1_DeleteSavedViewRequest()
    req.id = id
    _ = try call(await client.deleteSavedView(request: req, headers: [:]))
  }

  public func reorderViewTabs(_ targets: [String]) async throws {
    var req = Bossanova_V1_ReorderSavedViewsRequest()
    req.tabTargets = targets
    req.viewIds = targets.compactMap(SavedView.id(fromTarget:))
    _ = try call(await client.reorderSavedViews(request: req, headers: [:]))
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
    let headers = try await signed(ViewerCommand.listTrackerIssues(req), for: .machine(machineID))
    return try call(await client.proxyListTrackerIssues(request: req, headers: headers)).issues.map(IssueOption.init)
  }
}

/// The user bosso names as this Mac's uploader when it mints an attach token (`acting_user_id` on
/// `IssueAttachTokenResponse`). A send naming attachments carries it, as the web's upload hook
/// does (`services/web/src/features/chat/hooks/useChatAttachments.ts`).
final class AttachmentOwner: Sendable {
  private let state = Mutex<String?>(nil)

  var userID: String? { state.withLock { $0 } }

  func record(_ userID: String) {
    guard !userID.isEmpty else { return }
    state.withLock { $0 = userID }
  }
}

extension BackendError {
  /// A Connect error no more particular kind fits.
  public static func other(_ code: Code, _ message: String) -> BackendError {
    switch code {
    case .canceled, .unknown, .aborted, .internalError, .dataLoss: BackendError(.indefinite, message)
    default: BackendError(.failed, message)
    }
  }
}
