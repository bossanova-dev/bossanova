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

@Suite struct CloudContentGateTests {
  @Test func admitsHeaderReadsAndAccountRPCsAndRefusesMachineContentByDefault() {
    let gate = CloudContentGate.keyless

    for procedure in ["ProxyListSessions", "ProxyGetSession", "ProxyListReposAggregated"] {
      #expect(gate.admits(procedure: procedure), "expected \(procedure) to be admitted")
    }

    for procedure in [
      "ListDaemons",
      "ListOrganizations",
      "GetOrganizationBilling",
      "ListAPITokens",
      "ListFavorites",
      "ListSavedViews",
      "GetAccountPreferences",
    ] {
      #expect(gate.admits(procedure: procedure), "expected \(procedure) to be admitted")
    }

    for procedure in [
      "IssueAttachToken",
      "MintProofViewLink",
      "GetProofPageKey",
      "SnoozeSession",
      "UnsnoozeSession",
      "ListSyncedAgentAccounts",
      "UpdateSyncedAgentAccount",
      "LinkSyncedAgentAccounts",
      "SeparateSyncedAgentAccounts",
    ] {
      #expect(!gate.admits(procedure: procedure), "expected \(procedure) to be refused")
    }

    for procedure in [
      "ProxyGetChatTranscript",
      "ProxySendChatMessage",
      "ProxyStreamChats",
      "ProxyUpdateSession",
      "ProxyArchiveSession",
      "ProxyAnswerChatQuestion",
      "ProxyCreateSession",
    ] {
      #expect(!gate.admits(procedure: procedure), "expected \(procedure) to be refused")
    }

    #expect(!gate.admits(procedure: "ProxySomethingNew"))
  }

