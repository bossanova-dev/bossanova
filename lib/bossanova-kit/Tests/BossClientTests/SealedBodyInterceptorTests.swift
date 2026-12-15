import BossCore
import BossCrypto
import BossProto
import Connect
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import SwiftProtobuf
import Synchronization
import Testing

@testable import BossClient

private final class FakeContentKeys: ContentKeyProvider {
  enum Mode: Sendable { case ready, rotationPending, throwing, throwingError(any Error) }
  struct Failure: Error {}

  static let organizationRef = KeyRef(scopeKind: .organization, scopeID: "org-1", version: 1)
  static let userRef = KeyRef(scopeKind: .user, scopeID: "user-1", version: 1)
  static let organizationKey = Data(repeating: 0x42, count: 32)
  static let userKey = Data(repeating: 0x24, count: 32)

  private struct State {
    var organization = Mode.ready
    var user = Mode.ready
    var hasKeys = true
  }

  private let state = Mutex(State())

  var organization: Mode {
    get { state.withLock { $0.organization } }
    set { state.withLock { $0.organization = newValue } }
  }
  var user: Mode {
    get { state.withLock { $0.user } }
    set { state.withLock { $0.user = newValue } }
  }
  var hasKeys: Bool {
    get { state.withLock { $0.hasKeys } }
    set { state.withLock { $0.hasKeys = newValue } }
  }

  static func lookup(_ ref: KeyRef) -> Data? {
    switch ref {
    case organizationRef: organizationKey
    case userRef: userKey
    default: nil
    }
  }

  func prepare() async {}

  func key(for ref: KeyRef) async -> Data? {
    hasKeys ? Self.lookup(ref) : nil
  }

  func sealingKey(organizationID: String) async throws -> SealingKey {
    switch organization {
    case .throwing: throw Failure()
    case .throwingError(let error): throw error
    case .rotationPending: return .rotationPending
    case .ready:
      guard organizationID == Self.organizationRef.scopeID else { return .rotationPending }
      return .ready(key: SymmetricKey(data: Self.organizationKey), ref: Self.organizationRef)
    }
  }

  func userSealingKey() async throws -> SealingKey {
    switch user {
    case .throwing: throw Failure()
    case .throwingError(let error): throw error
    case .rotationPending: return .rotationPending
    case .ready: return .ready(key: SymmetricKey(data: Self.userKey), ref: Self.userRef)
    }
  }
}

private let service = "/bossanova.v1.OrchestratorService/"

@Suite struct SealedBodyInterceptorTests {

  private static func tokens() -> CloudTokens {
    let payload = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString()
    return CloudTokens(accessToken: "h.\(payload).s", refreshToken: "r", email: "", environment: .production)
  }

  private static func backend(
    _ recorder: RecordingHTTPClient, keys: FakeContentKeys = FakeContentKeys()
  ) throws -> CloudBackend {
    let deviceKeys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: deviceKeys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    return CloudBackend(
      environment: .production,
      auth: CloudAuth(store: MemoryTokenStore(tokens())),
      contentGate: .enrolled(enrolment, keys: deviceKeys),
      httpClient: recorder,
      contentKeys: keys)
  }

  private static func recorder(
    sessionOrganization: String? = "org-1",
    sessionLookupFails: Bool = false,
    unary: [String: Data] = [:],
    streamMessages: @escaping @Sendable (HTTPRequest<Data?>) -> [Data] = { _ in [] }
  ) throws -> RecordingHTTPClient {
    var session = Bossanova_V1_ProxyGetSessionResponse()
    session.session.id = "s1"
    session.session.organizationID = sessionOrganization ?? ""
    var daemons = Bossanova_V1_ListDaemonsResponse()
    var daemon = Bossanova_V1_DaemonInfo()
    daemon.daemonID = "d1"
    daemon.organizationID = "org-1"
    daemons.daemons = [daemon]
    var answered = Bossanova_V1_ProxyAnswerChatQuestionResponse()
    answered.isAnswered = true
    var bodies = [
      "ProxyGetSession": try session.serializedData(),
      "ListDaemons": try daemons.serializedData(),
      "ProxyAnswerChatQuestion": try answered.serializedData(),
    ]
    bodies.merge(unary) { _, new in new }
    let scripted = bodies
    return RecordingHTTPClient(
      responder: { req in
        let procedure = req.url.lastPathComponent
        if procedure == "ProxyGetSession" && sessionLookupFails {
          return HTTPResponse(
            code: .unavailable, headers: [:], message: nil, trailers: [:],
            error: ConnectError(code: .unavailable, message: "bosso is down"), tracingInfo: nil)
        }
        return RecordingHTTPClient.ok(scripted[procedure] ?? Data())
      },
      streamMessages: streamMessages)
  }

