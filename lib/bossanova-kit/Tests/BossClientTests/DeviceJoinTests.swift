import BossCrypto
import Dependencies
import DependenciesTestSupport
import Foundation
#if canImport(Security)
import Security
#endif
import Synchronization
import Testing

@testable import BossClient

private final class RecordingJoinTransport: DeviceJoinTransport, Sendable {
  enum Call: Sendable, Equatable {
    case create(payload: Data)
    case get(id: String)
    case respond(id: String, requesterNonce: Data)
  }

  private struct State {
    var calls: [Call] = []
    var onCreate: (@Sendable (Data) throws -> DeviceJoinRequestRecord?)?
    var onGet: (@Sendable (String) throws -> DeviceJoinRequestRecord?)?
    var onRespond: (@Sendable (String, Data) throws -> DeviceJoinRequestRecord?)?
  }

  private let state: Mutex<State>

  init(
    onCreate: (@Sendable (Data) throws -> DeviceJoinRequestRecord?)? = nil,
    onGet: (@Sendable (String) throws -> DeviceJoinRequestRecord?)? = nil,
    onRespond: (@Sendable (String, Data) throws -> DeviceJoinRequestRecord?)? = nil
  ) {
    self.state = Mutex(State(onCreate: onCreate, onGet: onGet, onRespond: onRespond))
  }

  var calls: [Call] { state.withLock { $0.calls } }

  func setHandlers(
    onCreate: (@Sendable (Data) throws -> DeviceJoinRequestRecord?)? = nil,
    onGet: (@Sendable (String) throws -> DeviceJoinRequestRecord?)? = nil,
    onRespond: (@Sendable (String, Data) throws -> DeviceJoinRequestRecord?)? = nil
  ) {
    state.withLock { state in
      if let onCreate { state.onCreate = onCreate }
      if let onGet { state.onGet = onGet }
      if let onRespond { state.onRespond = onRespond }
    }
  }

  func createDeviceJoinRequest(requesterPayload: Data) async throws -> DeviceJoinRequestRecord? {
    let handler = state.withLock { state -> (@Sendable (Data) throws -> DeviceJoinRequestRecord?)? in
      state.calls.append(.create(payload: requesterPayload))
      return state.onCreate
    }
    return try handler?(requesterPayload)
  }

  func getDeviceJoinRequest(id: String) async throws -> DeviceJoinRequestRecord? {
    let handler = state.withLock { state -> (@Sendable (String) throws -> DeviceJoinRequestRecord?)? in
      state.calls.append(.get(id: id))
      return state.onGet
    }
    return try handler?(id)
  }

  func respondDeviceJoinRequest(id: String, requesterNonce: Data) async throws -> DeviceJoinRequestRecord? {
    let handler = state.withLock { state -> (@Sendable (String, Data) throws -> DeviceJoinRequestRecord?)? in
      state.calls.append(.respond(id: id, requesterNonce: requesterNonce))
      return state.onRespond
    }
    return try handler?(id, requesterNonce)
  }
}

private enum TestFixtures {
  static let baseDate = Date(timeIntervalSince1970: 1_800_000_000)
  static let approverSigningPub = Data(repeating: 0x11, count: 32)
  static let otherApproverSigningPub = Data(repeating: 0x22, count: 32)
  static let requesterSigningPub = Data(repeating: 0x33, count: 32)
  static let requesterSealingPub = Data(repeating: 0x44, count: 32)
  static let nonceA = Data(repeating: 0xAA, count: 32)
  static let otherNonceA = Data(repeating: 0xAB, count: 32)
  static let nonceB = Data(repeating: 0xBB, count: 32)

  static func makeRequester(
    requestID: String = "01234567-89ab-cdef-0123-456789abcdef",
    nonce: Data = nonceB
  ) throws -> DeviceJoinRequester {
    let payload = DeviceJoinPayload(
      requestID: requestID,
      deviceKind: .browser,
      signingPub: requesterSigningPub,
      sealingPub: requesterSealingPub,
      label: "Bossanova for Mac on Studio"
    )
    return try DeviceJoinRequester(payload: payload, randomNonce: { nonce })
  }

  static func record(
    for requester: DeviceJoinRequester,
    state: DeviceJoinRequestState,
    expiresAt: Date? = baseDate.addingTimeInterval(600),
    approverCommit: Data = Data(),
    approverSigningPublicKey: Data = Data(),
    requesterNonce: Data = Data(),
    approverNonce: Data = Data()
  ) -> DeviceJoinRequestRecord {
    DeviceJoinRequestRecord(
      id: requester.requestID,
      requesterPayload: Data(requester.encodedPayload.utf8),
      approverCommit: approverCommit,
      approverSigningPublicKey: approverSigningPublicKey,
      requesterNonce: requesterNonce,
      approverNonce: approverNonce,
      state: state,
      expiresAt: expiresAt
    )
  }
}