  @Test func keylessBackendRefusesMachineContentBeforeAuthOrNetwork() async throws {
    let recorder = RecordingHTTPClient()
    let store = CountingTokenStore(validTokens())
    let backend = CloudBackend(
      environment: .production, auth: CloudAuth(store: store), httpClient: recorder)

    await #expect(throws: BackendError.deviceNotVerified) {
      _ = try await backend.transcript(sessionID: "s1", chatID: "c1")
    }
    await #expect(throws: BackendError.deviceNotVerified) {
      _ = try await backend.sendMessage(sessionID: "s1", chatID: "c1", text: "hello")
    }
    await #expect(throws: BackendError.deviceNotVerified) {
      try await backend.renameSession(id: "s1", title: "new")
    }
    await #expect(throws: BackendError.deviceNotVerified) {
      try await backend.archiveSession(id: "s1")
    }
    await #expect(throws: BackendError.deviceNotVerified) {
      try await backend.answerQuestion(sessionID: "s1", chatID: "c1", questionID: "q1", answer: .text("yes"))
    }
    await #expect(throws: BackendError.deviceNotVerified) {
      try await backend.snoozeSession(id: "s1")
    }
    await #expect(throws: BackendError.deviceNotVerified) {
      try await backend.unsnoozeSession(id: "s1")
    }
    await #expect(throws: BackendError.deviceNotVerified) {
      _ = try await backend.syncedAgentAccounts()
    }
    await #expect(throws: BackendError.deviceNotVerified) {
      _ = try await backend.updateSyncedAgentAccount(
        SyncedAgentAccount(id: "sa1", provider: "claude", label: "work"),
        SyncedAccountEdit(status: "active", priority: 1, scope: SyncedAgentAccount.allDaemons, selected: []))
    }
    await #expect(throws: BackendError.deviceNotVerified) {
      try await backend.linkSyncedAgentAccounts(keepID: "sa1", mergeID: "sa2")
    }
    await #expect(throws: BackendError.deviceNotVerified) {
      try await backend.separateSyncedAgentAccounts(firstID: "sa1", secondID: "sa2")
    }

    #expect(recorder.paths.isEmpty)
    #expect(store.loads == 0)
  }

  @Test func keylessBackendRefusesChatStreamBeforeAuthOrNetwork() async {
    let recorder = RecordingHTTPClient()
    let store = CountingTokenStore(validTokens())
    let backend = CloudBackend(
      environment: .production, auth: CloudAuth(store: store), httpClient: recorder)

    await #expect(throws: BackendError.deviceNotVerified) {
      for try await _ in backend.chats(sessionID: "s1") {}
    }

    #expect(recorder.paths.isEmpty)
    #expect(store.loads == 0)
  }

  @Test func keylessBackendAdmitsSessionsAndMachines() async throws {
    let recorder = RecordingHTTPClient()
    let store = CountingTokenStore(validTokens())
    let backend = CloudBackend(
      environment: .production, auth: CloudAuth(store: store), httpClient: recorder)

    _ = try await backend.sessions()
    _ = try await backend.machines()

    #expect(recorder.paths == [
      "/bossanova.v1.OrchestratorService/ProxyListSessions",
      "/bossanova.v1.OrchestratorService/ListDaemons",
    ])
    #expect(store.loads == 2)
  }

  @Test func keylessBackendHidesMachineContentCapabilitiesAndChannels() {
    let recorder = RecordingHTTPClient()
    let backend = CloudBackend(
      environment: .production, auth: CloudAuth(store: MemoryTokenStore(nil)), httpClient: recorder)

    #expect(!backend.capabilities.contains(.machineContent))
    #expect(!backend.capabilities.contains(.chatUploads))
    #expect(!backend.capabilities.contains(.sessionActions))
    #expect(backend.terminalChannel(sessionID: "s1", chatID: "c1", daemonID: "d1") == nil)
    #expect(backend.uploadChannel(sessionID: "s1", chatID: "c1") == nil)

    let open = CloudBackend(
      environment: .production, auth: CloudAuth(store: MemoryTokenStore(nil)), contentGate: .admitsAll,
      httpClient: recorder)
    #expect(open.capabilities.contains(.machineContent))
    #expect(open.capabilities.contains(.chatUploads))
    #expect(open.capabilities.contains(.sessionActions))
    #expect(open.terminalChannel(sessionID: "s1", chatID: "c1", daemonID: "d1") == nil)
    #expect(open.uploadChannel(sessionID: "s1", chatID: "c1") != nil)
  }

  @Test func bothKeylessAndEnrolledGatesAdmitJoinAndRosterProceduresAndRefuseContent() async throws {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    let enrolled = CloudContentGate.enrolled(enrolment, keys: keys)

    #expect(CloudContentGate.keyless.enrolment == nil)
    #expect(CloudContentGate.keyless.deviceKeys == nil)
    #expect(enrolled.enrolment == enrolment)
    #expect(enrolled.deviceKeys?.deviceID == keys.deviceID)

    let enrolmentProcedures = [
      "CreateDeviceJoinRequest",
      "GetDeviceJoinRequest",
      "RespondDeviceJoinRequest",
      "ListDeviceRoster",
    ]
    let refusedProcedures = [
      "ProxyGetChatTranscript",
      "IssueAttachToken",
    ]

    for gate in [CloudContentGate.keyless, enrolled] {
      for procedure in enrolmentProcedures {
        #expect(gate.admits(procedure: procedure), "expected \(procedure) to be admitted")
      }
      for procedure in refusedProcedures {
        #expect(!gate.admits(procedure: procedure), "expected \(procedure) to be refused")
      }
    }

    let recorder = RecordingHTTPClient()
    let store = CountingTokenStore(validTokens())
    let backend = CloudBackend(
      environment: .production, auth: CloudAuth(store: store), contentGate: enrolled, httpClient: recorder)

    #expect(backend.contentGate == enrolled)
    #expect(backend.capabilities.contains(.sessionActions))
    #expect(!backend.capabilities.contains(.machineContent))
    #expect(!backend.capabilities.contains(.chatUploads))
    #expect(backend.terminalChannel(sessionID: "s1", chatID: "c1", daemonID: "d1") == nil)
    #expect(backend.uploadChannel(sessionID: "s1", chatID: "c1") == nil)

    _ = try await backend.createDeviceJoinRequest(requesterPayload: Data("payload".utf8))
    _ = try await backend.getDeviceJoinRequest(id: "req-1")
    _ = try await backend.respondDeviceJoinRequest(id: "req-1", requesterNonce: Data(repeating: 0xAA, count: 32))
    _ = try await backend.listDeviceRoster(sinceSeq: 0)

    #expect(recorder.paths == [
      "/bossanova.v1.OrchestratorService/CreateDeviceJoinRequest",
      "/bossanova.v1.OrchestratorService/GetDeviceJoinRequest",
      "/bossanova.v1.OrchestratorService/RespondDeviceJoinRequest",
      "/bossanova.v1.OrchestratorService/ListDeviceRoster",
    ])

    await #expect(throws: BackendError.deviceNotVerified) {
      _ = try await backend.transcript(sessionID: "s1", chatID: "c1")
    }
    await #expect(throws: BackendError.deviceNotVerified) {
      _ = try await backend.sendMessage(sessionID: "s1", chatID: "c1", text: "hi")
    }
  }

  @Test func enrolledGateAdmitsExactlySessionActionsAndKeylessRefusesThem() throws {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    let enrolled = CloudContentGate.enrolled(enrolment, keys: keys)
    let keyless = CloudContentGate.keyless

    let sessionActions = [
      "ProxyUpdateSession",
      "ProxyArchiveSession",
      "ProxyOperatorMergeSession",
      "ProxyPauseSession",
      "ProxyResumeSession",
      "ProxyResumeSessionRun",
      "ProxySetSessionLabels",
      "ProxyCreateSessionLabel",
      "ProxyListSessionLabels",
      "SnoozeSession",
      "UnsnoozeSession",
    ]
    for procedure in sessionActions {
      #expect(enrolled.admits(procedure: procedure), "expected enrolled gate to admit \(procedure)")
      #expect(!keyless.admits(procedure: procedure), "expected keyless gate to refuse \(procedure)")
    }

    let stillRefused = [
      "ProxySendChatMessage",
      "ProxyGetChatTranscript",
      "ProxyStreamChats",
      "IssueAttachToken",
      "MintProofViewLink",
      "GetProofPageKey",
      "ListSyncedAgentAccounts",
      "UpdateSyncedAgentAccount",
      "LinkSyncedAgentAccounts",
      "SeparateSyncedAgentAccounts",
      "ProxyAnswerChatQuestion",
      "ProxyCreateSession",
      "ProxySomethingNew",
    ]
    for procedure in stillRefused {
      #expect(!enrolled.admits(procedure: procedure), "expected enrolled gate to refuse \(procedure)")
    }
  }

  @Test func enrolledBackendSignsRenameWithViewerCommandAndSnoozeWithDeviceHeadersOnly() async throws {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    let getSessionBody = try Self.sessionResponseData(sessionID: "sess_1", daemonID: "dmn_alpha")
    let recorder = RecordingHTTPClient { req in
      if req.url.lastPathComponent == "ProxyGetSession" {
        return Self.okResponse(getSessionBody)
      }
      return Self.okResponse()
    }
    let backend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: CountingTokenStore(validTokens())),
      contentGate: .enrolled(enrolment, keys: keys),
      httpClient: recorder
    )

    try await backend.renameSession(id: "sess_1", title: "Renamed")
    try await backend.snoozeSession(id: "sess_1")

    let requests = recorder.requests
    #expect(requests.map(\.url.path) == [
      "/bossanova.v1.OrchestratorService/ProxyGetSession",
      "/bossanova.v1.OrchestratorService/ProxyUpdateSession",
      "/bossanova.v1.OrchestratorService/SnoozeSession",
    ])

    for req in requests {
      Self.expectDeviceHeadersPresent(req)
    }

    #expect(requests[0].headers[ViewerCommand.headerName] == nil)
    #expect(requests[2].headers[ViewerCommand.headerName] == nil)

    let statement = try Self.verifyViewerCommandHeader(requests[1], keys: keys)
    #expect(statement.daemonID == "dmn_alpha")
    #expect(statement.viewerDeviceID == keys.deviceID)
    var expectedReq = Bossanova_V1_ProxyUpdateSessionRequest()
    expectedReq.id = "sess_1"
    expectedReq.title = "Renamed"
    #expect(statement.command == ViewerCommand.updateSession(expectedReq))
  }

  @Test func enrolledBackendSignsAllSessionActionCommands() async throws {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    let getSessionBody = try Self.sessionResponseData(sessionID: "sess_9", daemonID: "dmn_beta")
    let recorder = RecordingHTTPClient { req in
      if req.url.lastPathComponent == "ProxyGetSession" {
        return Self.okResponse(getSessionBody)
      }
      return Self.okResponse()
    }
    let backend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: CountingTokenStore(validTokens())),
      contentGate: .enrolled(enrolment, keys: keys),
      httpClient: recorder
    )

    try await backend.setOrchestrator(id: "sess_9", on: true)
    try await backend.archiveSession(id: "sess_9")
    _ = try await backend.merge(
      MergeRequest(sessionID: "sess_9", pr: nil, expectedHeadSHA: "abc123", shouldApprove: true, waives: ["ci"]))
    try await backend.pauseSession(id: "sess_9")
    try await backend.resumeSession(id: "sess_9")
    try await backend.resumeSessionRun(id: "sess_9")
    try await backend.setLabels(sessionID: "sess_9", labelIDs: ["l1", "l2"])
    _ = try await backend.createLabel(machineID: "dmn_direct", name: "bug", color: "#ff0000")

    let requests = recorder.requests
    #expect(requests.count == 15)

    let signedActions = requests.filter { $0.url.lastPathComponent != "ProxyGetSession" }
    #expect(signedActions.map(\.url.lastPathComponent) == [
      "ProxyUpdateSession",
      "ProxyArchiveSession",
      "ProxyOperatorMergeSession",
      "ProxyPauseSession",
      "ProxyResumeSession",
      "ProxyResumeSessionRun",
      "ProxySetSessionLabels",
      "ProxyCreateSessionLabel",
    ])

    for (idx, req) in signedActions.enumerated() {
      Self.expectDeviceHeadersPresent(req)
      let statement = try Self.verifyViewerCommandHeader(req, keys: keys)
      let expectedDaemon = idx == signedActions.count - 1 ? "dmn_direct" : "dmn_beta"
      #expect(statement.daemonID == expectedDaemon)
      #expect(statement.viewerDeviceID == keys.deviceID)
    }
  }

  @Test func orphanArchiveSucceedsWithoutViewerCommandOnNotFoundWhileRenameThrows() async throws {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    let recorder = RecordingHTTPClient { req in
      if req.url.lastPathComponent == "ProxyGetSession" {
        return HTTPResponse(
          code: .notFound, headers: [:], message: nil, trailers: [:],
          error: ConnectError(code: .notFound, message: "session not found"), tracingInfo: nil)
      }
      return Self.okResponse()
    }
    let backend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: CountingTokenStore(validTokens())),
      contentGate: .enrolled(enrolment, keys: keys),
      httpClient: recorder
    )

    try await backend.archiveSession(id: "sess_orphan")

    #expect(recorder.paths == [
      "/bossanova.v1.OrchestratorService/ProxyGetSession",
      "/bossanova.v1.OrchestratorService/ProxyArchiveSession",
    ])
    let archiveReq = recorder.requests[1]
    Self.expectDeviceHeadersPresent(archiveReq)
    #expect(archiveReq.headers[ViewerCommand.headerName] == nil)

    do {
      try await backend.renameSession(id: "sess_orphan", title: "nope")
      Issue.record("expected renameSession to throw on NotFound")
    } catch let error as BackendError {
      #expect(error.kind == .notFound)
    }
    #expect(recorder.paths == [
      "/bossanova.v1.OrchestratorService/ProxyGetSession",
      "/bossanova.v1.OrchestratorService/ProxyArchiveSession",
      "/bossanova.v1.OrchestratorService/ProxyGetSession",
    ])
  }

  @Test func orphanArchiveSucceedsWithoutViewerCommandOnEmptyDaemonIDWhileRenameThrows() async throws {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    let emptyDaemonBody = try Self.sessionResponseData(sessionID: "sess_empty_daemon", daemonID: "")
    let recorder = RecordingHTTPClient { req in
      if req.url.lastPathComponent == "ProxyGetSession" {
        return Self.okResponse(emptyDaemonBody)
      }
      return Self.okResponse()
    }
    let backend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: CountingTokenStore(validTokens())),
      contentGate: .enrolled(enrolment, keys: keys),
      httpClient: recorder
    )

    try await backend.archiveSession(id: "sess_empty_daemon")

    #expect(recorder.paths == [
      "/bossanova.v1.OrchestratorService/ProxyGetSession",
      "/bossanova.v1.OrchestratorService/ProxyArchiveSession",
    ])
    let archiveReq = recorder.requests[1]
    Self.expectDeviceHeadersPresent(archiveReq)
    #expect(archiveReq.headers[ViewerCommand.headerName] == nil)

    do {
      try await backend.renameSession(id: "sess_empty_daemon", title: "nope")
      Issue.record("expected renameSession to throw when daemonID is empty")
    } catch let error as BackendError {
      #expect(error.kind == .notFound)
    }
    #expect(recorder.paths == [
      "/bossanova.v1.OrchestratorService/ProxyGetSession",
      "/bossanova.v1.OrchestratorService/ProxyArchiveSession",
      "/bossanova.v1.OrchestratorService/ProxyGetSession",
    ])
  }

  @Test func enrolledBackendCapabilitiesIncludeSessionActionsWithoutMachineContent() throws {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    let recorder = RecordingHTTPClient()
    let backend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: MemoryTokenStore(nil)),
      contentGate: .enrolled(enrolment, keys: keys),
      httpClient: recorder
    )

    #expect(backend.capabilities.contains(.sessionActions))
    #expect(!backend.capabilities.contains(.machineContent))
    #expect(!backend.capabilities.contains(.chatUploads))
  }

  @Test func enrolledGateWithMismatchedDeviceKeysFallsBackToKeyless() throws {
    let keysA = try MemoryDeviceKeyStore().loadOrCreate()
    let keysB = try MemoryDeviceKeyStore().loadOrCreate()
    #expect(keysA.deviceID != keysB.deviceID)
    let enrolment = DeviceEnrolment(deviceID: keysA.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    let gate = CloudContentGate.enrolled(enrolment, keys: keysB)

    #expect(gate == .keyless)
    #expect(gate.enrolment == nil)
    #expect(gate.deviceKeys == nil)
    #expect(!gate.admitsSessionActions)
  }

  @Test func deviceNotVerifiedMessagePointsToEnrolSettings() {
    #expect(BackendError.deviceNotVerified.message.contains("Settings → Security & access → Enrol this Mac"))
  }

  @Test func enrolledGateAdmitsOnlyEnrolledEditorAndViewerAttachTokens() throws {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "reg-1")
    let enrolled = CloudContentGate.enrolled(enrolment, keys: keys)

    #expect(!enrolled.admits(procedure: "IssueAttachToken"))
    #expect(enrolled.admits(attachToken: attachTokenRequest(scope: .editor, viewerDeviceID: keys.deviceID)))
    #expect(enrolled.admits(attachToken: attachTokenRequest(scope: .viewer, viewerDeviceID: keys.deviceID)))

    #expect(!enrolled.admits(attachToken: attachTokenRequest(scope: .editor, viewerDeviceID: "")))
    #expect(!enrolled.admits(attachToken: attachTokenRequest(scope: .editor, viewerDeviceID: "dev_other")))
    #expect(!enrolled.admits(attachToken: attachTokenRequest(scope: .viewer, viewerDeviceID: "")))
    #expect(!enrolled.admits(attachToken: attachTokenRequest(scope: .viewer, viewerDeviceID: "dev_other")))
    #expect(!enrolled.admits(attachToken: attachTokenRequest(scope: .upload, viewerDeviceID: keys.deviceID)))
    #expect(!enrolled.admits(attachToken: attachTokenRequest(scope: .upload, viewerDeviceID: "")))
    #expect(!enrolled.admits(attachToken: attachTokenRequest(scope: .unspecified, viewerDeviceID: keys.deviceID)))

    let emptyEnrolled = CloudContentGate.enrolled(DeviceEnrolment(deviceID: "", registryID: "reg-1"), keys: keys)
    #expect(!emptyEnrolled.admits(attachToken: attachTokenRequest(scope: .editor, viewerDeviceID: "")))

    #expect(!CloudContentGate.keyless.admits(attachToken: attachTokenRequest(scope: .editor, viewerDeviceID: keys.deviceID)))
    #expect(!CloudContentGate.keyless.admits(attachToken: attachTokenRequest(scope: .viewer, viewerDeviceID: keys.deviceID)))
  }

  @Test func enrolledInterceptorAdmitsEnrolledEditorAndViewerAttachTokensToNetwork() async throws {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "reg-1")
    let recorder = RecordingHTTPClient()
    let store = CountingTokenStore(validTokens())
    let backend = CloudBackend(
      environment: .production, auth: CloudAuth(store: store), contentGate: .enrolled(enrolment, keys: keys), httpClient: recorder)

    let editorReq = attachTokenRequest(scope: .editor, viewerDeviceID: keys.deviceID)
    let viewerReq = attachTokenRequest(scope: .viewer, viewerDeviceID: keys.deviceID)

    _ = try CloudBackend.result(await backend.client.issueAttachToken(request: editorReq, headers: [:]))
    _ = try CloudBackend.result(await backend.client.issueAttachToken(request: viewerReq, headers: [:]))

    #expect(recorder.paths == [
      "/bossanova.v1.OrchestratorService/IssueAttachToken",
      "/bossanova.v1.OrchestratorService/IssueAttachToken",
    ])
    #expect(store.loads == 2)
    let editorBody = try #require(recorder.bodies.first.flatMap { $0 })
    let decodedEditor = try Bossanova_V1_IssueAttachTokenRequest(serializedBytes: editorBody)
    #expect(decodedEditor == editorReq)
    let viewerBody = try #require(recorder.bodies.dropFirst().first.flatMap { $0 })
    let decodedViewer = try Bossanova_V1_IssueAttachTokenRequest(serializedBytes: viewerBody)
    #expect(decodedViewer == viewerReq)
  }

  @Test func interceptorRefusesDisallowedAttachTokensBeforeAuthOrNetwork() async throws {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "reg-1")
    let enrolledRecorder = RecordingHTTPClient()
    let enrolledStore = CountingTokenStore(validTokens())
    let enrolledBackend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: enrolledStore),
      contentGate: .enrolled(enrolment, keys: keys),
      httpClient: enrolledRecorder
    )

    let refusedForEnrolled = [
      attachTokenRequest(scope: .editor, viewerDeviceID: ""),
      attachTokenRequest(scope: .editor, viewerDeviceID: "dev_other"),
      attachTokenRequest(scope: .upload, viewerDeviceID: ""),
      attachTokenRequest(scope: .upload, viewerDeviceID: keys.deviceID),
      attachTokenRequest(scope: .unspecified, viewerDeviceID: keys.deviceID),
    ]
    for req in refusedForEnrolled {
      await #expect(throws: BackendError.deviceNotVerified) {
        _ = try CloudBackend.result(await enrolledBackend.client.issueAttachToken(request: req, headers: [:]))
      }
    }
    #expect(enrolledRecorder.paths.isEmpty)
    #expect(enrolledStore.loads == 0)
    #expect(enrolledBackend.uploadChannel(sessionID: "s1", chatID: "c1") == nil)
    #expect(!enrolledBackend.capabilities.contains(.chatUploads))

    let emptyDeviceRecorder = RecordingHTTPClient()
    let emptyDeviceStore = CountingTokenStore(validTokens())
    let emptyDeviceBackend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: emptyDeviceStore),
      contentGate: .enrolled(DeviceEnrolment(deviceID: "", registryID: "reg-1"), keys: keys),
      httpClient: emptyDeviceRecorder
    )
    await #expect(throws: BackendError.deviceNotVerified) {
      _ = try CloudBackend.result(
        await emptyDeviceBackend.client.issueAttachToken(
          request: attachTokenRequest(scope: .editor, viewerDeviceID: ""), headers: [:]))
    }
    #expect(emptyDeviceRecorder.paths.isEmpty)
    #expect(emptyDeviceStore.loads == 0)

    let keylessRecorder = RecordingHTTPClient()
    let keylessStore = CountingTokenStore(validTokens())
    let keylessBackend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: keylessStore),
      contentGate: .keyless,
      httpClient: keylessRecorder
    )
    await #expect(throws: BackendError.deviceNotVerified) {
      _ = try CloudBackend.result(
        await keylessBackend.client.issueAttachToken(
          request: attachTokenRequest(scope: .editor, viewerDeviceID: keys.deviceID), headers: [:]))
    }
    #expect(keylessRecorder.paths.isEmpty)
    #expect(keylessStore.loads == 0)
  }

  @Test func cloudBackendTerminalChannelRequiresEnrolledGateAndMatchingCustody() throws {
    let recorder = RecordingHTTPClient()
    let auth = CloudAuth(store: MemoryTokenStore(nil))
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "reg-1")
    let matchingCustody = StubSealedAttachCustody(viewerDeviceID: keys.deviceID)
    let otherCustody = StubSealedAttachCustody(viewerDeviceID: "dev_other")

    let keylessWithCustody = CloudBackend(
      environment: .production, auth: auth, contentGate: .keyless,
      sealedAttachCustody: matchingCustody, httpClient: recorder)
    #expect(keylessWithCustody.terminalChannel(sessionID: "s1", chatID: "c1", daemonID: "d1") == nil)

    let admitsAllWithCustody = CloudBackend(
      environment: .production, auth: auth, contentGate: .admitsAll,
      sealedAttachCustody: matchingCustody, httpClient: recorder)
    #expect(admitsAllWithCustody.terminalChannel(sessionID: "s1", chatID: "c1", daemonID: "d1") == nil)

    let enrolledNoCustody = CloudBackend(
      environment: .production, auth: auth, contentGate: .enrolled(enrolment, keys: keys), httpClient: recorder)
    #expect(enrolledNoCustody.terminalChannel(sessionID: "s1", chatID: "c1", daemonID: "d1") == nil)

    let enrolledWrongCustody = CloudBackend(
      environment: .production, auth: auth, contentGate: .enrolled(enrolment, keys: keys),
      sealedAttachCustody: otherCustody, httpClient: recorder)
    #expect(enrolledWrongCustody.terminalChannel(sessionID: "s1", chatID: "c1", daemonID: "d1") == nil)

    let emptyDevice = CloudBackend(
      environment: .production, auth: auth,
      contentGate: .enrolled(DeviceEnrolment(deviceID: "", registryID: "reg-1"), keys: keys),
      sealedAttachCustody: StubSealedAttachCustody(viewerDeviceID: ""),
      httpClient: recorder)
    #expect(emptyDevice.terminalChannel(sessionID: "s1", chatID: "c1", daemonID: "d1") == nil)

    let enrolledMatching = CloudBackend(
      environment: .production, auth: auth, contentGate: .enrolled(enrolment, keys: keys),
      sealedAttachCustody: matchingCustody, httpClient: recorder)
    #expect(enrolledMatching.terminalChannel(sessionID: "s1", chatID: "c1", daemonID: "d1") != nil)
    #expect(enrolledMatching.uploadChannel(sessionID: "s1", chatID: "c1") == nil)
    #expect(!enrolledMatching.capabilities.contains(.chatUploads))
  }

  private func attachTokenRequest(
    scope: Bossanova_V1_AttachScope,
    viewerDeviceID: String
  ) -> Bossanova_V1_IssueAttachTokenRequest {
    var req = Bossanova_V1_IssueAttachTokenRequest()
    req.sessionID = "s1"
    req.chatID = "c1"
    req.scope = scope
    req.viewerDeviceID = viewerDeviceID
    return req
  }

  private func validTokens() -> CloudTokens {
    let payload = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString()
    return CloudTokens(accessToken: "h.\(payload).s", refreshToken: "r", email: "", environment: .production)
  }

  private static func sessionResponseData(sessionID: String, daemonID: String) throws -> Data {
    var response = Bossanova_V1_ProxyGetSessionResponse()
    response.session.id = sessionID
    response.session.daemonID = daemonID
    return try response.serializedData()
  }

  private static func okResponse(_ data: Data = Data()) -> HTTPResponse {
    HTTPResponse(
      code: .ok, headers: ["content-type": ["application/proto"]], message: data, trailers: [:], error: nil,
      tracingInfo: nil)
  }

  private static func expectDeviceHeadersPresent(_ request: HTTPRequest<Data?>) {
    #expect(request.headers[DeviceSignature.headerDeviceID]?.first != nil)
    #expect(request.headers[DeviceSignature.headerSignedAt]?.first != nil)
    #expect(request.headers[DeviceSignature.headerNonce]?.first != nil)
    #expect(request.headers[DeviceSignature.headerSignature]?.first != nil)
  }

  private static func verifyViewerCommandHeader(
    _ request: HTTPRequest<Data?>, keys: DeviceKeys
  ) throws -> Bossanova_V1_ViewerCommandStatement {
    let headerValue = try #require(request.headers[ViewerCommand.headerName]?.first)
    var base64 = headerValue
      .replacingOccurrences(of: "-", with: "+")
      .replacingOccurrences(of: "_", with: "/")
    let remainder = base64.count % 4
    if remainder != 0 {
      base64 += String(repeating: "=", count: 4 - remainder)
    }
    let wire = try #require(Data(base64Encoded: base64))
    let envelope = try Bossanova_V1_ViewerCommandSignature(serializedBytes: wire)
    var signingInput = Data(ViewerCommand.signingDomain.utf8)
    signingInput.append(envelope.statement)
    let publicKey = try Curve25519.Signing.PublicKey(rawRepresentation: keys.signingPublicKey)
    #expect(publicKey.isValidSignature(envelope.signature, for: signingInput))
    return try Bossanova_V1_ViewerCommandStatement(serializedBytes: envelope.statement)
  }
}