  @discardableResult
  private static func expectSealed<M: SwiftProtobuf.Message>(
    _ type: M.Type, _ body: Data, under ref: KeyRef, markers: [String]
  ) throws -> M {
    for marker in markers {
      #expect(body.range(of: Data(marker.utf8)) == nil, "\(marker) left the Mac in plaintext")
    }
    let sealed = try M(serializedBytes: body)
    let carrier = try #require(sealed as? any SealedBodyCarrier)
    #expect(carrier.hasSealedBody)
    #expect(carrier.sealedBody.keyRef.scopeID == ref.scopeID)
    #expect(carrier.sealedBody.keyRef.keyVersion == ref.version)
    #expect(UInt8(carrier.sealedBody.keyRef.scopeKind.rawValue) == ref.scopeKind.rawValue)
    let opened = sealed.openedSealed(lookup: FakeContentKeys.lookup)
    let openedBytes = try opened.serializedData()
    for marker in markers {
      #expect(openedBytes.range(of: Data(marker.utf8)) != nil, "\(marker) did not open")
    }
    return opened
  }

  private static func repository() -> Repository {
    Repository(
      id: "r1", displayName: "repo", originURL: "git@example.com:repo.git", organizationID: "org-1",
      machineRepoIDs: ["d1": "repo-on-d1"])
  }


  @Test func chatSendIsSealedUnderTheSessionOrganizationWhichIsCached() async throws {
    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder)

    _ = try await backend.sendMessage(sessionID: "s1", chatID: "c1", text: "marker-send-one")
    _ = try await backend.sendMessage(sessionID: "s1", chatID: "c1", text: "marker-send-two")