@Suite struct DeviceJoinRequesterTests {
  @Test func keysInitializerUsesLowercasedUUIDBrowserKindAnd64ScalarLabel() throws {
    let fixedUUID = UUID(uuidString: "A1B2C3D4-E5F6-4789-ABCD-EF0123456789")!
    let keys = try MemoryDeviceKeyStore().loadOrCreate()

    let requester = try withDependencies {
      $0.uuid = .constant(fixedUUID)
      $0.continuousClock = TestClock()
      $0.date = .constant(TestFixtures.baseDate)
    } operation: {
      try DeviceJoinRequester(keys: keys, label: "Bossanova for Mac on " + String(repeating: "a", count: 80))
    }

    #expect(requester.requestID == fixedUUID.uuidString.lowercased())
    #expect(requester.payload.deviceKind == .browser)
    #expect(requester.payload.signingPub == keys.signingPublicKey)
    #expect(requester.payload.sealingPub == keys.sealingPublicKey)
    #expect(requester.payload.label.unicodeScalars.count == 64)

    let decoded = try DeviceRoster.decodeJoinPayload(requester.encodedPayload)
    #expect(decoded == requester.payload)
  }

  @Test func labelTruncationCountsUnicodeScalarsNotGraphemeClusters() {
    let family = "\u{1F468}\u{200D}\u{1F469}\u{200D}\u{1F467}\u{200D}\u{1F466}"
    #expect(family.count == 1)
    #expect(family.unicodeScalars.count == 7)

    let raw = String(repeating: family, count: 10)
    let truncated = DeviceJoin.truncateLabel(raw)
    #expect(truncated.unicodeScalars.count == 64)

    let macLabel = DeviceJoin.macLabel(hostName: String(repeating: family, count: 10))
    #expect(macLabel.hasPrefix("Bossanova for Mac on "))
    #expect(macLabel.unicodeScalars.count == 64)

    #expect(DeviceJoin.macLabel(hostName: nil) == "Bossanova for Mac")
    #expect(DeviceJoin.macLabel(hostName: "   ") == "Bossanova for Mac")
  }