private struct StubSealedAttachCustody: SealedAttachCustody {
  let viewerDeviceID: String

  func viewerKey() throws -> Curve25519.KeyAgreement.PrivateKey {
    Curve25519.KeyAgreement.PrivateKey()
  }

  func daemonIdentity(daemonID: String) async throws -> Curve25519.Signing.PublicKey {
    Curve25519.Signing.PrivateKey().publicKey
  }
}

private final class RecordingHTTPClient: HTTPClientInterface, Sendable {
  private let recorded = Mutex<[HTTPRequest<Data?>]>([])
  private let responder: @Sendable (HTTPRequest<Data?>) -> HTTPResponse

  init(
    responder: @escaping @Sendable (HTTPRequest<Data?>) -> HTTPResponse = { _ in
      HTTPResponse(
        code: .ok, headers: ["content-type": ["application/proto"]], message: Data(), trailers: [:], error: nil,
        tracingInfo: nil)
    }
  ) {
    self.responder = responder
  }

  var requests: [HTTPRequest<Data?>] { recorded.withLock { $0 } }
  var paths: [String] { recorded.withLock { $0.map(\.url.path) } }
  var bodies: [Data?] { recorded.withLock { $0.map(\.message) } }

  @discardableResult
  func unary(
    request: HTTPRequest<Data?>,
    onMetrics: @escaping @Sendable (HTTPMetrics) -> Void,
    onResponse: @escaping @Sendable (HTTPResponse) -> Void
  ) -> Cancelable {
    recorded.withLock { $0.append(request) }
    onResponse(responder(request))
    return Cancelable {}
  }

  func stream(
    request: HTTPRequest<Data?>,
    responseCallbacks: ResponseCallbacks
  ) -> RequestCallbacks<Data> {
    recorded.withLock { $0.append(request) }
    responseCallbacks.receiveClose(.ok, [:], nil)
    return RequestCallbacks(cancel: {}, sendData: { _ in }, sendClose: {})
  }
}

private final class CountingTokenStore: TokenStore, Sendable {
  private struct State {
    var tokens: CloudTokens?
    var loads = 0
  }

  private let state: Mutex<State>

  init(_ tokens: CloudTokens?) {
    state = Mutex(State(tokens: tokens))
  }

  var loads: Int { state.withLock { $0.loads } }

  func load() -> CloudTokens? {
    state.withLock { s in
      s.loads += 1
      return s.tokens
    }
  }

  func save(_ tokens: CloudTokens?) throws {
    state.withLock { $0.tokens = tokens }
  }
}
