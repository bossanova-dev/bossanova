import BossCore
import BossProto
import Connect
import Foundation
import Testing
import SwiftProtobuf
import Synchronization

@testable import BossClient

@Suite struct CloudChatStreamTests {
  func meta(_ id: String, _ title: String) -> Bossanova_V1_AgentChatMetadata {
    var m = Bossanova_V1_AgentChatMetadata()
    m.agentSessionID = id
    m.sessionID = "s"
    m.title = title
    return m
  }

  @Test func foldsSnapshotDeltasAndOffline() {
    var snap = Bossanova_V1_ProxyChatListSnapshot()
    snap.chats = [meta("a", "build"), meta("b", "review")]
    var st = Bossanova_V1_ChatStatusEntry()
    st.agentSessionID = "a"
    st.status = .working
    snap.statuses = [st]
    var e = Bossanova_V1_ProxyChatListEvent()
    e.snapshot = snap
    var list = CloudBackend.apply(e, to: .init())
    #expect(list.chats.map(\.id) == ["a", "b"])
    #expect(list.chats[0].status == .working)

    var sd = Bossanova_V1_ChatStatusDelta()
    sd.agentSessionID = "b"
    sd.status = .question
    e.statusDelta = sd
    list = CloudBackend.apply(e, to: list)
    #expect(list.chats[1].status == .question)
    #expect(list.defaultChat?.id == "b")

    var cd = Bossanova_V1_ChatDelta()
    cd.kind = .updated
    cd.chat = meta("a", "renamed")
    e.chatDelta = cd
    list = CloudBackend.apply(e, to: list)
    #expect(list.chats[0].title == "renamed")
    #expect(list.chats[0].status == .working)

    cd.kind = .deleted
    e.chatDelta = cd
    list = CloudBackend.apply(e, to: list)
    #expect(list.chats.map(\.id) == ["b"])

    e.daemonOffline = Bossanova_V1_DaemonOffline()
    list = CloudBackend.apply(e, to: list)
    #expect(list.isDaemonOffline)
  }