  @Test func pendingKeepsWaitingAndRecordsOnlyCreateAndGet() async throws {
    let clock = TestClock()
    try await withDependencies {
      $0.continuousClock = clock
      $0.date = .constant(TestFixtures.baseDate)
    } operation: {
      let requester = try TestFixtures.makeRequester()
      let pending = TestFixtures.record(for: requester, state: .pending)
      let transport = RecordingJoinTransport(
        onCreate: { _ in pending },
        onGet: { _ in pending }
      )

      let started = try await requester.start(using: transport)
      let firstPoll = try await requester.poll(using: transport)
      let secondPoll = try await requester.poll(using: transport)

      #expect(started == .waiting)
      #expect(firstPoll == .waiting)
      #expect(secondPoll == .waiting)
      #expect(requester.code == nil)
      #expect(requester.approverSigningPublicKey == nil)
      #expect(transport.calls == [
        .create(payload: Data(requester.encodedPayload.utf8)),
        .get(id: requester.requestID),
        .get(id: requester.requestID),
      ])
    }
  }

  @Test func committedSendsOneNonceAndRevealYieldsJoinSASCode() async throws {
    let clock = TestClock()
    let commitA = try DeviceRoster.joinCommit(nonce: TestFixtures.nonceA)
    try await withDependencies {
      $0.continuousClock = clock
      $0.date = .constant(TestFixtures.baseDate)
    } operation: {
      let requester = try TestFixtures.makeRequester()
      let expectedCode = try DeviceRoster.joinSAS(
        requestID: requester.requestID,
        approverSigningPub: TestFixtures.approverSigningPub,
        requesterSigningPub: TestFixtures.requesterSigningPub,
        requesterSealingPub: TestFixtures.requesterSealingPub,
        nonceA: TestFixtures.nonceA,
        nonceB: TestFixtures.nonceB
      )

      let serverState = Mutex<DeviceJoinRequestRecord>(TestFixtures.record(for: requester, state: .pending))
      let transport = RecordingJoinTransport(
        onCreate: { _ in serverState.withLock { $0 } },
        onGet: { _ in serverState.withLock { $0 } },
        onRespond: { _, nonce in
          serverState.withLock { rec in
            rec.requesterNonce = nonce
            return rec
          }
        }
      )

      try await requester.start(using: transport)

      serverState.withLock { rec in
        rec.state = .committed
        rec.approverCommit = commitA
        rec.approverSigningPublicKey = TestFixtures.approverSigningPub
      }

      #expect(try await requester.poll(using: transport) == .waiting)
      #expect(try await requester.poll(using: transport) == .waiting)
      #expect(requester.approverSigningPublicKey == TestFixtures.approverSigningPub)
      #expect(requester.code == nil)

      serverState.withLock { rec in
        rec.state = .revealed
        rec.approverNonce = TestFixtures.nonceA
      }

      #expect(try await requester.poll(using: transport) == .comparing(code: expectedCode))
      #expect(requester.code == expectedCode)

      serverState.withLock { rec in
        rec.state = .completed
      }

      #expect(try await requester.poll(using: transport) == .completed)
      #expect(requester.isCompleted)
      #expect(requester.approverSigningPublicKey == TestFixtures.approverSigningPub)

      let respondCalls = transport.calls.filter {
        if case .respond = $0 { return true }
        return false
      }
      #expect(respondCalls == [.respond(id: requester.requestID, requesterNonce: TestFixtures.nonceB)])
    }
  }

  @Test func revealWithMismatchedCommitThrowsVerificationFailed() async throws {
    let commitA = try DeviceRoster.joinCommit(nonce: TestFixtures.nonceA)
    try await withDependencies {
      $0.continuousClock = TestClock()
      $0.date = .constant(TestFixtures.baseDate)
    } operation: {
      let requester = try TestFixtures.makeRequester()
      let committed = TestFixtures.record(
        for: requester,
        state: .committed,
        approverCommit: commitA,
        approverSigningPublicKey: TestFixtures.approverSigningPub
      )
      let badReveal = TestFixtures.record(
        for: requester,
        state: .revealed,
        approverCommit: commitA,
        approverSigningPublicKey: TestFixtures.approverSigningPub,
        requesterNonce: TestFixtures.nonceB,
        approverNonce: TestFixtures.otherNonceA
      )
      let transport = RecordingJoinTransport(
        onCreate: { _ in TestFixtures.record(for: requester, state: .pending) },
        onGet: { _ in committed },
        onRespond: { _, _ in badReveal }
      )

      try await requester.start(using: transport)
      await #expect(throws: DeviceJoinRequester.Error.verificationFailed) {
        _ = try await requester.poll(using: transport)
      }
      #expect(requester.code == nil)
    }
  }

  @Test func changedApproverKeyOrCommitMidExchangeThrowsVerificationFailed() async throws {
    let commitA = try DeviceRoster.joinCommit(nonce: TestFixtures.nonceA)
    let otherCommit = try DeviceRoster.joinCommit(nonce: TestFixtures.otherNonceA)

    try await withDependencies {
      $0.continuousClock = TestClock()
      $0.date = .constant(TestFixtures.baseDate)
    } operation: {
      let requester1 = try TestFixtures.makeRequester()
      let committed1 = TestFixtures.record(
        for: requester1,
        state: .committed,
        approverCommit: commitA,
        approverSigningPublicKey: TestFixtures.approverSigningPub
      )
      let echoed1 = TestFixtures.record(
        for: requester1,
        state: .committed,
        approverCommit: commitA,
        approverSigningPublicKey: TestFixtures.approverSigningPub,
        requesterNonce: TestFixtures.nonceB
      )
      let changedKey = TestFixtures.record(
        for: requester1,
        state: .revealed,
        approverCommit: commitA,
        approverSigningPublicKey: TestFixtures.otherApproverSigningPub,
        requesterNonce: TestFixtures.nonceB,
        approverNonce: TestFixtures.nonceA
      )
      let transport1 = RecordingJoinTransport(
        onCreate: { _ in TestFixtures.record(for: requester1, state: .pending) },
        onGet: { _ in committed1 },
        onRespond: { _, _ in echoed1 }
      )
      try await requester1.start(using: transport1)
      #expect(try await requester1.poll(using: transport1) == .waiting)
      transport1.setHandlers(onGet: { _ in changedKey })
      await #expect(throws: DeviceJoinRequester.Error.verificationFailed) {
        _ = try await requester1.poll(using: transport1)
      }

      let requester2 = try TestFixtures.makeRequester()
      let committed2 = TestFixtures.record(
        for: requester2,
        state: .committed,
        approverCommit: commitA,
        approverSigningPublicKey: TestFixtures.approverSigningPub
      )
      let changedCommit = TestFixtures.record(
        for: requester2,
        state: .committed,
        approverCommit: otherCommit,
        approverSigningPublicKey: TestFixtures.approverSigningPub,
        requesterNonce: TestFixtures.nonceB
      )
      let transport2 = RecordingJoinTransport(
        onCreate: { _ in TestFixtures.record(for: requester2, state: .pending) },
        onGet: { _ in committed2 },
        onRespond: { _, _ in changedCommit }
      )
      try await requester2.start(using: transport2)
      await #expect(throws: DeviceJoinRequester.Error.verificationFailed) {
        _ = try await requester2.poll(using: transport2)
      }
    }
  }

  @Test func echoedIDPayloadOrNonceMismatchThrowsVerificationFailed() async throws {
    let commitA = try DeviceRoster.joinCommit(nonce: TestFixtures.nonceA)
    try await withDependencies {
      $0.continuousClock = TestClock()
      $0.date = .constant(TestFixtures.baseDate)
    } operation: {
      let requester = try TestFixtures.makeRequester()

      let wrongID = DeviceJoinRequestRecord(
        id: "different-id",
        requesterPayload: Data(requester.encodedPayload.utf8),
        state: .pending,
        expiresAt: TestFixtures.baseDate.addingTimeInterval(600)
      )
      await #expect(throws: DeviceJoinRequester.Error.verificationFailed) {
        try await requester.start(using: RecordingJoinTransport(onCreate: { _ in wrongID }))
      }

      let wrongPayload = DeviceJoinRequestRecord(
        id: requester.requestID,
        requesterPayload: Data("tampered".utf8),
        state: .pending,
        expiresAt: TestFixtures.baseDate.addingTimeInterval(600)
      )
      await #expect(throws: DeviceJoinRequester.Error.verificationFailed) {
        try await requester.start(using: RecordingJoinTransport(onCreate: { _ in wrongPayload }))
      }

      let missingExpiry = TestFixtures.record(for: requester, state: .pending, expiresAt: nil)
      await #expect(throws: DeviceJoinRequester.Error.verificationFailed) {
        try await requester.start(using: RecordingJoinTransport(onCreate: { _ in missingExpiry }))
      }

      let prematureReveal = TestFixtures.record(
        for: requester,
        state: .revealed,
        approverCommit: commitA,
        approverSigningPublicKey: TestFixtures.approverSigningPub,
        requesterNonce: TestFixtures.nonceB,
        approverNonce: TestFixtures.nonceA
      )
      await #expect(throws: DeviceJoinRequester.Error.verificationFailed) {
        _ = try await requester.poll(using: RecordingJoinTransport(onGet: { _ in prematureReveal }))
      }

      let wrongNonce = TestFixtures.record(
        for: requester,
        state: .committed,
        approverCommit: commitA,
        approverSigningPublicKey: TestFixtures.approverSigningPub,
        requesterNonce: Data(repeating: 0xCC, count: 32)
      )
      let transport = RecordingJoinTransport(
        onCreate: { _ in TestFixtures.record(for: requester, state: .pending) },
        onGet: { _ in
          TestFixtures.record(
            for: requester,
            state: .committed,
            approverCommit: commitA,
            approverSigningPublicKey: TestFixtures.approverSigningPub
          )
        },
        onRespond: { _, _ in wrongNonce }
      )
      try await requester.start(using: transport)
      await #expect(throws: DeviceJoinRequester.Error.verificationFailed) {
        _ = try await requester.poll(using: transport)
      }
      await #expect(throws: DeviceJoinRequester.Error.verificationFailed) {
        _ = try await requester.poll(using: RecordingJoinTransport(onGet: { _ in nil }))
      }
    }
  }

  @Test func expiredCanceledShortenedAndMonotonicLifetimeThrowExpired() async throws {
    for terminalState in [DeviceJoinRequestState.expired, .canceled] {
      try await withDependencies {
        $0.continuousClock = TestClock()
        $0.date = .constant(TestFixtures.baseDate)
      } operation: {
        let requester = try TestFixtures.makeRequester()
        let transport = RecordingJoinTransport(
          onCreate: { _ in TestFixtures.record(for: requester, state: .pending) },
          onGet: { _ in TestFixtures.record(for: requester, state: terminalState) }
        )
        try await requester.start(using: transport)
        await #expect(throws: DeviceJoinRequester.Error.expired) {
          _ = try await requester.poll(using: transport)
        }
      }
    }

    let shortClock = TestClock()
    try await withDependencies {
      $0.continuousClock = shortClock
      $0.date = .constant(TestFixtures.baseDate)
    } operation: {
      let requester = try TestFixtures.makeRequester()
      let record = TestFixtures.record(
        for: requester,
        state: .pending,
        expiresAt: TestFixtures.baseDate.addingTimeInterval(120)
      )
      let transport = RecordingJoinTransport(onCreate: { _ in record }, onGet: { _ in record })
      try await requester.start(using: transport)

      await shortClock.advance(by: .seconds(119))
      #expect(try await requester.poll(using: transport) == .waiting)

      await shortClock.advance(by: .seconds(1))
      await #expect(throws: DeviceJoinRequester.Error.expired) {
        _ = try await requester.poll(using: transport)
      }
    }

    let fullClock = TestClock()
    try await withDependencies {
      $0.continuousClock = fullClock
      $0.date = .constant(TestFixtures.baseDate)
    } operation: {
      let requester = try TestFixtures.makeRequester()
      let record = TestFixtures.record(
        for: requester,
        state: .pending,
        expiresAt: TestFixtures.baseDate.addingTimeInterval(3600)
      )
      let transport = RecordingJoinTransport(onCreate: { _ in record }, onGet: { _ in record })
      try await requester.start(using: transport)

      await fullClock.advance(by: .seconds(599))
      #expect(try await requester.poll(using: transport) == .waiting)

      await fullClock.advance(by: .seconds(1))
      await #expect(throws: DeviceJoinRequester.Error.expired) {
        _ = try await requester.poll(using: transport)
      }
    }
  }

  @Test func pastExpiresAtIsTreatedAsClockSkewUntilMonotonicLifetimeExpires() async throws {
    let clock = TestClock()
    let wallClock = Mutex(TestFixtures.baseDate.addingTimeInterval(900))
    try await withDependencies {
      $0.continuousClock = clock
      $0.date = DateGenerator { wallClock.withLock { $0 } }
    } operation: {
      let requester = try TestFixtures.makeRequester()
      let skewedRecord = TestFixtures.record(
        for: requester,
        state: .pending,
        expiresAt: TestFixtures.baseDate.addingTimeInterval(600)
      )
      let transport = RecordingJoinTransport(onCreate: { _ in skewedRecord }, onGet: { _ in skewedRecord })

      try await requester.start(using: transport)
      #expect(try await requester.poll(using: transport) == .waiting)

      wallClock.withLock { $0 = TestFixtures.baseDate.addingTimeInterval(-900) }
      await clock.advance(by: .seconds(600))
      await #expect(throws: DeviceJoinRequester.Error.expired) {
        _ = try await requester.poll(using: transport)
      }
    }
  }

  @Test func transportErrorsLeaveRequesterRetryableAndReuseRecordedNonce() async throws {
    let clock = TestClock()
    let commitA = try DeviceRoster.joinCommit(nonce: TestFixtures.nonceA)
    let nonceCounter = Mutex<Int>(0)
    try await withDependencies {
      $0.continuousClock = clock
      $0.date = .constant(TestFixtures.baseDate)
    } operation: {
      let payload = DeviceJoinPayload(
        requestID: "01234567-89ab-cdef-0123-456789abcdef",
        deviceKind: .browser,
        signingPub: TestFixtures.requesterSigningPub,
        sealingPub: TestFixtures.requesterSealingPub,
        label: "Bossanova for Mac"
      )
      let requester = try DeviceJoinRequester(payload: payload) {
        let count = nonceCounter.withLock { c -> Int in
          c += 1
          return c
        }
        return Data(repeating: UInt8(0xB0 + count), count: 32)
      }

      let pending = TestFixtures.record(for: requester, state: .pending)
      let committed = TestFixtures.record(
        for: requester,
        state: .committed,
        approverCommit: commitA,
        approverSigningPublicKey: TestFixtures.approverSigningPub
      )
      let offline = BackendError(.offline, "Bossanova Cloud is unreachable")

      let transport = RecordingJoinTransport(
        onCreate: { _ in pending },
        onGet: { _ in throw offline }
      )
      try await requester.start(using: transport)

      await #expect(throws: offline) {
        _ = try await requester.poll(using: transport)
      }

      transport.setHandlers(
        onGet: { _ in committed },
        onRespond: { _, _ in throw offline }
      )
      await #expect(throws: offline) {
        _ = try await requester.poll(using: transport)
      }

      transport.setHandlers(
        onRespond: { _, nonce in
          TestFixtures.record(
            for: requester,
            state: .revealed,
            approverCommit: commitA,
            approverSigningPublicKey: TestFixtures.approverSigningPub,
            requesterNonce: nonce,
            approverNonce: TestFixtures.nonceA
          )
        }
      )

      let outcome = try await requester.poll(using: transport)
      let expectedNonce = Data(repeating: 0xB1, count: 32)
      let expectedCode = try DeviceRoster.joinSAS(
        requestID: requester.requestID,
        approverSigningPub: TestFixtures.approverSigningPub,
        requesterSigningPub: TestFixtures.requesterSigningPub,
        requesterSealingPub: TestFixtures.requesterSealingPub,
        nonceA: TestFixtures.nonceA,
        nonceB: expectedNonce
      )
      #expect(outcome == .comparing(code: expectedCode))
      #expect(nonceCounter.withLock { $0 } == 1)

      let respondNonces: [Data] = transport.calls.compactMap {
        if case .respond(_, let nonce) = $0 { return nonce }
        return nil
      }
      #expect(respondNonces == [expectedNonce, expectedNonce])
    }
  }

  @Test func committedToCompletedBetweenPollsVerifiesRevealAndComputesSASCode() async throws {
    let clock = TestClock()
    let commitA = try DeviceRoster.joinCommit(nonce: TestFixtures.nonceA)
    try await withDependencies {
      $0.continuousClock = clock
      $0.date = .constant(TestFixtures.baseDate)
    } operation: {
      let requester = try TestFixtures.makeRequester()
      let expectedCode = try DeviceRoster.joinSAS(
        requestID: requester.requestID,
        approverSigningPub: TestFixtures.approverSigningPub,
        requesterSigningPub: TestFixtures.requesterSigningPub,
        requesterSealingPub: TestFixtures.requesterSealingPub,
        nonceA: TestFixtures.nonceA,
        nonceB: TestFixtures.nonceB
      )

      let serverState = Mutex<DeviceJoinRequestRecord>(TestFixtures.record(for: requester, state: .pending))
      let transport = RecordingJoinTransport(
        onCreate: { _ in serverState.withLock { $0 } },
        onGet: { _ in serverState.withLock { $0 } },
        onRespond: { _, nonce in
          serverState.withLock { rec in
            rec.requesterNonce = nonce
            return rec
          }
        }
      )

      try await requester.start(using: transport)
      serverState.withLock { rec in
        rec.state = .committed
        rec.approverCommit = commitA
        rec.approverSigningPublicKey = TestFixtures.approverSigningPub
      }
      #expect(try await requester.poll(using: transport) == .waiting)
      #expect(requester.code == nil)

      serverState.withLock { rec in
        rec.state = .completed
        rec.approverNonce = TestFixtures.nonceA
      }
      #expect(try await requester.poll(using: transport) == .completed)
      #expect(requester.isCompleted)
      #expect(requester.code == expectedCode)
      #expect(requester.approverSigningPublicKey == TestFixtures.approverSigningPub)
    }
  }

  @Test func committedToCompletedWithMismatchedApproverNonceThrowsVerificationFailed() async throws {
    let clock = TestClock()
    let commitA = try DeviceRoster.joinCommit(nonce: TestFixtures.nonceA)
    try await withDependencies {
      $0.continuousClock = clock
      $0.date = .constant(TestFixtures.baseDate)
    } operation: {
      let requester = try TestFixtures.makeRequester()
      let serverState = Mutex<DeviceJoinRequestRecord>(TestFixtures.record(for: requester, state: .pending))
      let transport = RecordingJoinTransport(
        onCreate: { _ in serverState.withLock { $0 } },
        onGet: { _ in serverState.withLock { $0 } },
        onRespond: { _, nonce in
          serverState.withLock { rec in
            rec.requesterNonce = nonce
            return rec
          }
        }
      )

      try await requester.start(using: transport)
      serverState.withLock { rec in
        rec.state = .committed
        rec.approverCommit = commitA
        rec.approverSigningPublicKey = TestFixtures.approverSigningPub
      }
      #expect(try await requester.poll(using: transport) == .waiting)

      serverState.withLock { rec in
        rec.state = .completed
        rec.approverNonce = TestFixtures.otherNonceA
      }
      await #expect(throws: DeviceJoinRequester.Error.verificationFailed) {
        _ = try await requester.poll(using: transport)
      }
      #expect(requester.code == nil)
      #expect(!requester.isCompleted)
    }
  }
}