    #expect(recorder.paths.filter { $0 == service + "ProxyGetSession" }.count == 1)
    let bodies = recorder.bodies(for: "ProxySendChatMessage")
    #expect(bodies.count == 2)
    let first = try Self.expectSealed(
      Bossanova_V1_ProxySendChatMessageRequest.self, bodies[0], under: FakeContentKeys.organizationRef,
      markers: ["marker-send-one"])
    #expect(first.message == "marker-send-one")
    #expect(first.organizationID == "org-1")
    try Self.expectSealed(
      Bossanova_V1_ProxySendChatMessageRequest.self, bodies[1], under: FakeContentKeys.organizationRef,
      markers: ["marker-send-two"])
    #expect(try Bossanova_V1_ProxySendChatMessageRequest(serializedBytes: bodies[1]).message.isEmpty)
  }

  @Test func textAndOptionAnswersAreSealed() async throws {
    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder)

    try await backend.answerQuestion(sessionID: "s1", chatID: "c1", questionID: "q1", answer: .text("marker-answer"))
    try await backend.answerQuestion(sessionID: "s1", chatID: "c1", questionID: "q2", answer: .option(1))

    let bodies = recorder.bodies(for: "ProxyAnswerChatQuestion")
    #expect(bodies.count == 2)
    let text = try Self.expectSealed(
      Bossanova_V1_ProxyAnswerChatQuestionRequest.self, bodies[0], under: FakeContentKeys.organizationRef,
      markers: ["marker-answer"])
    #expect(text.text == "marker-answer")
    let option = try Self.expectSealed(
      Bossanova_V1_ProxyAnswerChatQuestionRequest.self, bodies[1], under: FakeContentKeys.organizationRef,
      markers: [])
    #expect(option.organizationID == "org-1")
  }

  @Test func newSessionIsSealedUnderItsRepositoryOrganizationBeforeTheStreamOpens() async throws {
    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder)
    let request = NewSession(
      repository: Self.repository(), machineID: "d1", baseBranch: "main", title: "marker-title",
      firstMessage: "marker-plan")

    for try await _ in backend.startSession(request) {}

    let inputs = recorder.streamInputs.filter { $0.path == service + "ProxyCreateSession" }
    #expect(inputs.count == 1)
    let opened = try Self.expectSealed(
      Bossanova_V1_ProxyCreateSessionRequest.self, try #require(inputs.first).message,
      under: FakeContentKeys.organizationRef, markers: ["marker-title", "marker-plan"])
    #expect(opened.organizationID == "org-1")
    #expect(opened.repoID == "repo-on-d1")
  }

  private static func unclaimedRepository() -> Repository {
    Repository(
      id: "r1", displayName: "repo", originURL: "git@example.com:repo.git", organizationID: "",
      machineRepoIDs: ["d1": "repo-on-d1"])
  }

  @Test func newSessionOnAnUnclaimedRepositoryIsSealedUnderThePersonalOrganization() async throws {
    var organizations = Bossanova_V1_ListOrganizationsResponse()
    var team = Bossanova_V1_Organization()
    team.id = "org-team"
    var personal = Bossanova_V1_Organization()
    personal.id = "org-1"
    personal.isPersonal = true
    organizations.organizations = [team, personal]
    let recorder = try Self.recorder(unary: ["ListOrganizations": try organizations.serializedData()])
    let backend = try Self.backend(recorder)
    let request = NewSession(
      repository: Self.unclaimedRepository(), machineID: "d1", baseBranch: "main", firstMessage: "marker-plan")

    for try await _ in backend.startSession(request) {}

    let inputs = recorder.streamInputs.filter { $0.path == service + "ProxyCreateSession" }
    let opened = try Self.expectSealed(
      Bossanova_V1_ProxyCreateSessionRequest.self, try #require(inputs.first).message,
      under: FakeContentKeys.organizationRef, markers: ["marker-plan"])
    #expect(opened.organizationID == "org-1")
  }

  @Test func newSessionOnAnUnclaimedRepositoryWithNoPersonalOrganizationIsRefused() async throws {
    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder)
    let request = NewSession(
      repository: Self.unclaimedRepository(), machineID: "d1", baseBranch: "main", firstMessage: "marker-plan")

    await #expect(throws: BackendError(.failed, SealedBodySealer.organizationUnresolvedMessage)) {
      for try await _ in backend.startSession(request) {}
    }
    #expect(recorder.streamInputs.isEmpty)
  }

  /// A daemon claimed into `org-team` serving `repo-on-d1`, whose origin `repositoryOrganization`
  /// holds (empty when no organization claims it), for a caller whose personal organization is org-1.
  private static func cronRecorder(repositoryOrganization: String) throws -> RecordingHTTPClient {
    var daemons = Bossanova_V1_ListDaemonsResponse()
    var daemon = Bossanova_V1_DaemonInfo()
    daemon.daemonID = "d1"
    daemon.organizationID = "org-team"
    daemons.daemons = [daemon]
    var repos = Bossanova_V1_ProxyListReposAggregatedResponse()
    var repo = Bossanova_V1_AggregatedRepo()
    repo.originURL = "git@example.com:repo.git"
    repo.organizationID = repositoryOrganization
    var ref = Bossanova_V1_DaemonRepoRef()
    ref.daemonID = "d1"
    ref.repoID = "repo-on-d1"
    repo.daemons = [ref]
    repos.repos = [repo]
    var organizations = Bossanova_V1_ListOrganizationsResponse()
    var team = Bossanova_V1_Organization()
    team.id = "org-team"
    var personal = Bossanova_V1_Organization()
    personal.id = "org-1"
    personal.isPersonal = true
    organizations.organizations = [team, personal]
    return try Self.recorder(unary: [
      "ListDaemons": try daemons.serializedData(),
      "ProxyListReposAggregated": try repos.serializedData(),
      "ListOrganizations": try organizations.serializedData(),
    ])
  }

  private static func expectCronWritesSealedUnderOrg1(_ recorder: RecordingHTTPClient) async throws {
    let backend = try Self.backend(recorder)
    let existing = ScheduledJob(
      id: "job-1", machineID: "d1", repoID: "repo-on-d1", name: "nightly", prompt: "marker-update",
      schedule: "0 2 * * *")
    let fresh = ScheduledJob(
      id: "", machineID: "d1", repoID: "repo-on-d1", name: "new", prompt: "marker-create", schedule: "0 9 * * *")

    _ = try await backend.saveJob(fresh)
    _ = try await backend.saveJob(existing)
    try await backend.setJobEnabled(existing, false)

    let create = try #require(recorder.bodies(for: "ProxyCreateCronJob").first)
    let openedCreate = try Self.expectSealed(
      Bossanova_V1_ProxyCreateCronJobRequest.self, create, under: FakeContentKeys.organizationRef,
      markers: ["marker-create"])
    #expect(openedCreate.organizationID == "org-1")
    let updates = recorder.bodies(for: "ProxyUpdateCronJob")
    #expect(updates.count == 2)
    let update = try Self.expectSealed(
      Bossanova_V1_ProxyUpdateCronJobRequest.self, updates[0], under: FakeContentKeys.organizationRef,
      markers: ["marker-update"])
    #expect(update.organizationID == "org-1")
    let toggle = try Self.expectSealed(
      Bossanova_V1_ProxyUpdateCronJobRequest.self, updates[1], under: FakeContentKeys.organizationRef, markers: [])
    #expect(toggle.organizationID == "org-1")
    #expect(toggle.isEnabled == false)
  }

  @Test func cronWritesAreSealedUnderTheRepositoryOrganizationNotTheMachineClaim() async throws {
    try await Self.expectCronWritesSealedUnderOrg1(try Self.cronRecorder(repositoryOrganization: "org-1"))
  }

  @Test func cronWritesOnAnUnclaimedRepositoryAreSealedUnderThePersonalOrganization() async throws {
    try await Self.expectCronWritesSealedUnderOrg1(try Self.cronRecorder(repositoryOrganization: ""))
  }

  @Test func cronWriteWithNoRepositoryIsSealedUnderTheMachineOrganization() async throws {
    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder)

    _ = try await backend.saveJob(ScheduledJob(id: "", machineID: "d1", name: "n", prompt: "marker", schedule: "0 9 * * *"))

    let opened = try Self.expectSealed(
      Bossanova_V1_ProxyCreateCronJobRequest.self, try #require(recorder.bodies(for: "ProxyCreateCronJob").first),
      under: FakeContentKeys.organizationRef, markers: ["marker"])
    #expect(opened.organizationID == "org-1")
  }

  @Test func cronWriteOnARepositoryTheListDoesNotHoldIsRefusedWithNothingSent() async throws {
    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder)
    let job = ScheduledJob(id: "job-1", machineID: "d1", repoID: "gone", name: "n", prompt: "marker", schedule: "0 2 * * *")

    await #expect(throws: BackendError(.failed, SealedBodySealer.organizationUnresolvedMessage)) {
      _ = try await backend.saveJob(job)
    }
    #expect(recorder.bodies(for: "ProxyUpdateCronJob").isEmpty)
  }

  @Test func agentAccountWritesAreSealedUnderTheUserKey() async throws {
    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder)

    try await backend.addAgentAccount(
      machineID: "d1", provider: "claude", label: "marker-label", priority: 1, credential: Data("marker-credential".utf8))
    try await backend.updateAgentAccount(
      machineID: "d1", id: "acct-1", AgentAccountEdit(label: "marker-relabel", allowedModels: ["marker-model"]))

    let added = try Self.expectSealed(
      Bossanova_V1_ProxyAddAgentAccountRequest.self, try #require(recorder.bodies(for: "ProxyAddAgentAccount").first),
      under: FakeContentKeys.userRef, markers: ["marker-label", "marker-credential"])
    #expect(added.provider == "claude")
    try Self.expectSealed(
      Bossanova_V1_ProxyUpdateAgentAccountRequest.self,
      try #require(recorder.bodies(for: "ProxyUpdateAgentAccount").first),
      under: FakeContentKeys.userRef, markers: ["marker-relabel", "marker-model"])
  }


  @Test func rotationPendingOrganizationRefusesWithNothingSent() async throws {
    let keys = FakeContentKeys()
    keys.organization = .rotationPending
    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder, keys: keys)

    await #expect(throws: BackendError(.failed, SealedBodySealer.rotationPendingMessage)) {
      _ = try await backend.sendMessage(sessionID: "s1", chatID: "c1", text: "marker")
    }
    let job = ScheduledJob(id: "job-1", machineID: "d1", name: "n", prompt: "marker", schedule: "0 2 * * *")
    await #expect(throws: BackendError(.failed, SealedBodySealer.rotationPendingMessage)) {
      _ = try await backend.saveJob(job)
    }
    #expect(recorder.bodies(for: "ProxySendChatMessage").isEmpty)
    #expect(recorder.bodies(for: "ProxyUpdateCronJob").isEmpty)
  }

  @Test func unresolvableOrFailingSessionLookupRefusesWithNothingSent() async throws {
    for recorder in [try Self.recorder(sessionOrganization: nil), try Self.recorder(sessionLookupFails: true)] {
      let backend = try Self.backend(recorder)
      let send = await #expect(throws: BackendError.self) {
        _ = try await backend.sendMessage(sessionID: "s1", chatID: "c1", text: "marker")
      }
      #expect(send?.message == SealedBodySealer.organizationUnresolvedMessage)
      let answer = await #expect(throws: BackendError.self) {
        try await backend.answerQuestion(sessionID: "s1", chatID: "c1", questionID: "q1", answer: .text("marker"))
      }
      #expect(answer?.message == SealedBodySealer.organizationUnresolvedMessage)
      #expect(recorder.bodies(for: "ProxySendChatMessage").isEmpty)
      #expect(recorder.bodies(for: "ProxyAnswerChatQuestion").isEmpty)
    }
  }

  @Test func newJobWithoutAnOrganizationAnywhereRefuses() async throws {
    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder)
    let orphan = ScheduledJob(id: "", machineID: "d-unknown", name: "n", prompt: "marker", schedule: "0 2 * * *")

    await #expect(throws: BackendError(.failed, SealedBodySealer.organizationUnresolvedMessage)) {
      _ = try await backend.saveJob(orphan)
    }
    #expect(recorder.bodies(for: "ProxyCreateCronJob").isEmpty)
  }

  @Test func unavailableUserKeyRefusesWithNothingSent() async throws {
    let keys = FakeContentKeys()
    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder, keys: keys)

    keys.user = .throwing
    await #expect(throws: BackendError(.failed, SealedBodySealer.userKeyUnavailableMessage)) {
      try await backend.addAgentAccount(machineID: "d1", provider: "claude", label: "l", priority: 0, credential: Data())
    }
    keys.user = .rotationPending
    await #expect(throws: BackendError(.failed, SealedBodySealer.rotationPendingMessage)) {
      try await backend.updateAgentAccount(machineID: "d1", id: "a1", AgentAccountEdit(label: "l"))
    }
    #expect(recorder.bodies(for: "ProxyAddAgentAccount").isEmpty)
    #expect(recorder.bodies(for: "ProxyUpdateAgentAccount").isEmpty)
  }


  @Test func newSessionWithRotationPendingThrowsBeforeTheStreamOpens() async throws {
    let keys = FakeContentKeys()
    keys.organization = .rotationPending
    let recorder = try Self.recorder()
    let backend = try Self.backend(recorder, keys: keys)
    let request = NewSession(repository: Self.repository(), machineID: "d1", baseBranch: "main", firstMessage: "marker")

    await #expect(throws: BackendError(.failed, SealedBodySealer.rotationPendingMessage)) {
      for try await _ in backend.startSession(request) {}
    }
    #expect(!recorder.paths.contains(service + "ProxyCreateSession"))
    #expect(recorder.streamInputs.isEmpty)
  }

  @Test func streamInputBackstopForwardsAnEmptyMessageAndEndsWithTheRefusal() async throws {
    let keys = FakeContentKeys()
    keys.organization = .throwing
    let interceptor = SealedBodyInterceptor(SealedBodySealer(keys: keys) { _ in nil })
    var unsealed = Bossanova_V1_ProxyCreateSessionRequest()
    unsealed.plan = "marker-plan"
    unsealed.organizationID = "org-1"

    let forwarded = Mutex<Bossanova_V1_ProxyCreateSessionRequest?>(nil)
    interceptor.handleStreamInput(unsealed) { message in forwarded.withLock { $0 = message } }
    #expect(forwarded.withLock { $0 } == Bossanova_V1_ProxyCreateSessionRequest())

    let results = AsyncStream<StreamResult<Bossanova_V1_ProxyCreateSessionResponse>>.makeStream()
    interceptor.handleStreamResult(.message(Bossanova_V1_ProxyCreateSessionResponse())) { results.continuation.yield($0) }
    interceptor.handleStreamResult(.complete(code: .ok, error: nil, trailers: nil)) {
      results.continuation.yield($0)
      results.continuation.finish()
    }
    var received: [StreamResult<Bossanova_V1_ProxyCreateSessionResponse>] = []
    for await result in results.stream { received.append(result) }
    #expect(received.count == 1)
    guard case .complete(let code, let error, _) = received.first else {
      Issue.record("expected the refusal to complete the stream")
      return
    }
    #expect(code == .failedPrecondition)
    #expect((error as? ConnectError)?.message == SealedBodySealer.unsealedStreamInputMessage)
  }

  @Test func sealedStreamInputPassesThroughUnchanged() async throws {
    let sealer = SealedBodySealer(keys: FakeContentKeys()) { _ in nil }
    var request = Bossanova_V1_ProxyCreateSessionRequest()
    request.organizationID = "org-1"
    request.plan = "marker-plan"
    let sealed = try await sealer.seal(request)
    let forwarded = Mutex<Bossanova_V1_ProxyCreateSessionRequest?>(nil)

    SealedBodyInterceptor(sealer).handleStreamInput(sealed) { message in forwarded.withLock { $0 = message } }

    #expect(forwarded.withLock { $0 } == sealed)
  }


  private static func sealedSession(title: String, plan: String) throws -> Bossanova_V1_Session {
    var session = Bossanova_V1_Session()
    session.id = "s1"
    session.organizationID = "org-1"
    session.title = title
    session.plan = plan
    return try session.sealed(key: FakeContentKeys.organizationKey, ref: FakeContentKeys.organizationRef)
  }

  @Test func unaryResponsesOpenAndAMissingKeyLeavesThemSealed() async throws {
    var response = Bossanova_V1_ProxyGetSessionResponse()
    response.session = try Self.sealedSession(title: "Opened title", plan: "Opened plan")
    let recorder = try Self.recorder(unary: ["ProxyGetSession": try response.serializedData()])
    let keys = FakeContentKeys()
    let backend = try Self.backend(recorder, keys: keys)

    #expect(try await backend.session(id: "s1").title == "Opened title")

    keys.hasKeys = false
    #expect(try await backend.session(id: "s1").title == SealedEnvelope.encryptedSessionTitle)
    let raw = try CloudBackend.result(await backend.client.proxyGetSession(request: .init(), headers: [:]))
    #expect(raw.session.plan.isEmpty)
    #expect(raw.session.hasSealedBody)
  }

  @Test func streamMessagesOpenInArrivalOrder() async throws {
    func delta(_ id: String, title: String) throws -> Data {
      var chat = Bossanova_V1_AgentChatMetadata()
      chat.id = id
      chat.sessionID = "s1"
      chat.agentSessionID = id
      chat.title = title
      var event = Bossanova_V1_ProxyChatListEvent()
      event.chatDelta.kind = .created
      event.chatDelta.chat = try chat.sealed(key: FakeContentKeys.organizationKey, ref: FakeContentKeys.organizationRef)
      return try event.serializedData()
    }
    let messages = [try delta("c1", title: "First chat"), try delta("c2", title: "Second chat")]
    let recorder = try Self.recorder { _ in messages }
    let backend = try Self.backend(recorder)

    var lists: [[String]] = []
    for try await list in backend.chats(sessionID: "s1") {
      lists.append(list.chats.map(\.title))
    }

    #expect(lists == [["First chat"], ["First chat", "Second chat"]])
  }


  private static func sealedTranscript() throws -> Bossanova_V1_GetChatTranscriptResponse {
    var transcript = Bossanova_V1_GetChatTranscriptResponse()
    var message = Bossanova_V1_ChatMessage()
    message.text = "Relayed message"
    transcript.messages = [message]
    transcript.finalAssistantText = "Relayed final"
    transcript.exists = true
    return try transcript.sealed(key: FakeContentKeys.organizationKey, ref: FakeContentKeys.organizationRef)
  }

  @Test func relayedTranscriptSealedAsTheDaemonResponseOpens() async throws {
    let relayed = try Bossanova_V1_ProxyGetChatTranscriptResponse(
      serializedBytes: try Self.sealedTranscript().serializedData())
    let sealer = SealedBodySealer(keys: FakeContentKeys()) { _ in nil }

    let opened = await sealer.open(relayed)

    #expect(!opened.hasSealedBody)
    #expect(opened.messages.map(\.text) == ["Relayed message"])
    #expect(opened.finalAssistantText == "Relayed final")
    #expect(opened.exists)

    let recorder = try Self.recorder(unary: ["ProxyGetChatTranscript": try relayed.serializedData()])
    let transcript = try await Self.backend(recorder).transcript(sessionID: "s1", chatID: "c1")
    #expect(transcript.messages.count == 1)
  }

  @Test func relayedBodyOfAnyOtherTypeStaysSealed() async throws {
    var relayed = try Bossanova_V1_ProxyGetChatTranscriptResponse(
      serializedBytes: try Self.sealedTranscript().serializedData())
    relayed.sealedBody.sealedType = Bossanova_V1_Session.protoMessageName
    let sealer = SealedBodySealer(keys: FakeContentKeys()) { _ in nil }

    let opened = await sealer.open(relayed)

    #expect(opened.hasSealedBody)
    #expect(opened.messages.isEmpty)
    #expect(opened.finalAssistantText.isEmpty)
    #expect(CloudBackend.transcript(from: opened).messages.isEmpty)
    #expect(!CloudBackend.transcript(from: opened).exists)
  }

  @Test func relayedDescriptorsAreWireIdentical() throws {
    func shape(_ name: String) throws -> [String] {
      let desc = try #require(SealSchema.bundled.message(named: name))
      return desc.fields.sorted { $0.number < $1.number }.map {
        "\($0.number) \($0.name) \($0.type) \($0.label) \($0.sealPart) \($0.typeName ?? "")"
      }
    }
    for (outer, inner) in SealedBodySealer.relayedTypes {
      #expect(try shape(outer) == shape(inner.protoMessageName))
    }
  }


  @Test func enrolledKeysLoadOnceAndDoNotRereadAFailedRosterPerRow() async throws {
    struct Failure: Error {}
    let loads = Mutex(0)
    let failing = EnrolledContentKeys {
      loads.withLock { $0 += 1 }
      throw Failure()
    }

    await failing.prepare()
    #expect(await failing.key(for: FakeContentKeys.organizationRef) == nil)
    #expect(await failing.key(for: FakeContentKeys.userRef) == nil)
    await #expect(throws: Failure.self) { _ = try await failing.sealingKey(organizationID: "org-1") }
    #expect(loads.withLock { $0 } == 1)
  }


  @Test func unsealedRootsAndTriggerTogglesLeaveTheInterceptorByteIdentical() async throws {
    var webhook = Bossanova_V1_CreateSessionWebhookRequest()
    webhook.organizationID = "org-1"
    webhook.url = "https://example.com/hook"
    var toggle = Bossanova_V1_UpdateTriggerRequest()
    toggle.id = "t1"
    toggle.isEnabled = false
    let interceptor = SealedBodyInterceptor(SealedBodySealer(keys: FakeContentKeys()) { _ in nil })

    try await expectUnchanged(webhook, through: interceptor)
    try await expectUnchanged(toggle, through: interceptor)
  }

  @Test func unknownRosterEntryKindSurfacesUpgradeMessageForUserKeysAndTriggers() async throws {
    let keys = FakeContentKeys()
    let sealer = SealedBodySealer(keys: keys) { _ in "org-1" }

    // User-scoped envelope request (ProxyAddAgentAccountRequest) preserves RosterError.unknownEntryKind.
    keys.user = .throwingError(RosterError.unknownEntryKind)
    var account = Bossanova_V1_ProxyAddAgentAccountRequest()
    account.daemonID = "d1"
    do {
      _ = try await sealer.seal(account)
      Issue.record("Expected ConnectError for user envelope with unknown roster entry kind")
    } catch let error as ConnectError {
      #expect(error.code == .failedPrecondition)
      #expect(error.message == RosterError.unknownEntryKind.localizedDescription)
      #expect(error.message != SealedBodySealer.userKeyUnavailableMessage)
    }

    // User settings write (CreateSavedViewRequest) preserves OrgRosterError(.unknownEntryKind).
    let unknownOrg = OrgRosterError(rule: .unknownEntryKind, seq: 2, detail: "unknown kind future_org_kind")
    keys.user = .throwingError(unknownOrg)
    var view = Bossanova_V1_CreateSavedViewRequest()
    view.name = "Inbox"
    do {
      _ = try await sealer.seal(view)
      Issue.record("Expected ConnectError for user settings with unknown org roster entry kind")
    } catch let error as ConnectError {
      #expect(error.code == .failedPrecondition)
      #expect(error.message == unknownOrg.localizedDescription)
      #expect(error.message != SealedBodySealer.userKeyUnavailableMessage)
    }

    // Trigger write (CreateTriggerRequest) surfaces upgrade message instead of triggerKeyUnavailableMessage.
    keys.organization = .throwingError(unknownOrg)
    var trigger = Bossanova_V1_CreateTriggerRequest()
    trigger.organizationID = "org-1"
    trigger.name = "Daily"
    do {
      _ = try await sealer.seal(trigger)
      Issue.record("Expected ConnectError for trigger write with unknown org roster entry kind")
    } catch let error as ConnectError {
      #expect(error.code == .failedPrecondition)
      #expect(error.message == unknownOrg.localizedDescription)
      #expect(error.message != SealedBodySealer.triggerKeyUnavailableMessage)
    }

    // Generic errors still use the caller's unavailable message for user keys and triggers.
    keys.user = .throwing
    do {
      _ = try await sealer.seal(account)
      Issue.record("Expected ConnectError for generic user key failure")
    } catch let error as ConnectError {
      #expect(error.message == SealedBodySealer.userKeyUnavailableMessage)
    }
    keys.organization = .throwing
    do {
      _ = try await sealer.seal(trigger)
      Issue.record("Expected ConnectError for generic trigger key failure")
    } catch let error as ConnectError {
      #expect(error.message == SealedBodySealer.triggerKeyUnavailableMessage)
    }
  }

  private func expectUnchanged<M: SwiftProtobuf.Message>(_ message: M, through interceptor: SealedBodyInterceptor) async throws {
    let request = HTTPRequest(
      url: URL(string: "https://example.com\(service)Out")!, headers: [:], message: message, method: .post,
      trailers: nil, idempotencyLevel: .unknown)
    let forwarded = await withCheckedContinuation { continuation in
      interceptor.handleUnaryRequest(request) { continuation.resume(returning: $0) }
    }
    let sent = try forwarded.get().message
    #expect(try sent.serializedData() == message.serializedData())
    #expect(try await interceptor.sealer.seal(message).serializedData() == message.serializedData())
  }
}