  @Test func tokenExpiryReadsTheJWTClaim() {
    let payload = Data(#"{"exp":1800000000}"#.utf8).base64EncodedString()
      .replacingOccurrences(of: "=", with: "").replacingOccurrences(of: "+", with: "-").replacingOccurrences(of: "/", with: "_")
    let t = CloudTokens(accessToken: "h.\(payload).s", refreshToken: "r", email: "", environment: .production)
    #expect(t.expiresAt == Date(timeIntervalSince1970: 1_800_000_000))
    #expect(CloudTokens(accessToken: "opaque", refreshToken: "r", email: "", environment: .production).expiresAt == nil)
  }

  @Test func aSignInStoredBeforeNamesStillLoads() throws {
    // An older build wrote the same fields with no name key at all.
    let legacy = try JSONEncoder().encode(
      CloudTokens(accessToken: "a", refreshToken: "r", email: "d@acme.dev", environment: .production))
    let keys = try #require(try JSONSerialization.jsonObject(with: legacy) as? [String: Any]).keys
    #expect(!keys.contains("name"))
    let t = try JSONDecoder().decode(CloudTokens.self, from: legacy)
    #expect(t.email == "d@acme.dev" && t.name == nil)
  }

  @Test func refreshFailureNeedsSignIn() async throws {
    let auth = CloudAuth(store: MemoryTokenStore(nil))
    await #expect(throws: BackendError.self) { try await auth.accessToken() }
  }

  @Test func aSignOutAfterTheTokensWereReadDiscardsTheRenewal() async throws {
    // The tokens were read at sign-out count 0; the sign-out lands before the refresh runs.
    let old = CloudTokens(accessToken: "old", refreshToken: "r", email: "d@acme.dev", environment: .production)
    let store = MemoryTokenStore(old)
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [RenewingWorkOS.self]
    let auth = CloudAuth(store: store, session: URLSession(configuration: config))
    try auth.signOut()
    await #expect(throws: BackendError.self) { try await auth.refresh(old, epoch: 0) }
    #expect(store.load() == nil)
  }

  @Test("asks for a new sign-in only when the token endpoint refuses the old one @device-roster.AC535901")
  func onlyARefusalEndsTheSignIn() async throws {
    let old = CloudTokens(accessToken: "h.eyJleHAiOjF9.s", refreshToken: "r", email: "d@acme.dev", environment: .production)
    let store = MemoryTokenStore(old)
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [ScriptedWorkOS.self]
    let auth = CloudAuth(store: store, session: URLSession(configuration: config))
    func refusal(_ status: Int, _ body: String) async -> BackendError.Kind? {
      ScriptedWorkOS.answer.withLock { $0 = (status, body) }
      do { _ = try await auth.accessToken() } catch { return (error as? BackendError)?.kind }
      return nil
    }
    for (status, body) in [
      (503, #"{"message":"Service unavailable"}"#), (500, ""), (429, #"{"error":"rate_limited"}"#), (403, "<html>Blocked</html>"), (200, "{}"),
    ] {
      #expect(await refusal(status, body) == .offline, "\(status)")
      #expect(store.load() == old, "\(status)")
    }
    for (status, body) in [(400, #"{"error":"invalid_grant"}"#), (401, #"{"message":"Unauthorized"}"#), (403, #"{"code":"sso_required"}"#)] {
      #expect(await refusal(status, body) == .unauthenticated, "\(status)")
    }
    #expect(await refusal(200, #"{"access_token":"renewed","refresh_token":"r2"}"#) == nil)
    #expect(store.load()?.refreshToken == "r2")
  }

  @Test("A reply that waited on a failed sign-in renewal is known never to have left")
  func aReplyBehindAFailedRenewalNeverLeft() async throws {
    let old = CloudTokens(accessToken: "h.eyJleHAiOjF9.s", refreshToken: "r", email: "d@acme.dev", environment: .production)
    for workOS in [DownWorkOS.self, UnreachableWorkOS.self] as [URLProtocol.Type] {
      let config = URLSessionConfiguration.ephemeral
      config.protocolClasses = [workOS]
      let recorder = RecordingHTTPClient()
      let backend = CloudBackend(
        environment: .production, auth: CloudAuth(store: MemoryTokenStore(old), session: URLSession(configuration: config)),
        contentGate: .admitsAll, httpClient: recorder)
      let error = await #expect(throws: BackendError.self) {
        _ = try await backend.sendMessage(sessionID: "s1", chatID: "c1", text: "hello")
      }
      #expect(error?.kind == .offline, "\(workOS)")
      #expect(error?.neverLeft == true, "\(workOS)")
      #expect(recorder.paths == [], "\(workOS)")
    }
  }

  @Test func aDroppedPollKeepsTheSignInWaiting() async throws {
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [DroppingWorkOS.self]
    let auth = CloudAuth(store: MemoryTokenStore(), session: URLSession(configuration: config))
    let code = CloudAuth.DeviceCode(
      userCode: "A", verificationURL: URL(string: "https://example.com")!, deviceCode: "d", interval: .milliseconds(1),
      expiresAt: Date().addingTimeInterval(60))
    #expect(try await auth.completeDeviceFlow(code, .production).accessToken == "renewed")
  }
}

/// WorkOS losing the first connection, as iOS drops one when its app leaves the screen.
final class DroppingWorkOS: URLProtocol, @unchecked Sendable {
  static let hasDropped = Mutex(false)
  override class func canInit(with request: URLRequest) -> Bool { true }
  override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
  override func startLoading() {
    let isFirst = Self.hasDropped.withLock { dropped in
      defer { dropped = true }
      return !dropped
    }
    if isFirst { client?.urlProtocol(self, didFailWithError: URLError(.networkConnectionLost)); return }
    let response = HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
    client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
    client?.urlProtocol(self, didLoad: Data(#"{"access_token":"renewed","refresh_token":"r2"}"#.utf8))
    client?.urlProtocolDidFinishLoading(self)
  }
  override func stopLoading() {}
}

/// WorkOS, or something in front of it, answering with `answer`.
final class ScriptedWorkOS: URLProtocol, @unchecked Sendable {
  static let answer = Mutex((status: 200, body: ""))
  override class func canInit(with request: URLRequest) -> Bool { true }
  override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
  override func startLoading() {
    let (status, body) = Self.answer.withLock { $0 }
    let response = HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!
    client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
    client?.urlProtocol(self, didLoad: Data(body.utf8))
    client?.urlProtocolDidFinishLoading(self)
  }
  override func stopLoading() {}
}

/// WorkOS answering every refresh with an outage.
final class DownWorkOS: URLProtocol, @unchecked Sendable {
  override class func canInit(with request: URLRequest) -> Bool { true }
  override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
  override func startLoading() {
    let response = HTTPURLResponse(url: request.url!, statusCode: 503, httpVersion: nil, headerFields: nil)!
    client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
    client?.urlProtocolDidFinishLoading(self)
  }
  override func stopLoading() {}
}

/// WorkOS losing every connection.
final class UnreachableWorkOS: URLProtocol, @unchecked Sendable {
  override class func canInit(with request: URLRequest) -> Bool { true }
  override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
  override func startLoading() { client?.urlProtocol(self, didFailWithError: URLError(.networkConnectionLost)) }
  override func stopLoading() {}
}

/// WorkOS answering every refresh with renewed tokens.
final class RenewingWorkOS: URLProtocol, @unchecked Sendable {
  override class func canInit(with request: URLRequest) -> Bool { true }
  override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
  override func startLoading() {
    let body = Data(#"{"access_token":"renewed","refresh_token":"r2"}"#.utf8)
    let response = HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
    client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
    client?.urlProtocol(self, didLoad: body)
    client?.urlProtocolDidFinishLoading(self)
  }
  override func stopLoading() {}
}

@Suite struct SnapshotTests {
  @Test func roundTripsAndClears() throws {
    let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString).appendingPathComponent("s.json")
    defer { try? FileManager.default.removeItem(at: url.deletingLastPathComponent()) }
    #expect(SessionSnapshot.load(from: url) == nil)
    let list = FakeBackend.World.preview.sessions
    SessionSnapshot.save(SessionList(sessions: list), to: url)
    #expect(SessionSnapshot.load(from: url)?.sessions == list)
    SessionSnapshot.clear(at: url)
    #expect(SessionSnapshot.load(from: url) == nil)
  }
}

@Suite struct SavedViewTests {
  @Test func filtersRoundTripThroughTheWireNames() throws {
    var f = FacetFilter()
    f.toggle(.machine, "d1")
    f.toggle(.targetBranch, "main")
    f.toggle(.reviewPage, "no")
    f.toggle(.agent, "codex")
    f.setNegated(.agent, true)
    let wire = CloudBackend.wire(f)
    #expect(wire.clauses.map(\.facet) == ["proof_page", "daemon", "agent", "target_branch"].sorted { a, b in
      SessionFacet.allCases.firstIndex { $0.wireName == a }! < SessionFacet.allCases.firstIndex { $0.wireName == b }!
    })
    var v = Bossanova_V1_SavedView()
    v.id = "v1"
    v.name = "Mine"
    v.filter = wire
    #expect(CloudBackend.savedView(v).filter == f)
  }

  @Test func localViewsPersist() throws {
    let defaults = try #require(UserDefaults(suiteName: "views-\(UUID())"))
    let store = LocalSavedViews(defaults: defaults)
    var f = FacetFilter()
    f.toggle(.status, "needs")
    let v = store.add(name: "Urgent", description: "", filter: f)
    #expect(store.list() == [v])
    store.remove(id: v.id)
    #expect(store.list().isEmpty)
    #expect(SavedView.id(fromTarget: v.target) == v.id)
  }
}

@Suite struct ConcurrencyTokenTests {
  /// bossd stores updated_at to the millisecond and compares the echoed token as text, so every
  /// millisecond stamp must come back exactly after its trip through a Date.
  @Test func aMillisecondTokenSurvivesTheTripThroughDate() {
    var rng = SystemRandomNumberGenerator()
    for _ in 0..<20_000 {
      var stored = Bossanova_V1_RepoSettings()
      stored.updatedAt.seconds = Int64.random(in: 1_700_000_000...2_000_000_000, using: &rng)
      stored.updatedAt.nanos = Int32.random(in: 0..<1000, using: &rng) * 1_000_000
      var echoed = Bossanova_V1_UpdateRepoRequest()
      echoed.expectedUpdatedAt = .init(millisecondsOf: stored.updatedAt.dateValue)
      #expect(echoed.expectedUpdatedAt == stored.updatedAt, "\(stored.updatedAt) came back \(echoed.expectedUpdatedAt)")
      if echoed.expectedUpdatedAt != stored.updatedAt { return }
    }
  }
}

@Suite struct CloudErrorTests {
  @Test(arguments: [
    (Code.failedPrecondition, BackendError.Kind.refused), (.invalidArgument, .refused), (.resourceExhausted, .refused),
    (.permissionDenied, .forbidden), (.notFound, .notFound), (.unavailable, .offline), (.deadlineExceeded, .offline),
    (.aborted, .indefinite), (.internalError, .indefinite), (.alreadyExists, .failed),
  ])
  func aScheduleWritesErrorKeepsItsCodesKind(code: Code, kind: BackendError.Kind) {
    let answer = ResponseMessage<Bossanova_V1_ProxyRunCronJobNowResponse>(
      result: .failure(ConnectError(code: code, message: "x")))
    #expect(throws: BackendError(kind, "x")) { try CloudBackend.scheduleResult(answer) }
  }

  @Test func aMissingPlanIsForbiddenNotSignedOut() {
    #expect(CloudBackend.map(ConnectError(code: .permissionDenied, message: "choose a plan")).kind == .forbidden)
    #expect(CloudBackend.map(ConnectError(code: .unauthenticated, message: "expired")).kind == .unauthenticated)
  }

  /// google.rpc.ErrorInfo on the wire: reason (1), domain (2), then a metadata entry (3) to skip.
  static func errorInfo(reason: String, domain: String) -> Data {
    func field(_ tag: UInt8, _ bytes: [UInt8]) -> [UInt8] { [tag, UInt8(bytes.count)] + bytes }
    let entry = field(0x0A, Array("k".utf8)) + field(0x12, Array("v".utf8))
    return Data(field(0x0A, Array(reason.utf8)) + field(0x12, Array(domain.utf8)) + field(0x1A, entry))
  }

  static func refusal(_ details: [ConnectError.Detail]) -> BackendError {
    CloudBackend.map(ConnectError(code: .permissionDenied, message: "device approval required", details: details))
  }

  @Test func anUnapprovedDeviceRefusalIsTyped() {
    let detail = ConnectError.Detail(
      type: "google.rpc.ErrorInfo", payload: Self.errorInfo(reason: "DEVICE_NOT_APPROVED", domain: "bossanova.dev"))
    #expect(Self.refusal([detail]) == .deviceNotApproved)
  }

  @Test func otherRefusalsStayGenericForbidden() {
    let generic = BackendError(.forbidden, "device approval required")
    let notApproved = Self.errorInfo(reason: "DEVICE_NOT_APPROVED", domain: "bossanova.dev")
    let cases: [[ConnectError.Detail]] = [
      [],
      [.init(type: "google.rpc.ErrorInfo", payload: Self.errorInfo(reason: "PLAN_REQUIRED", domain: "bossanova.dev"))],
      [.init(type: "google.rpc.ErrorInfo", payload: Self.errorInfo(reason: "DEVICE_NOT_APPROVED", domain: "example.com"))],
      [.init(type: "google.rpc.DebugInfo", payload: notApproved)],
      [.init(type: "google.rpc.ErrorInfo", payload: notApproved.dropLast(12))],
      [.init(type: "google.rpc.ErrorInfo", payload: nil)],
    ]
    for details in cases {
      #expect(Self.refusal(details) == generic)
    }
  }
}

@Suite struct ProofViewMintTests {
  /// The link opens the upload whose key the session's address carries, so it names that head.
  @Test func theMintNamesTheSessionsProofHead() throws {
    var s = Session(id: "s", title: "t", repoOriginURL: "https://github.com/acme/web", prNumber: 12)
    s.prProofHeadSHA = "abc123"
    let req = try #require(CloudBackend.mintRequest(s))
    #expect(req.headSha == "abc123")
    #expect(req.prNumber == 12)
  }
}

@Suite struct CloudBackendTests {
  @Test func routesPauseAndResumeToTheirDistinctCloudRPCs() async throws {
    var sessionResponse = Bossanova_V1_ProxyGetSessionResponse()
    sessionResponse.session.daemonID = "dmn_test"
    let sessionResponseBase64 = try sessionResponse.serializedData().base64EncodedString()
    let server = Process()
    server.executableURL = URL(fileURLWithPath: "/usr/bin/env")
    server.arguments = ["python3", "-u", "-c", #"""
      import base64, http.server, json, sys
      session_body = base64.b64decode(sys.argv[1])
      requests = []
      class Handler(http.server.BaseHTTPRequestHandler):
          def do_POST(self):
              body = self.rfile.read(int(self.headers['Content-Length']))
              if self.path == '/bossanova.v1.OrchestratorService/ProxyGetSession':
                  self.send_response(200)
                  self.send_header('Content-Type', 'application/proto')
                  self.send_header('Content-Length', str(len(session_body)))
                  self.end_headers()
                  self.wfile.write(session_body)
                  return
              requests.append([self.path, base64.b64encode(body).decode()])
              self.send_response(200)
              self.send_header('Content-Type', 'application/proto')
              self.send_header('Content-Length', '0')
              self.end_headers()
          def log_message(self, *args):
              pass
      server = http.server.HTTPServer(('127.0.0.1', 0), Handler)
      server.timeout = 30
      print(server.server_port, flush=True)
      for _ in range(6):
          server.handle_request()
      print(json.dumps(requests), flush=True)
      server.server_close()
      """#, sessionResponseBase64]
    let output = Pipe()
    server.standardOutput = output
    try server.run()
    defer { if server.isRunning { server.terminate() }; server.waitUntilExit() }
    var portBytes = Data()
    while let byte = try output.fileHandleForReading.read(upToCount: 1), !byte.isEmpty {
      if byte == Data([10]) { break }
      portBytes.append(byte)
    }
    let port = try #require(String(data: portBytes, encoding: .utf8))
    var env = CloudEnvironment.production
    env.orchestratorURL = URL(string: "http://127.0.0.1:\(port)")!
    let payload = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString()
    let tokens = CloudTokens(accessToken: "h.\(payload).s", refreshToken: "r", email: "", environment: env)
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    let backend = CloudBackend(
      environment: env, auth: CloudAuth(store: MemoryTokenStore(tokens)), contentGate: .enrolled(enrolment, keys: keys))
    try await backend.pauseSession(id: "s-pause")
    try await backend.resumeSession(id: "s-resume")
    try await backend.resumeSessionRun(id: "s-run")
    let recorded = try JSONDecoder().decode([[String]].self, from: output.fileHandleForReading.readDataToEndOfFile())
    let requests = try recorded.map { row in (row[0], try #require(Data(base64Encoded: row[1]))) }
    #expect(requests.map(\.0) == [
      "/bossanova.v1.OrchestratorService/ProxyPauseSession",
      "/bossanova.v1.OrchestratorService/ProxyResumeSession",
      "/bossanova.v1.OrchestratorService/ProxyResumeSessionRun",
    ])
    #expect(try Bossanova_V1_ProxyPauseSessionRequest(serializedBytes: requests[0].1).id == "s-pause")
    #expect(try Bossanova_V1_ProxyResumeSessionRequest(serializedBytes: requests[1].1).id == "s-resume")
    #expect(try Bossanova_V1_ProxyResumeSessionRunRequest(serializedBytes: requests[2].1).id == "s-run")
  }

  @Test func mapsRepairPauseAndItsAttentionKey() {
    var proto = Bossanova_V1_Session()
    proto.id = "s"
    proto.isAutomationEnabled = false
    proto.attention.alertKey = "repair-paused"
    #expect(Session(proto).isRepairPaused)
    #expect(Session(proto).attention.alertKey == "repair-paused")
    proto.isAutomationEnabled = true
    #expect(!Session(proto).isRepairPaused)
  }

  @Test func machineInitMapsEncryptionRequiredFromDaemonInfo() {
    var off = Bossanova_V1_DaemonInfo()
    off.daemonID = "d-off"
    off.hostname = "laptop"
    off.online = false
    off.isEncryptionRequired = false
    #expect(Machine(off).isEncryptionRequired == false)

    var on = Bossanova_V1_DaemonInfo()
    on.daemonID = "d-on"
    on.hostname = "studio"
    on.online = true
    on.isEncryptionRequired = true
    #expect(Machine(on).isEncryptionRequired == true)
  }

  @Test func localSurfaceIsExcludedFromAllCloudAndFakeCapabilities() throws {
    let recorder = RecordingHTTPClient()
    let auth = CloudAuth(store: MemoryTokenStore(nil))
    let keyless = CloudBackend(environment: .production, auth: auth, httpClient: recorder)
    let open = CloudBackend(environment: .production, auth: auth, contentGate: .admitsAll, httpClient: recorder)
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolled = CloudBackend(
      environment: .production,
      auth: auth,
      contentGate: .enrolled(DeviceEnrolment(deviceID: keys.deviceID, registryID: "reg-1"), keys: keys),
      httpClient: recorder)

    #expect(!BackendCapabilities.all.contains(.localSurface))
    #expect(!keyless.capabilities.contains(.localSurface))
    #expect(!open.capabilities.contains(.localSurface))
    #expect(!enrolled.capabilities.contains(.localSurface))
    #expect(!FakeBackend().capabilities.contains(.localSurface))
  }

  @Test func machineSettingsMapsEncryptionRequired() async throws {
    var respOn = Bossanova_V1_ProxyGetDaemonSettingsResponse()
    respOn.settings.daemonName = "studio"
    respOn.settings.cloudControl = .full
    respOn.settings.isEncryptionRequired = true
    let onData = try respOn.serializedData()

    var respOff = Bossanova_V1_ProxyGetDaemonSettingsResponse()
    respOff.settings.daemonName = "laptop"
    respOff.settings.cloudControl = .readOnly
    respOff.settings.isEncryptionRequired = false
    let offData = try respOff.serializedData()

    let recorder = RecordingHTTPClient { req in
      let body = req.message.flatMap { try? Bossanova_V1_ProxyGetDaemonSettingsRequest(serializedBytes: $0) }
      let data = body?.daemonID == "d-on" ? onData : offData
      return HTTPResponse(
        code: .ok, headers: ["content-type": ["application/proto"]], message: data, trailers: [:], error: nil,
        tracingInfo: nil)
    }
    let backend = Self.openCloudBackend(httpClient: recorder)

    let onSettings = try await backend.machineSettings(machineID: "d-on")
    #expect(onSettings.isEncryptionRequired == true)
    #expect(onSettings.cloudControl == "Full access")

    let offSettings = try await backend.machineSettings(machineID: "d-off")
    #expect(offSettings.isEncryptionRequired == false)
    #expect(offSettings.cloudControl == "View only")
  }

  @Test func setEncryptionRequiredTrueSendsOnlyTheSwitchAndMapsResponse() async throws {
    var replyOn = Bossanova_V1_ProxyUpdateDaemonSettingsResponse()
    replyOn.settings.daemonName = "studio"
    replyOn.settings.isEncryptionRequired = true
    let onData = try replyOn.serializedData()

    var replyOlderDaemon = Bossanova_V1_ProxyUpdateDaemonSettingsResponse()
    replyOlderDaemon.settings.daemonName = "legacy"
    replyOlderDaemon.settings.isEncryptionRequired = false
    let olderData = try replyOlderDaemon.serializedData()

    let recorder = RecordingHTTPClient { req in
      let body = req.message.flatMap { try? Bossanova_V1_ProxyUpdateDaemonSettingsRequest(serializedBytes: $0) }
      let data = body?.daemonID == "d-legacy" ? olderData : onData
      return HTTPResponse(
        code: .ok, headers: ["content-type": ["application/proto"]], message: data, trailers: [:], error: nil,
        tracingInfo: nil)
    }
    let backend = Self.openCloudBackend(httpClient: recorder)

    let updated = try await backend.setEncryptionRequired(machineID: "d-studio", true)
    #expect(updated.isEncryptionRequired == true)
    #expect(updated.name == "studio")

    let older = try await backend.setEncryptionRequired(machineID: "d-legacy", true)
    #expect(older.isEncryptionRequired == false)
    #expect(older.name == "legacy")

    #expect(recorder.paths == [
      "/bossanova.v1.OrchestratorService/ProxyUpdateDaemonSettings",
      "/bossanova.v1.OrchestratorService/ProxyUpdateDaemonSettings",
    ])

    let rawBody = try #require(recorder.bodies.first.flatMap { $0 })
    let sent = try Bossanova_V1_ProxyUpdateDaemonSettingsRequest(serializedBytes: rawBody)
    #expect(sent.daemonID == "d-studio")
    #expect(sent.hasUpdate)
    let u = sent.update
    #expect(u.hasIsEncryptionRequired)
    #expect(u.isEncryptionRequired == true)
    #expect(!u.hasDaemonName)
    #expect(!u.hasWorktreeBaseDir)
    #expect(!u.hasPollIntervalSeconds)
    #expect(!u.hasShouldDisplayOpenPorts)
    #expect(!u.hasIsNotificationsEnabled)
    #expect(!u.hasDefaultAgent)
    #expect(!u.hasIsAccountRotationEnabled)
    #expect(!u.hasIsProofPagesEnabled)
    #expect(!u.hasIsErrorTrackingEnabled)
    #expect(!u.hasIsEventTracingEnabled)
    #expect(u.agents.isEmpty)
  }

  @Test func setEncryptionRequiredFalseThrowsLocallyWithoutNetwork() async throws {
    let recorder = RecordingHTTPClient()
    let store = CountingTokenStore(Self.validTokens())
    let backend = CloudBackend(
      environment: .production, auth: CloudAuth(store: store), contentGate: .admitsAll, httpClient: recorder)

    do {
      _ = try await backend.setEncryptionRequired(machineID: "d-studio", false)
      Issue.record("expected setEncryptionRequired(false) to throw")
    } catch let error as BackendError {
      #expect(error.message == "Turn encryption off on that computer.")
    }
    #expect(recorder.paths.isEmpty)
    #expect(store.loads == 0)
  }

  @Test func updateMachineSettingsNeverSendsEncryptionRequired() async throws {
    let recorder = RecordingHTTPClient()
    let backend = Self.openCloudBackend(httpClient: recorder)
    let form = MachineSettings(
      name: "studio",
      worktreeBaseDir: "/tmp/wt",
      pollIntervalSeconds: 30,
      defaultAgent: "claude",
      isNotificationsEnabled: true,
      isAccountRotationEnabled: false,
      isProofPagesEnabled: true,
      isErrorTrackingEnabled: true,
      isEventTracingEnabled: false,
      isEncryptionRequired: true)

    try await backend.updateMachineSettings(machineID: "d-studio", form)

    #expect(recorder.paths == ["/bossanova.v1.OrchestratorService/ProxyUpdateDaemonSettings"])
    let rawBody = try #require(recorder.bodies.first.flatMap { $0 })
    let sent = try Bossanova_V1_ProxyUpdateDaemonSettingsRequest(serializedBytes: rawBody)
    #expect(sent.daemonID == "d-studio")
    #expect(!sent.update.hasIsEncryptionRequired)
  }

  @Test func fakeBackendUpdatesAndCustomizesEncryptionRequired() async throws {
    let fake = FakeBackend(.preview)
    let initial = try await fake.machineSettings(machineID: "d-studio")
    #expect(initial.isEncryptionRequired == true)
    let laptopInitial = try await fake.machineSettings(machineID: "d-laptop")
    #expect(laptopInitial.isEncryptionRequired == false)

    let turnedOn = try await fake.setEncryptionRequired(machineID: "d-laptop", true)
    #expect(turnedOn.isEncryptionRequired == true)
    #expect(fake.world.machines.first { $0.id == "d-laptop" }?.isEncryptionRequired == true)
    #expect(fake.calls.contains("encryption d-laptop on"))

    fake.onSetEncryptionRequired { _, _ in
      MachineSettings(name: "legacy", isEncryptionRequired: false)
    }
    let olderReply = try await fake.setEncryptionRequired(machineID: "d-laptop", true)
    #expect(olderReply.isEncryptionRequired == false)
  }

  /// A daemon that seals its scripts sends them empty; saving the other settings must not send
  /// those empty values back, which bossd would store as cleared scripts.
  @Test func savingSealedRepoSettingsLeavesTheScriptsUntouched() async throws {
    func reply(sealed: Bool) throws -> Data {
      var resp = Bossanova_V1_ProxyGetRepoResponse()
      resp.settings.displayName = "web"
      if sealed {
        resp.settings.sealedBody.ciphertext = Data([1, 2, 3])
      } else {
        resp.settings.setupScript = "make setup"
        resp.settings.serveScript = "make serve"
        resp.settings.shouldStackSameCode = true
      }
      return try resp.serializedData()
    }
    let sealedData = try reply(sealed: true)
    let plainData = try reply(sealed: false)
    let recorder = RecordingHTTPClient { req in
      guard req.url.lastPathComponent == "ProxyGetRepo" else { return RecordingHTTPClient.ok() }
      let body = req.message.flatMap { try? Bossanova_V1_ProxyGetRepoRequest(serializedBytes: $0) }
      return RecordingHTTPClient.ok(body?.daemonID == "d-sealed" ? sealedData : plainData)
    }
    let backend = Self.openCloudBackend(httpClient: recorder)
    let repo = Repository(
      id: "r", displayName: "web", originURL: "", machineRepoIDs: ["d-sealed": "r1", "d-plain": "r2"])

    var sealed = try await backend.repoSettings(repo, machineID: "d-sealed")
    #expect(sealed.hasSealedScripts)
    sealed.canAutoMerge = true
    try await backend.updateRepoSettings(repo, machineID: "d-sealed", sealed)

    var plain = try await backend.repoSettings(repo, machineID: "d-plain")
    #expect(!plain.hasSealedScripts)
    plain.serveScript = ""
    // The other computer is too old for the switch, so it is not sent one.
    #expect(sealed.shouldStackSameCode == nil && plain.shouldStackSameCode == true)
    plain.shouldStackSameCode = false
    try await backend.updateRepoSettings(repo, machineID: "d-plain", plain)

    let updates = try recorder.bodies(for: "ProxyUpdateRepo").map {
      try Bossanova_V1_ProxyUpdateRepoRequest(serializedBytes: $0)
    }
    try #require(updates.count == 2)
    #expect(updates[0].canAutoMerge)
    #expect(!updates[0].hasSetupScript)
    #expect(!updates[0].hasServeScript)
    #expect(updates[1].setupScript == "make setup")
    #expect(updates[1].hasServeScript && updates[1].serveScript == "")
    #expect(!updates[0].hasShouldStackSameCode)
    #expect(updates[1].hasShouldStackSameCode && !updates[1].shouldStackSameCode)
  }

  private static func validTokens() -> CloudTokens {
    let payload = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString()
    return CloudTokens(accessToken: "h.\(payload).s", refreshToken: "r", email: "", environment: .production)
  }

  private static func openCloudBackend(httpClient: any HTTPClientInterface) -> CloudBackend {
    CloudBackend(
      environment: .production,
      auth: CloudAuth(store: CountingTokenStore(validTokens())),
      contentGate: .admitsAll,
      httpClient: httpClient)
  }
}