@Suite struct DeviceEnrolmentTests {
  private func makeRoster(devices: [RosterDevice]) -> VerifiedRoster {
    VerifiedRoster(
      userScope: "user_01",
      genesisHash: Data(repeating: 0x01, count: 32),
      head: RosterHead(seq: UInt64(max(0, devices.count - 1)), hash: Data(repeating: 0x02, count: 32)),
      devices: devices
    )
  }

  private func makeDevice(
    id: String = "dev_mac",
    kind: RosterDeviceKind = .browser,
    signingPub: Data = TestFixtures.requesterSigningPub,
    sealingPub: Data = TestFixtures.requesterSealingPub,
    cloudID: String = "11111111-2222-3333-4444-555555555555",
    isActive: Bool = true,
    addedBy: String = "dev_approver"
  ) -> RosterDevice {
    RosterDevice(
      id: id,
      kind: kind,
      label: "Bossanova for Mac",
      signingPub: signingPub,
      sealingPub: sealingPub,
      cloudID: cloudID,
      isActive: isActive,
      addedSeq: 1,
      addedAt: 1_800_000_000,
      revokedSeq: isActive ? nil : 2,
      addedBy: addedBy
    )
  }

  @Test func adoptReturnsEnrolmentOnlyForActiveMatchingDeviceWithCloudID() throws {
    let device = makeDevice()
    let roster = makeRoster(devices: [device])

    let adopted = try DeviceEnrolment.adopt(
      roster: roster,
      signingPub: TestFixtures.requesterSigningPub,
      sealingPub: TestFixtures.requesterSealingPub
    )
    #expect(adopted == DeviceEnrolment(deviceID: "dev_mac", registryID: "11111111-2222-3333-4444-555555555555"))
  }

  @Test func adoptReturnsNilForRevokedMissingOrEmptyCloudID() throws {
    let revokedRoster = makeRoster(devices: [makeDevice(isActive: false)])
    #expect(
      try DeviceEnrolment.adopt(
        roster: revokedRoster,
        signingPub: TestFixtures.requesterSigningPub,
        sealingPub: TestFixtures.requesterSealingPub
      ) == nil)

    let missingRoster = makeRoster(devices: [makeDevice(sealingPub: Data(repeating: 0x99, count: 32))])
    #expect(
      try DeviceEnrolment.adopt(
        roster: missingRoster,
        signingPub: TestFixtures.requesterSigningPub,
        sealingPub: TestFixtures.requesterSealingPub
      ) == nil)

    let noCloudIDRoster = makeRoster(devices: [makeDevice(cloudID: "")])
    #expect(
      try DeviceEnrolment.adopt(
        roster: noCloudIDRoster,
        signingPub: TestFixtures.requesterSigningPub,
        sealingPub: TestFixtures.requesterSealingPub
      ) == nil)
  }

  @Test func adoptThrowsKeyMismatchWhenSealingMatchesForeignSigningKey() {
    let foreignSigningRoster = makeRoster(devices: [
      makeDevice(signingPub: TestFixtures.otherApproverSigningPub)
    ])
    #expect(throws: DeviceEnrolmentError.keyMismatch) {
      _ = try DeviceEnrolment.adopt(
        roster: foreignSigningRoster,
        signingPub: TestFixtures.requesterSigningPub,
        sealingPub: TestFixtures.requesterSealingPub
      )
    }

    let emptySigningRoster = makeRoster(devices: [makeDevice(signingPub: Data())])
    #expect(throws: DeviceEnrolmentError.keyMismatch) {
      _ = try DeviceEnrolment.adopt(
        roster: emptySigningRoster,
        signingPub: TestFixtures.requesterSigningPub,
        sealingPub: TestFixtures.requesterSealingPub
      )
    }
  }

  @Test func admittedByApproverChecksAdmittingDeviceSigningKey() {
    let approver = RosterDevice(
      id: "dev_approver",
      kind: .daemon,
      label: "Workstation",
      signingPub: TestFixtures.approverSigningPub,
      sealingPub: Data(),
      cloudID: "",
      isActive: true,
      addedSeq: 0,
      addedAt: 1_800_000_000,
      addedBy: "dev_approver"
    )
    let joined = makeDevice(id: "dev_mac", addedBy: approver.id)
    let roster = makeRoster(devices: [approver, joined])

    #expect(
      DeviceEnrolment.admittedByApprover(
        roster: roster,
        deviceID: "dev_mac",
        approverSigningPublicKey: TestFixtures.approverSigningPub
      ))
    #expect(
      !DeviceEnrolment.admittedByApprover(
        roster: roster,
        deviceID: "dev_mac",
        approverSigningPublicKey: TestFixtures.otherApproverSigningPub
      ))
    #expect(
      !DeviceEnrolment.admittedByApprover(
        roster: makeRoster(devices: [approver, makeDevice(id: "dev_mac", isActive: false, addedBy: approver.id)]),
        deviceID: "dev_mac",
        approverSigningPublicKey: TestFixtures.approverSigningPub
      ))
  }

  private func approverDevice() -> RosterDevice {
    RosterDevice(
      id: "dev_approver",
      kind: .daemon,
      label: "Workstation",
      signingPub: TestFixtures.approverSigningPub,
      sealingPub: Data(),
      cloudID: "",
      isActive: true,
      addedSeq: 0,
      addedAt: 1_800_000_000,
      addedBy: "dev_approver"
    )
  }

  @Test func admitterSigningPublicKeyNamesOnlyTheDeviceThatSignedTheAdmission() {
    let approver = approverDevice()
    let roster = makeRoster(devices: [approver, makeDevice(id: "dev_mac", addedBy: approver.id)])

    #expect(
      DeviceEnrolment.admitterSigningPublicKey(roster: roster, deviceID: "dev_mac", admitterDeviceID: "dev_approver")
        == TestFixtures.approverSigningPub)
    #expect(DeviceEnrolment.admitterSigningPublicKey(roster: roster, deviceID: "dev_mac", admitterDeviceID: "dev_other") == nil)
    #expect(DeviceEnrolment.admitterSigningPublicKey(roster: roster, deviceID: "dev_mac", admitterDeviceID: "") == nil)
    #expect(DeviceEnrolment.admitterSigningPublicKey(roster: roster, deviceID: "dev_approver", admitterDeviceID: "dev_approver") == TestFixtures.approverSigningPub)
    let revoked = makeRoster(devices: [approver, makeDevice(id: "dev_mac", isActive: false, addedBy: approver.id)])
    #expect(DeviceEnrolment.admitterSigningPublicKey(roster: revoked, deviceID: "dev_mac", admitterDeviceID: "dev_approver") == nil)
  }

  private struct NamedDaemon: LocalDeviceApprover {
    struct Unreachable: Error {}
    var id: String?
    var reachable = true
    func approveOwnDeviceJoin(id: String, requesterPayload: String) async throws {}
    func ownRosterDeviceID() async throws -> String? {
      guard reachable else { throw Unreachable() }
      return id
    }
  }

  @Test func anchorToLocalDaemonPinsTheAdmitterOnlyWhenTheDaemonNamesItself() async throws {
    let approver = approverDevice()
    let roster = makeRoster(devices: [approver, makeDevice(id: "dev_mac", addedBy: approver.id)])
    let scope = "user_01"

    let pinned = MemoryDeviceJoinAnchorStore()
    await DeviceEnrolment.anchorToLocalDaemon(
      roster: roster, deviceID: "dev_mac", daemon: NamedDaemon(id: "dev_approver"),
      store: pinned, environment: .production, accountScope: scope)
    #expect(pinned.load(environment: .production, accountScope: scope) == TestFixtures.approverSigningPub)

    for daemon in [NamedDaemon(id: "dev_other"), NamedDaemon(id: nil), NamedDaemon(id: "dev_approver", reachable: false)] {
      let empty = MemoryDeviceJoinAnchorStore()
      await DeviceEnrolment.anchorToLocalDaemon(
        roster: roster, deviceID: "dev_mac", daemon: daemon,
        store: empty, environment: .production, accountScope: scope)
      #expect(empty.load(environment: .production, accountScope: scope) == nil)
    }

    let unscoped = MemoryDeviceJoinAnchorStore()
    await DeviceEnrolment.anchorToLocalDaemon(
      roster: roster, deviceID: "dev_mac", daemon: NamedDaemon(id: "dev_approver"),
      store: unscoped, environment: .production, accountScope: "")
    #expect(unscoped.load(environment: .production, accountScope: "") == nil)
  }

  @Test func memoryEnrolmentStoreScopesByEnvironmentAndAccount() throws {
    let store = MemoryDeviceEnrolmentStore()
    let prodUserA = DeviceEnrolment(deviceID: "dev_a", registryID: "reg_a")
    let stagingUserA = DeviceEnrolment(deviceID: "dev_b", registryID: "reg_b")
    let prodUserB = DeviceEnrolment(deviceID: "dev_c", registryID: "reg_c")

    #expect(store.load(environment: .production, accountScope: "user_a") == nil)

    try store.save(prodUserA, environment: .production, accountScope: "user_a")
    try store.save(stagingUserA, environment: .staging, accountScope: "user_a")
    try store.save(prodUserB, environment: .production, accountScope: "user_b")

    #expect(store.load(environment: .production, accountScope: "user_a") == prodUserA)
    #expect(store.load(environment: .staging, accountScope: "user_a") == stagingUserA)
    #expect(store.load(environment: .production, accountScope: "user_b") == prodUserB)

    try store.clear(environment: .production, accountScope: "user_a")
    #expect(store.load(environment: .production, accountScope: "user_a") == nil)
    #expect(store.load(environment: .staging, accountScope: "user_a") == stagingUserA)
    #expect(store.load(environment: .production, accountScope: "user_b") == prodUserB)
  }

  @Test func memoryJoinAnchorStoreValidatesLengthAndScopes() throws {
    let store = MemoryDeviceJoinAnchorStore()
    #expect(throws: DeviceEnrolmentError.invalidAnchorKey) {
      try store.save(Data([1, 2, 3]), environment: .production, accountScope: "user_a")
    }

    try store.save(TestFixtures.approverSigningPub, environment: .production, accountScope: "user_a")
    #expect(store.load(environment: .production, accountScope: "user_a") == TestFixtures.approverSigningPub)
    #expect(store.load(environment: .staging, accountScope: "user_a") == nil)

    try store.clear(environment: .production, accountScope: "user_a")
    #expect(store.load(environment: .production, accountScope: "user_a") == nil)
  }

  #if canImport(Security)
  @Test func keychainEnrolmentStoreRoundTripsWhenLoginKeychainIsAvailable() throws {
    let service = "dev.bossanova.app.device-enrolment.test.\(UUID().uuidString)"
    let probeBase: [String: Any] = [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: service,
      kSecAttrAccount as String: "probe",
      kSecAttrSynchronizable as String: false,
    ]
    var probeAdd = probeBase
    probeAdd[kSecValueData as String] = Data("probe".utf8)
    probeAdd[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
    guard SecItemAdd(probeAdd as CFDictionary, nil) == errSecSuccess else {
      return
    }
    SecItemDelete(probeBase as CFDictionary)

    let store = KeychainDeviceEnrolmentStore(service: service)
    defer {
      try? store.clear(environment: .production, accountScope: "user_1")
      try? store.clear(environment: .staging, accountScope: "user_1")
    }

    let prod = DeviceEnrolment(deviceID: "dev_prod", registryID: "reg_prod")
    let staging = DeviceEnrolment(deviceID: "dev_staging", registryID: "reg_staging")

    #expect(store.load(environment: .production, accountScope: "user_1") == nil)
    try store.save(prod, environment: .production, accountScope: "user_1")
    try store.save(staging, environment: .staging, accountScope: "user_1")

    #expect(store.load(environment: .production, accountScope: "user_1") == prod)
    #expect(store.load(environment: .staging, accountScope: "user_1") == staging)

    try store.clear(environment: .production, accountScope: "user_1")
    #expect(store.load(environment: .production, accountScope: "user_1") == nil)
    #expect(store.load(environment: .staging, accountScope: "user_1") == staging)
  }
  #endif
}
