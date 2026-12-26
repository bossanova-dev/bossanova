import AppKit
import BossClient
import BossCore
import BossCrypto
import CryptoKit
import Dependencies
import Foundation
import SwiftUI
import Synchronization
import Testing

@testable import BossApp
@testable import BossUI

private enum EnrolTestSupport {
  static let baseDate = Date(timeIntervalSince1970: 1_800_000_000)
  static let userSubject = "user_01ENROLTEST"
  static let requestUUID = UUID(uuidString: "01234567-89ab-cdef-0123-456789abcdef")!
  static let nonceA = Data(repeating: 0xAA, count: 32)
  static let nonceB = Data(repeating: 0xBB, count: 32)

  static func tokens(environment: CloudEnvironment = .production, subject: String = userSubject) -> CloudTokens {
    let header = Data(#"{"alg":"RS256"}"#.utf8).base64EncodedString()
    let payload = Data(#"{"sub":"\#(subject)","exp":4102444800}"#.utf8)
      .base64EncodedString()
      .replacingOccurrences(of: "+", with: "-")
      .replacingOccurrences(of: "/", with: "_")
      .replacingOccurrences(of: "=", with: "")
    return CloudTokens(
      accessToken: "\(header).\(payload).sig",
      refreshToken: "refresh-token",
      email: "dave@acme.dev",
      environment: environment,
      name: "Dave Example"
    )
  }

  static func signedRoster(
    userScope: String = userSubject,
    approverKey: Curve25519.Signing.PrivateKey,
    macKeys: DeviceKeys,
    cloudID: String = "viewer-reg-01",
    revoked: Bool = false,
    extraApproverKey: Curve25519.Signing.PrivateKey? = nil,
    admittedByExtra: Bool = false,
    overrideSigningPub: Data? = nil
  ) throws -> VerifiedRoster {
    let approverPub = approverKey.publicKey.rawRepresentation
    let approverID = try DeviceRoster.deviceID(approverPub)
    var records: [RosterRecord] = []

    let genesisEntry = RosterEntry(
      userScope: userScope,
      seq: 0,
      kind: .genesis,
      deviceID: approverID,
      deviceKind: .daemon,
      label: "studio",
      signingPub: approverPub,
      createdAt: 100,
      signer: approverID
    )
    let genesisBytes = try DeviceRoster.encode(genesisEntry)
    let genesisSig = try approverKey.signature(for: genesisBytes)
    records.append(RosterRecord(entry: genesisBytes, signature: genesisSig))
    var prevHash = DeviceRoster.entryHash(genesisBytes)
    var nextSeq: UInt64 = 1

    var admitterKey = approverKey
    var admitterID = approverID
    if let extraApproverKey {
      let extraPub = extraApproverKey.publicKey.rawRepresentation
      let extraID = try DeviceRoster.deviceID(extraPub)
      let addExtra = RosterEntry(
        userScope: userScope,
        seq: nextSeq,
        prevHash: prevHash,
        kind: .add,
        deviceID: extraID,
        deviceKind: .browser,
        label: "Other browser",
        signingPub: extraPub,
        sealingPub: Data(repeating: 0x77, count: 32),
        cloudID: "viewer-other",
        createdAt: 101,
        signer: approverID
      )
      let extraBytes = try DeviceRoster.encode(addExtra)
      let extraSig = try approverKey.signature(for: extraBytes)
      records.append(RosterRecord(entry: extraBytes, signature: extraSig))
      prevHash = DeviceRoster.entryHash(extraBytes)
      nextSeq += 1
      if admittedByExtra {
        admitterKey = extraApproverKey
        admitterID = extraID
      }
    }

    let macSigningPub = overrideSigningPub ?? macKeys.signingPublicKey
    let macID = try DeviceRoster.deviceID(macSigningPub)
    let addMac = RosterEntry(
      userScope: userScope,
      seq: nextSeq,
      prevHash: prevHash,
      kind: .add,
      deviceID: macID,
      deviceKind: .browser,
      label: "Bossanova for Mac on Studio",
      signingPub: macSigningPub,
      sealingPub: macKeys.sealingPublicKey,
      cloudID: cloudID,
      createdAt: 102,
      signer: admitterID
    )
    let addBytes = try DeviceRoster.encode(addMac)
    let addSig = try admitterKey.signature(for: addBytes)
    records.append(RosterRecord(entry: addBytes, signature: addSig))
    prevHash = DeviceRoster.entryHash(addBytes)
    nextSeq += 1

    if revoked {
      let revokeMac = RosterEntry(
        userScope: userScope,
        seq: nextSeq,
        prevHash: prevHash,
        kind: .revoke,
        deviceID: macID,
        createdAt: 103,
        signer: approverID
      )
      let revokeBytes = try DeviceRoster.encode(revokeMac)
      let revokeSig = try approverKey.signature(for: revokeBytes)
      records.append(RosterRecord(entry: revokeBytes, signature: revokeSig))
    }

    return try RosterVerifier.verify(userScope: userScope, records: records)
  }
}

private final class FakeJoinTransport: DeviceJoinTransport, Sendable {
  private struct State {
    var record: DeviceJoinRequestRecord?
    var nextError: (any Error)?
    var createCount = 0
    var getCount = 0
    var respondCount = 0
  }

  private let state = Mutex(State())
  let requestID: String
  let expiresAt: Date

  init(requestID: String, expiresAt: Date = EnrolTestSupport.baseDate.addingTimeInterval(600)) {
    self.requestID = requestID
    self.expiresAt = expiresAt
  }

  var counts: (create: Int, get: Int, respond: Int) {
    state.withLock { ($0.createCount, $0.getCount, $0.respondCount) }
  }

  func mutate(_ body: (inout DeviceJoinRequestRecord) -> Void) {
    state.withLock { s in
      if var record = s.record {
        body(&record)
        s.record = record
      }
    }
  }

  func failNext(with error: any Error) {
    state.withLock { $0.nextError = error }
  }

  func createDeviceJoinRequest(requesterPayload: Data) async throws -> DeviceJoinRequestRecord? {
    try state.withLock { s in
      s.createCount += 1
      if let err = s.nextError {
        s.nextError = nil
        throw err
      }
      let rec = DeviceJoinRequestRecord(
        id: requestID,
        requesterPayload: requesterPayload,
        state: .pending,
        expiresAt: expiresAt
      )
      s.record = rec
      return rec
    }
  }

  func getDeviceJoinRequest(id: String) async throws -> DeviceJoinRequestRecord? {
    try state.withLock { s in
      s.getCount += 1
      if let err = s.nextError {
        s.nextError = nil
        throw err
      }
      return s.record
    }
  }

  func respondDeviceJoinRequest(id: String, requesterNonce: Data) async throws -> DeviceJoinRequestRecord? {
    try state.withLock { s in
      s.respondCount += 1
      if let err = s.nextError {
        s.nextError = nil
        throw err
      }
      guard var rec = s.record else { return nil }
      rec.requesterNonce = requesterNonce
      s.record = rec
      return rec
    }
  }
}

@MainActor
@Suite struct DeviceEnrolTests {
  @Test func storedEnrolmentBuildsCloudBackendWithEnrolledGate() throws {
    let fake = FakeBackend.preview()
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let stored = DeviceEnrolment(deviceID: keys.deviceID, registryID: "reg-123")
    let tokens = EnrolTestSupport.tokens()
    let enrolmentStore = MemoryDeviceEnrolmentStore(
      stored,
      environment: .production,
      accountScope: EnrolTestSupport.userSubject
    )
    let account = AccountModel(
      auth: CloudAuth(store: MemoryTokenStore(tokens)),
      local: { fake },
      moveViews: { _ in },
      enrolmentStore: enrolmentStore,
      deviceKeyStore: { _ in keyStore },
      joinAnchorStore: MemoryDeviceJoinAnchorStore(),
      enrolmentRefresher: { _, _ in throw BackendError(.offline, "offline") }
    )

    let backend = account.initialBackend()
    let cloud = try #require(backend as? CloudBackend)
    #expect(cloud.contentGate == .enrolled(stored, keys: keys))
    #expect(cloud.contentGate.enrolment == stored)
    #expect(account.enrolment == stored)
    #expect(cloud.capabilities.contains(.sessionActions))
    #expect(cloud.capabilities.contains(.machineContent))
    #expect(cloud.capabilities.contains(.chatUploads))
    #expect(cloud.terminalChannel(sessionID: "s1", chatID: "c1", daemonID: "d1") != nil)
    #expect(cloud.uploadChannel(sessionID: "s1", chatID: "c1", daemonID: "d1") != nil)
  }

  @Test func storedEnrolmentWithoutKeysFallsBackToKeylessGate() async throws {
    struct ThrowingDeviceKeyStore: DeviceKeyStore {
      struct Failure: Error {}
      func load() throws -> DeviceKeys? { throw Failure() }
      func loadOrCreate() throws -> DeviceKeys { throw Failure() }
      func delete() throws {}
    }

    let fake = FakeBackend.preview()
    let stored = DeviceEnrolment(deviceID: "dev_mac1", registryID: "reg-123")
    let tokens = EnrolTestSupport.tokens()

    do {
      let router = BackendRouter(fake)
      let enrolmentStore = MemoryDeviceEnrolmentStore(
        stored,
        environment: .production,
        accountScope: EnrolTestSupport.userSubject
      )
      try await withDependencies { $0.backend = router } operation: {
        let account = AccountModel(
          auth: CloudAuth(store: MemoryTokenStore(tokens)),
          local: { fake },
          moveViews: { _ in },
          enrolmentStore: enrolmentStore,
          deviceKeyStore: { _ in MemoryDeviceKeyStore() },
          joinAnchorStore: MemoryDeviceJoinAnchorStore(),
          enrolmentRefresher: { _, _ in throw BackendError(.offline, "offline") }
        )

        let cloud = try #require(account.initialBackend() as? CloudBackend)
        #expect(cloud.contentGate == .keyless)
        #expect(cloud.contentGate.enrolment == nil)
        #expect(account.enrolment == nil)
        #expect(!cloud.capabilities.contains(.sessionActions))
        #expect(!cloud.capabilities.contains(.machineContent))

        await account.adopt(tokens)
        let adopted = try #require(router.current as? CloudBackend)
        #expect(adopted.contentGate == .keyless)
        #expect(account.enrolment == nil)

        account.enrolled(stored, environment: .production, accountScope: EnrolTestSupport.userSubject)
        let afterEnrolled = try #require(router.current as? CloudBackend)
        #expect(afterEnrolled.contentGate == .keyless)
        #expect(account.enrolment == nil)
        #expect(enrolmentStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == nil)
      }
    }

    do {
      let enrolmentStore = MemoryDeviceEnrolmentStore(
        stored,
        environment: .production,
        accountScope: EnrolTestSupport.userSubject
      )
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore(tokens)),
        local: { fake },
        moveViews: { _ in },
        enrolmentStore: enrolmentStore,
        deviceKeyStore: { _ in ThrowingDeviceKeyStore() },
        joinAnchorStore: MemoryDeviceJoinAnchorStore(),
        enrolmentRefresher: { _, _ in throw BackendError(.offline, "offline") }
      )

      let cloud = try #require(account.initialBackend() as? CloudBackend)
      #expect(cloud.contentGate == .keyless)
      #expect(account.enrolment == nil)
    }
  }

  @Test func mismatchedDeviceKeysRejectsStaleEnrolmentAndFallsBackToKeyless() async throws {
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)
    let oldKeys = try MemoryDeviceKeyStore().loadOrCreate()
    let freshKeyStore = MemoryDeviceKeyStore()
    let freshKeys = try freshKeyStore.loadOrCreate()
    #expect(oldKeys.deviceID != freshKeys.deviceID)
    let staleEnrolment = DeviceEnrolment(deviceID: oldKeys.deviceID, registryID: "reg-stale")
    let tokens = EnrolTestSupport.tokens()
    let enrolmentStore = MemoryDeviceEnrolmentStore(
      staleEnrolment,
      environment: .production,
      accountScope: EnrolTestSupport.userSubject
    )

    try await withDependencies { $0.backend = router } operation: {
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore(tokens)),
        local: { fake },
        moveViews: { _ in },
        enrolmentStore: enrolmentStore,
        deviceKeyStore: { _ in freshKeyStore },
        joinAnchorStore: MemoryDeviceJoinAnchorStore(),
        enrolmentRefresher: { _, _ in throw BackendError(.offline, "offline") }
      )

      let cloud = try #require(account.initialBackend() as? CloudBackend)
      #expect(cloud.contentGate == .keyless)
      #expect(cloud.contentGate.enrolment == nil)
      #expect(account.enrolment == nil)
      #expect(!cloud.capabilities.contains(.sessionActions))

      await account.adopt(tokens)
      let adopted = try #require(router.current as? CloudBackend)
      #expect(adopted.contentGate == .keyless)
      #expect(account.enrolment == nil)
      #expect(!adopted.capabilities.contains(.sessionActions))

      account.enrolled(staleEnrolment, environment: .production, accountScope: EnrolTestSupport.userSubject)
      let afterEnrolled = try #require(router.current as? CloudBackend)
      #expect(afterEnrolled.contentGate == .keyless)
      #expect(account.enrolment == nil)
      #expect(!afterEnrolled.capabilities.contains(.sessionActions))
      #expect(enrolmentStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == nil)
    }
  }

  @Test func transientKeyLoadErrorInEnrolledPreservesStoredEnrolmentAndRouter() throws {
    final class FlakyDeviceKeyStore: DeviceKeyStore, Sendable {
      private struct State {
        var keys: DeviceKeys?
        var loadError: (any Error)?
      }

      private let state: Mutex<State>

      init(keys: DeviceKeys?, loadError: (any Error)? = nil) {
        self.state = Mutex(State(keys: keys, loadError: loadError))
      }

      func setLoadError(_ error: (any Error)?) {
        state.withLock { $0.loadError = error }
      }

      func load() throws -> DeviceKeys? {
        try state.withLock { current in
          if let error = current.loadError {
            throw error
          }
          return current.keys
        }
      }

      func loadOrCreate() throws -> DeviceKeys {
        if let existing = try load() {
          return existing
        }
        throw DeviceKeyError.keychainError(-25308)
      }

      func delete() throws {
        state.withLock { $0.keys = nil }
      }
    }

    let fake = FakeBackend.preview()
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let stored = DeviceEnrolment(deviceID: keys.deviceID, registryID: "reg-keep")
    let tokens = EnrolTestSupport.tokens()

    do {
      let router = BackendRouter(fake)
      let keyStore = FlakyDeviceKeyStore(keys: keys)
      let enrolmentStore = MemoryDeviceEnrolmentStore(
        stored,
        environment: .production,
        accountScope: EnrolTestSupport.userSubject
      )
      try withDependencies { $0.backend = router } operation: {
        let account = AccountModel(
          auth: CloudAuth(store: MemoryTokenStore(tokens)),
          local: { fake },
          moveViews: { _ in },
          enrolmentStore: enrolmentStore,
          deviceKeyStore: { _ in keyStore },
          joinAnchorStore: MemoryDeviceJoinAnchorStore(),
          enrolmentRefresher: { _, _ in throw BackendError(.offline, "offline") }
        )

        let initial = try #require(account.initialBackend() as? CloudBackend)
        router.set(initial)
        #expect(initial.contentGate == .enrolled(stored, keys: keys))

        keyStore.setLoadError(DeviceKeyError.keychainError(-25308))
        account.enrolled(stored, environment: .production, accountScope: EnrolTestSupport.userSubject)

        #expect(enrolmentStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == stored)
        #expect(account.enrolment == stored)
        let current = try #require(router.current as? CloudBackend)
        #expect(current.contentGate == .enrolled(stored, keys: keys))
      }
    }

    do {
      let router = BackendRouter(fake)
      let keyStore = FlakyDeviceKeyStore(keys: keys, loadError: DeviceKeyError.keychainError(-25308))
      let enrolmentStore = MemoryDeviceEnrolmentStore(
        stored,
        environment: .production,
        accountScope: EnrolTestSupport.userSubject
      )
      try withDependencies { $0.backend = router } operation: {
        let account = AccountModel(
          auth: CloudAuth(store: MemoryTokenStore(tokens)),
          local: { fake },
          moveViews: { _ in },
          enrolmentStore: enrolmentStore,
          deviceKeyStore: { _ in keyStore },
          joinAnchorStore: MemoryDeviceJoinAnchorStore(),
          enrolmentRefresher: { _, _ in throw BackendError(.offline, "offline") }
        )

        let initial = try #require(account.initialBackend() as? CloudBackend)
        router.set(initial)
        #expect(initial.contentGate == .keyless)

        account.enrolled(stored, environment: .production, accountScope: EnrolTestSupport.userSubject)

        #expect(enrolmentStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == stored)
        #expect(account.enrolment == nil)
        let current = try #require(router.current as? CloudBackend)
        #expect(current.contentGate == .keyless)
      }
    }
  }

  @Test func missingEnrolmentBuildsCloudBackendWithKeylessGate() throws {
    let fake = FakeBackend.preview()
    let tokens = EnrolTestSupport.tokens()
    let account = AccountModel(
      auth: CloudAuth(store: MemoryTokenStore(tokens)),
      local: { fake },
      moveViews: { _ in },
      enrolmentStore: MemoryDeviceEnrolmentStore(),
      deviceKeyStore: { _ in MemoryDeviceKeyStore() },
      joinAnchorStore: MemoryDeviceJoinAnchorStore(),
      enrolmentRefresher: { _, _ in .empty }
    )

    let backend = account.initialBackend()
    let cloud = try #require(backend as? CloudBackend)
    #expect(cloud.contentGate == .keyless)
    #expect(cloud.contentGate.enrolment == nil)
    #expect(account.enrolment == nil)
    #expect(cloud.terminalChannel(sessionID: "s1", chatID: "c1", daemonID: "d1") == nil)
  }

  @Test func enrolledSavesEnrolmentAndSwapsRouterToEnrolledCloudBackend() throws {
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)
    let tokens = EnrolTestSupport.tokens()
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let enrolmentStore = MemoryDeviceEnrolmentStore()
    let newEnrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "reg-999")

    try withDependencies { $0.backend = router } operation: {
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore(tokens)),
        local: { fake },
        moveViews: { _ in },
        enrolmentStore: enrolmentStore,
        deviceKeyStore: { _ in keyStore },
        joinAnchorStore: MemoryDeviceJoinAnchorStore(),
        enrolmentRefresher: { _, _ in .empty }
      )
      _ = account.initialBackend()
      account.enrolled(newEnrolment, environment: .production, accountScope: EnrolTestSupport.userSubject)

      #expect(account.enrolment == newEnrolment)
      #expect(enrolmentStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == newEnrolment)
      let swapped = try #require(router.current as? CloudBackend)
      #expect(swapped.contentGate == .enrolled(newEnrolment, keys: keys))
      #expect(swapped.capabilities.contains(.sessionActions))
      #expect(swapped.terminalChannel(sessionID: "s1", chatID: "c1", daemonID: "d1") != nil)
    }
  }

  /// Signs in an already enrolled Mac whose roster entry `daemonKey` admitted, with `anchorStore`
  /// as the anchor it holds, and lets the enrolment refresh run against a daemon naming `ownDeviceID`.
  private func refreshEnrolledMac(
    daemonKey: Curve25519.Signing.PrivateKey,
    ownDeviceID: String?,
    anchorStore: MemoryDeviceJoinAnchorStore
  ) async throws -> (approver: FakeLocalApprover, account: AccountModel) {
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let roster = try EnrolTestSupport.signedRoster(approverKey: daemonKey, macKeys: keys, cloudID: "viewer-heal")
    let stored = DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-heal")
    let approver = FakeLocalApprover(trusted: true, ownDeviceID: ownDeviceID)
    let account = try await withDependencies { $0.backend = router } operation: {
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore(EnrolTestSupport.tokens())),
        local: { fake },
        moveViews: { _ in },
        enrolmentStore: MemoryDeviceEnrolmentStore(stored, environment: .production, accountScope: EnrolTestSupport.userSubject),
        deviceKeyStore: { _ in keyStore },
        joinAnchorStore: anchorStore,
        localDeviceApprover: approver,
        enrolmentRefresher: { _, _ in .verified(roster) }
      )
      let cloud = try #require(account.initialBackend() as? CloudBackend)
      router.set(cloud)
      await account.refreshTask?.value
      #expect(account.enrolment == stored)
      return account
    }
    return (approver, account)
  }

  @Test("An enrolled Mac with no anchor pins the local daemon that admitted it on its next enrolment refresh")
  func refreshAnchorsAnEnrolledMacToItsAdmittingDaemon() async throws {
    let daemonKey = Curve25519.Signing.PrivateKey()
    let daemonPub = daemonKey.publicKey.rawRepresentation
    let anchorStore = MemoryDeviceJoinAnchorStore()
    let (approver, _) = try await refreshEnrolledMac(
      daemonKey: daemonKey,
      ownDeviceID: try DeviceRoster.deviceID(daemonPub),
      anchorStore: anchorStore
    )
    #expect(approver.identityCalls == 1)
    #expect(anchorStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == daemonPub)
  }

  @Test("An enrolment refresh never asks the daemon while an anchor is already held")
  func refreshLeavesAnExistingAnchorAlone() async throws {
    let daemonKey = Curve25519.Signing.PrivateKey()
    let held = Data(repeating: 0x5A, count: 32)
    let anchorStore = MemoryDeviceJoinAnchorStore()
    try anchorStore.save(held, environment: .production, accountScope: EnrolTestSupport.userSubject)
    let (approver, _) = try await refreshEnrolledMac(
      daemonKey: daemonKey,
      ownDeviceID: try DeviceRoster.deviceID(daemonKey.publicKey.rawRepresentation),
      anchorStore: anchorStore
    )
    #expect(approver.identityCalls == 0)
    #expect(anchorStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == held)
  }

  @Test("An enrolment refresh pins nothing from a daemon that cannot name itself or did not admit this Mac")
  func refreshPinsNothingWithoutAnAdmittingDaemonIdentity() async throws {
    let unnamed = MemoryDeviceJoinAnchorStore()
    _ = try await refreshEnrolledMac(daemonKey: Curve25519.Signing.PrivateKey(), ownDeviceID: nil, anchorStore: unnamed)
    #expect(unnamed.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == nil)

    let other = MemoryDeviceJoinAnchorStore()
    _ = try await refreshEnrolledMac(
      daemonKey: Curve25519.Signing.PrivateKey(),
      ownDeviceID: try DeviceRoster.deviceID(Curve25519.Signing.PrivateKey().publicKey.rawRepresentation),
      anchorStore: other
    )
    #expect(other.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == nil)
  }

  @Test func signOutClearsStoredEnrolmentAndKeepsDeviceKeys() throws {
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)
    let tokens = EnrolTestSupport.tokens()
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let stored = DeviceEnrolment(deviceID: keys.deviceID, registryID: "reg-1")
    let enrolmentStore = MemoryDeviceEnrolmentStore(
      stored,
      environment: .production,
      accountScope: EnrolTestSupport.userSubject
    )

    try withDependencies { $0.backend = router } operation: {
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore(tokens)),
        local: { fake },
        moveViews: { _ in },
        enrolmentStore: enrolmentStore,
        deviceKeyStore: { _ in keyStore },
        joinAnchorStore: MemoryDeviceJoinAnchorStore(),
        enrolmentRefresher: { _, _ in throw BackendError(.offline, "offline") }
      )
      let initial = account.initialBackend()
      router.set(initial)
      #expect(account.enrolment == stored)

      account.signOut()

      #expect(account.enrolment == nil)
      #expect(enrolmentStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == nil)
      #expect(try keyStore.load()?.deviceID == keys.deviceID)
      let current = try #require(router.current as? FakeBackend)
      #expect(current === fake)
    }
  }

  @Test func failedRefresherAndKeyMismatchPreserveCachedEnrolmentWhileRevocationClearsIt() async throws {
    let fake = FakeBackend.preview()
    let tokens = EnrolTestSupport.tokens()
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let approver = Curve25519.Signing.PrivateKey()
    let stored = DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-reg-01")

    do {
      let enrolmentStore = MemoryDeviceEnrolmentStore(stored, environment: .production, accountScope: EnrolTestSupport.userSubject)
      let router = BackendRouter(fake)
      await withDependencies { $0.backend = router } operation: {
        let account = AccountModel(
          auth: CloudAuth(store: MemoryTokenStore(tokens)),
          local: { fake },
          moveViews: { _ in },
          enrolmentStore: enrolmentStore,
          deviceKeyStore: { _ in keyStore },
          joinAnchorStore: MemoryDeviceJoinAnchorStore(),
          enrolmentRefresher: { _, _ in throw BackendError(.offline, "unreachable") }
        )
        router.set(account.initialBackend())
        await account.refreshTask?.value
        #expect(account.enrolment == stored)
        #expect(enrolmentStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == stored)
        #expect((router.current as? CloudBackend)?.contentGate == .enrolled(stored, keys: keys))
      }
    }

    do {
      let enrolmentStore = MemoryDeviceEnrolmentStore(stored, environment: .production, accountScope: EnrolTestSupport.userSubject)
      let router = BackendRouter(fake)
      await withDependencies { $0.backend = router } operation: {
        let account = AccountModel(
          auth: CloudAuth(store: MemoryTokenStore(tokens)),
          local: { fake },
          moveViews: { _ in },
          enrolmentStore: enrolmentStore,
          deviceKeyStore: { _ in keyStore },
          joinAnchorStore: MemoryDeviceJoinAnchorStore(),
          enrolmentRefresher: { _, _ in throw RosterError.badSignature }
        )
        router.set(account.initialBackend())
        await account.refreshTask?.value
        #expect(account.enrolment == stored)
        #expect(enrolmentStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == stored)
        #expect((router.current as? CloudBackend)?.contentGate == .enrolled(stored, keys: keys))
      }
    }

    do {
      let foreignSigningKey = Curve25519.Signing.PrivateKey().publicKey.rawRepresentation
      let mismatchRoster = try EnrolTestSupport.signedRoster(
        approverKey: approver,
        macKeys: keys,
        overrideSigningPub: foreignSigningKey
      )
      let enrolmentStore = MemoryDeviceEnrolmentStore(stored, environment: .production, accountScope: EnrolTestSupport.userSubject)
      let router = BackendRouter(fake)
      await withDependencies { $0.backend = router } operation: {
        let account = AccountModel(
          auth: CloudAuth(store: MemoryTokenStore(tokens)),
          local: { fake },
          moveViews: { _ in },
          enrolmentStore: enrolmentStore,
          deviceKeyStore: { _ in keyStore },
          joinAnchorStore: MemoryDeviceJoinAnchorStore(),
          enrolmentRefresher: { _, _ in .verified(mismatchRoster) }
        )
        router.set(account.initialBackend())
        await account.refreshTask?.value
        #expect(account.enrolment == stored)
        #expect(enrolmentStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == stored)
        #expect((router.current as? CloudBackend)?.contentGate == .enrolled(stored, keys: keys))
      }
    }

    do {
      let revokedRoster = try EnrolTestSupport.signedRoster(approverKey: approver, macKeys: keys, revoked: true)
      let enrolmentStore = MemoryDeviceEnrolmentStore(stored, environment: .production, accountScope: EnrolTestSupport.userSubject)
      let router = BackendRouter(fake)
      await withDependencies { $0.backend = router } operation: {
        let account = AccountModel(
          auth: CloudAuth(store: MemoryTokenStore(tokens)),
          local: { fake },
          moveViews: { _ in },
          enrolmentStore: enrolmentStore,
          deviceKeyStore: { _ in keyStore },
          joinAnchorStore: MemoryDeviceJoinAnchorStore(),
          enrolmentRefresher: { _, _ in .verified(revokedRoster) }
        )
        router.set(account.initialBackend())
        await account.refreshTask?.value
        #expect(account.enrolment == nil)
        #expect(enrolmentStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == nil)
        #expect((router.current as? CloudBackend)?.contentGate == .keyless)
      }
    }
  }

  @Test("Enrol flow shows code after reveal, adopts on Matches and anchors admitting key @device-roster.AC295001")
  func enrolModelMovesWaitingToComparingToEnrolledAndAnchorsAdmittingApprover() async throws {
    let clock = TestClock()
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let anchorStore = MemoryDeviceJoinAnchorStore()
    let approver = Curve25519.Signing.PrivateKey()
    let approverPub = approver.publicKey.rawRepresentation
    let commitA = try DeviceRoster.joinCommit(nonce: EnrolTestSupport.nonceA)
    let requestID = EnrolTestSupport.requestUUID.uuidString.lowercased()
    let expectedCode = try DeviceRoster.joinSAS(
      requestID: requestID,
      approverSigningPub: approverPub,
      requesterSigningPub: keys.signingPublicKey,
      requesterSealingPub: keys.sealingPublicKey,
      nonceA: EnrolTestSupport.nonceA,
      nonceB: EnrolTestSupport.nonceB
    )
    let verifiedRoster = try EnrolTestSupport.signedRoster(approverKey: approver, macKeys: keys, cloudID: "viewer-42")
    let transport = FakeJoinTransport(requestID: requestID)
    let rosterState = Mutex<RosterRead>(.empty)
    var enrolledResult: DeviceEnrolment?

    await withDependencies {
      $0.continuousClock = clock
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let model = DeviceEnrolModel(
        transport: transport,
        rosterReader: { rosterState.withLock { $0 } },
        deviceKeyStore: keyStore,
        joinAnchorStore: anchorStore,
        environment: .production,
        accountScope: EnrolTestSupport.userSubject,
        approvalBaseURL: CloudEnvironment.production.webURL.appendingPathComponent("devices/approve"),
        randomNonce: { EnrolTestSupport.nonceB },
        onEnrolled: { enrolledResult = $0 }
      )

      await model.beginRequest()
      guard case .waiting(let id, let url) = model.phase else {
        Issue.record("expected .waiting, got \(model.phase)")
        return
      }
      #expect(id == requestID)
      #expect(url.path.hasSuffix("/devices/approve"))
      #expect(!(url.fragment ?? "").isEmpty)
      #expect(model.fingerprint == keys.fingerprint)

      transport.mutate { rec in
        rec.state = .committed
        rec.approverCommit = commitA
        rec.approverSigningPublicKey = approverPub
      }
      await model.pollOnce()
      #expect(transport.counts.respond == 1)
      if case .waiting = model.phase {} else {
        Issue.record("expected still .waiting after commit, got \(model.phase)")
      }

      transport.mutate { rec in
        rec.state = .revealed
        rec.approverNonce = EnrolTestSupport.nonceA
      }
      await model.pollOnce()
      guard case .comparing(let comparingID, _, let code, let confirmed) = model.phase else {
        Issue.record("expected .comparing, got \(model.phase)")
        return
      }
      #expect(comparingID == requestID)
      #expect(code == expectedCode)
      #expect(DeviceEnrolModel.formattedCode(code) == "\(code.prefix(3)) \(code.dropFirst(3))")
      #expect(!confirmed)

      model.confirmMatches()
      if case .comparing(_, _, _, let confirmedAfter) = model.phase {
        #expect(confirmedAfter)
      } else {
        Issue.record("expected .comparing with confirmedMatches=true, got \(model.phase)")
      }

      transport.mutate { $0.state = .completed }
      rosterState.withLock { $0 = .verified(verifiedRoster) }
      await model.pollOnce()

      let expectedEnrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-42")
      #expect(model.phase == .enrolled(expectedEnrolment))
      #expect(enrolledResult == expectedEnrolment)
      #expect(anchorStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == approverPub)
      #expect(!model.isPollingActive)
    }
  }

  @Test("Choosing Doesn't match stops polling with warning and records no anchor @device-roster.AC295001")
  func enrolModelDoesNotMatchStopsPollingAndRecordsNoAnchor() async throws {
    let clock = TestClock()
    let keyStore = MemoryDeviceKeyStore()
    _ = try keyStore.loadOrCreate()
    let anchorStore = MemoryDeviceJoinAnchorStore()
    let approver = Curve25519.Signing.PrivateKey()
    let commitA = try DeviceRoster.joinCommit(nonce: EnrolTestSupport.nonceA)
    let requestID = EnrolTestSupport.requestUUID.uuidString.lowercased()
    let transport = FakeJoinTransport(requestID: requestID)

    await withDependencies {
      $0.continuousClock = clock
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let model = DeviceEnrolModel(
        transport: transport,
        rosterReader: { .empty },
        deviceKeyStore: keyStore,
        joinAnchorStore: anchorStore,
        environment: .production,
        accountScope: EnrolTestSupport.userSubject,
        approvalBaseURL: CloudEnvironment.production.webURL.appendingPathComponent("devices/approve"),
        randomNonce: { EnrolTestSupport.nonceB }
      )

      await model.beginRequest()
      transport.mutate { rec in
        rec.state = .committed
        rec.approverCommit = commitA
        rec.approverSigningPublicKey = approver.publicKey.rawRepresentation
      }
      await model.pollOnce()
      transport.mutate { rec in
        rec.state = .revealed
        rec.approverNonce = EnrolTestSupport.nonceA
      }
      await model.pollOnce()
      if case .comparing = model.phase {} else {
        Issue.record("expected .comparing, got \(model.phase)")
      }

      model.confirmMismatch()
      #expect(model.phase == .mismatch)
      #expect(DeviceEnrolModel.mismatchMessage == "Don't approve it on the other device. Start again.")
      #expect(!model.isPollingActive)
      #expect(anchorStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == nil)
    }
  }

  @Test func qrCompletionAndDifferentAdmitterRecordNoAnchor() async throws {
    let clock = TestClock()
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let approver = Curve25519.Signing.PrivateKey()
    let otherApprover = Curve25519.Signing.PrivateKey()
    let requestID = EnrolTestSupport.requestUUID.uuidString.lowercased()

    do {
      let anchorStore = MemoryDeviceJoinAnchorStore()
      let roster = try EnrolTestSupport.signedRoster(approverKey: approver, macKeys: keys, cloudID: "viewer-qr")
      let transport = FakeJoinTransport(requestID: requestID)
      await withDependencies {
        $0.continuousClock = clock
        $0.date = .constant(EnrolTestSupport.baseDate)
        $0.uuid = .constant(EnrolTestSupport.requestUUID)
      } operation: {
        let model = DeviceEnrolModel(
          transport: transport,
          rosterReader: { .verified(roster) },
          deviceKeyStore: keyStore,
          joinAnchorStore: anchorStore,
          environment: .production,
          accountScope: EnrolTestSupport.userSubject,
          approvalBaseURL: CloudEnvironment.production.webURL.appendingPathComponent("devices/approve"),
          randomNonce: { EnrolTestSupport.nonceB }
        )
        await model.beginRequest()
        transport.mutate { $0.state = .completed }
        await model.pollOnce()
        #expect(model.phase == .enrolled(DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-qr")))
        #expect(anchorStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == nil)
      }
    }

    do {
      let anchorStore = MemoryDeviceJoinAnchorStore()
      let commitA = try DeviceRoster.joinCommit(nonce: EnrolTestSupport.nonceA)
      let roster = try EnrolTestSupport.signedRoster(
        approverKey: approver,
        macKeys: keys,
        cloudID: "viewer-other-admitter",
        extraApproverKey: otherApprover,
        admittedByExtra: true
      )
      let transport = FakeJoinTransport(requestID: requestID)
      await withDependencies {
        $0.continuousClock = clock
        $0.date = .constant(EnrolTestSupport.baseDate)
        $0.uuid = .constant(EnrolTestSupport.requestUUID)
      } operation: {
        let model = DeviceEnrolModel(
          transport: transport,
          rosterReader: { .verified(roster) },
          deviceKeyStore: keyStore,
          joinAnchorStore: anchorStore,
          environment: .production,
          accountScope: EnrolTestSupport.userSubject,
          approvalBaseURL: CloudEnvironment.production.webURL.appendingPathComponent("devices/approve"),
          randomNonce: { EnrolTestSupport.nonceB }
        )
        await model.beginRequest()
        transport.mutate { rec in
          rec.state = .committed
          rec.approverCommit = commitA
          rec.approverSigningPublicKey = approver.publicKey.rawRepresentation
        }
        await model.pollOnce()
        transport.mutate { rec in
          rec.state = .revealed
          rec.approverNonce = EnrolTestSupport.nonceA
        }
        await model.pollOnce()
        model.confirmMatches()
        transport.mutate { $0.state = .completed }
        await model.pollOnce()
        #expect(model.phase == .enrolled(DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-other-admitter")))
        #expect(anchorStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == nil)
      }
    }
  }

  @Test func qrMatrixHasFinderPatternsInExpectedOrientation() throws {
    let matrix = try #require(QRMatrix(text: "https://app.bossanova.dev/devices/approve#sample-payload"))
    #expect(matrix.width >= 21 && matrix.width == matrix.height)
    let size = matrix.width
    for corner in [(0, 0), (0, size - 7), (size - 7, 0)] {
      for i in 0..<7 {
        #expect(matrix.isDark(row: corner.0, col: corner.1 + i))
        #expect(matrix.isDark(row: corner.0 + 6, col: corner.1 + i))
        #expect(matrix.isDark(row: corner.0 + i, col: corner.1))
        #expect(matrix.isDark(row: corner.0 + i, col: corner.1 + 6))
      }
      #expect(matrix.isDark(row: corner.0 + 3, col: corner.1 + 3))
    }
    let bottomRightAllBorderDark = (0..<7).allSatisfy { i in
      matrix.isDark(row: size - 7, col: size - 7 + i)
        && matrix.isDark(row: size - 1, col: size - 7 + i)
        && matrix.isDark(row: size - 7 + i, col: size - 7)
        && matrix.isDark(row: size - 7 + i, col: size - 1)
    }
    #expect(!bottomRightAllBorderDark)
  }

  @Test("Keyless notice opens Settings Security & access and enrolled notice keeps web link @device-roster.AC295002")
  func noticeSwitchesCopyAndActionBetweenKeylessAndEnrolledAndRoutesToSecurity() throws {
    let fake = FakeBackend(
      FakeBackend.World.preview,
      capabilities: BackendCapabilities.all.subtracting([.machineContent, .sessionActions]))
    let tokens = EnrolTestSupport.tokens()
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let enrolmentStore = MemoryDeviceEnrolmentStore()
    let session = try #require(FakeBackend.World.preview.sessions.first { $0.id == "s-merge" })

    withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore(tokens)),
        local: { fake },
        moveViews: { _ in },
        enrolmentStore: enrolmentStore,
        deviceKeyStore: { _ in keyStore },
        joinAnchorStore: MemoryDeviceJoinAnchorStore(),
        enrolmentRefresher: { _, _ in .empty }
      )
      _ = account.initialBackend()
      let model = AppModel(account: account, preferences: UserDefaults(suiteName: "notice-\(UUID())")!)

      let keylessNotice = DeviceNotVerifiedNotice(model: model, session: session)
      #expect(!keylessNotice.isEnrolled)
      #expect(keylessNotice.message.contains("Settings → Security & access → Enrol this Mac"))
      #expect(keylessNotice.actionTitle == "Enrol this Mac…")
      keylessNotice.requestEnrolSettings()
      #expect(model.requestedSettingsPage == .security)

      let enrolled = DeviceEnrolment(deviceID: keys.deviceID, registryID: "reg-1")
      account.enrolled(enrolled, environment: .production, accountScope: EnrolTestSupport.userSubject)

      let enrolledSessionNotice = DeviceNotVerifiedNotice(model: model, session: session)
      #expect(enrolledSessionNotice.isEnrolled)
      #expect(
        enrolledSessionNotice.message
          == "This Mac is enrolled. Chats, terminals and transcripts on cloud machines open here in a later update; use the web app until then."
      )
      #expect(enrolledSessionNotice.actionTitle == "Open in browser")
      #expect(enrolledSessionNotice.destination == KeylessPage.Links(session, model: model).inBrowser)

      let enrolledAppNotice = DeviceNotVerifiedNotice(model: model)
      #expect(enrolledAppNotice.actionTitle == "Open web app")
    }
  }

  @Test("Enrol poll loop surfaces expiry, security and network errors with retry @device-roster.AC295001")
  func enrolModelPollLoopDrivesClockAndHandlesExpirySecurityAndNetworkErrors() async throws {
    let clock = TestClock()
    let keyStore = MemoryDeviceKeyStore()
    _ = try keyStore.loadOrCreate()
    let anchorStore = MemoryDeviceJoinAnchorStore()
    let requestID = EnrolTestSupport.requestUUID.uuidString.lowercased()
    let transport = FakeJoinTransport(requestID: requestID)

    await withDependencies {
      $0.continuousClock = clock
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let model = DeviceEnrolModel(
        transport: transport,
        rosterReader: { .empty },
        deviceKeyStore: keyStore,
        joinAnchorStore: anchorStore,
        environment: .production,
        accountScope: EnrolTestSupport.userSubject,
        approvalBaseURL: CloudEnvironment.production.webURL.appendingPathComponent("devices/approve"),
        randomNonce: { EnrolTestSupport.nonceB }
      )

      await model.beginRequest()
      #expect(model.isPollingActive)

      let pollTask = Task { await model.pollWhileVisible() }
      transport.failNext(with: BackendError(.offline, "offline"))
      await clock.advance(by: .seconds(2))
      #expect(model.phase == .networkError("offline"))
      #expect(model.isPollingActive)

      await clock.advance(by: .seconds(2))
      if case .waiting = model.phase {} else {
        Issue.record("expected recovery to .waiting, got \(model.phase)")
      }
      #expect(transport.counts.get >= 2)

      transport.mutate { $0.state = .expired }
      await clock.advance(by: .seconds(2))
      #expect(model.phase == .expired)
      #expect(!model.isPollingActive)
      await pollTask.value

      await model.beginRequest()
      transport.mutate { $0.requesterPayload = Data("tampered".utf8) }
      await model.pollOnce()
      #expect(model.phase == .securityError)
      #expect(!model.isPollingActive)
    }
  }

  @Test func crossAccountEnrolmentDoesNotPoisonActiveAccount() async throws {
    let clock = TestClock()
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)
    let scopeA = "user_account_a"
    let scopeB = "user_account_b"
    let tokensA = EnrolTestSupport.tokens(environment: .production, subject: scopeA)
    let tokensB = EnrolTestSupport.tokens(environment: .production, subject: scopeB)
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let enrolmentStore = MemoryDeviceEnrolmentStore()
    let anchorStore = MemoryDeviceJoinAnchorStore()
    let approver = Curve25519.Signing.PrivateKey()
    let commitA = try DeviceRoster.joinCommit(nonce: EnrolTestSupport.nonceA)
    let rosterA = try EnrolTestSupport.signedRoster(
      userScope: scopeA,
      approverKey: approver,
      macKeys: keys,
      cloudID: "viewer-account-a"
    )
    let requestID = EnrolTestSupport.requestUUID.uuidString.lowercased()
    let transport = FakeJoinTransport(requestID: requestID)

    let accountAAdoptGate = AsyncStream<Void>.makeStream()
    let accountAAdoptStarted = AsyncStream<Void>.makeStream()
    let accountBRefreshGate = AsyncStream<Void>.makeStream()
    let accountBRefreshCancelled = Mutex(false)
    let accountAReadCount = Mutex(0)

    try await withDependencies {
      $0.backend = router
      $0.continuousClock = clock
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore(tokensA)),
        local: { fake },
        moveViews: { _ in },
        enrolmentStore: enrolmentStore,
        deviceKeyStore: { _ in keyStore },
        joinAnchorStore: anchorStore,
        enrolmentRefresher: { _, tokens in
          if tokens.subject == scopeA {
            let callIndex = accountAReadCount.withLock { c -> Int in
              c += 1
              return c
            }
            if callIndex == 1 {
              return .empty
            }
            accountAAdoptStarted.continuation.yield()
            for await _ in accountAAdoptGate.stream {
              break
            }
            return .verified(rosterA)
          }
          for await _ in accountBRefreshGate.stream {
            break
          }
          if Task.isCancelled {
            accountBRefreshCancelled.withLock { $0 = true }
          }
          return .empty
        }
      )

      let cloudA = try #require(account.initialBackend() as? CloudBackend)
      router.set(cloudA)
      await account.refreshTask?.value

      let enrolA = DeviceEnrolModel(
        transport: transport,
        rosterReader: {
          try await account.readVerifiedRoster(using: cloudA, environment: .production, accountScope: scopeA)
        },
        deviceKeyStore: keyStore,
        joinAnchorStore: anchorStore,
        environment: .production,
        accountScope: scopeA,
        approvalBaseURL: CloudEnvironment.production.webURL.appendingPathComponent("devices/approve"),
        randomNonce: { EnrolTestSupport.nonceB },
        onEnrolled: { [weak account] enrolment in
          account?.enrolled(enrolment, environment: .production, accountScope: scopeA)
        }
      )

      await enrolA.beginRequest()
      transport.mutate { rec in
        rec.state = .committed
        rec.approverCommit = commitA
        rec.approverSigningPublicKey = approver.publicKey.rawRepresentation
      }
      await enrolA.pollOnce()
      transport.mutate { rec in
        rec.state = .revealed
        rec.approverNonce = EnrolTestSupport.nonceA
      }
      await enrolA.pollOnce()
      transport.mutate { $0.state = .completed }
      await enrolA.pollOnce()

      enrolA.confirmMatches()
      for await _ in accountAAdoptStarted.stream {
        break
      }

      account.signOut()
      await account.adopt(tokensB)
      #expect(account.accountScope == scopeB)
      #expect((router.current as? CloudBackend)?.contentGate == .keyless)

      accountAAdoptGate.continuation.yield()
      accountAAdoptGate.continuation.finish()
      await enrolA.adoptTask?.value

      #expect(account.enrolment == nil)
      #expect(enrolmentStore.load(environment: .production, accountScope: scopeB) == nil)
      #expect(enrolmentStore.load(environment: .production, accountScope: scopeA) == nil)
      #expect((router.current as? CloudBackend)?.contentGate == .keyless)
      #expect(account.refreshTask?.isCancelled == false)

      let stray = DeviceEnrolment(deviceID: "dev_stray", registryID: "reg-stray")
      account.enrolled(stray, environment: .staging, accountScope: scopeB)
      account.enrolled(stray, environment: .production, accountScope: scopeA)
      #expect(account.enrolment == nil)
      #expect(enrolmentStore.load(environment: .production, accountScope: scopeB) == nil)

      accountBRefreshGate.continuation.yield()
      accountBRefreshGate.continuation.finish()
      await account.refreshTask?.value
      #expect(!accountBRefreshCancelled.withLock { $0 })
    }
  }

  @Test func staleAndConcurrentErrorsDoNotOverwriteNewerEnrolState() async throws {
    final class GatedJoinTransport: DeviceJoinTransport, Sendable {
      private struct State {
        var record: DeviceJoinRequestRecord?
        var onCreate: (@Sendable (Data) async throws -> DeviceJoinRequestRecord?)?
        var onGet: (@Sendable (String) async throws -> DeviceJoinRequestRecord?)?
        var onRespond: (@Sendable (String, Data) async throws -> DeviceJoinRequestRecord?)?
      }

      private let state = Mutex(State())

      func set(
        onCreate: (@Sendable (Data) async throws -> DeviceJoinRequestRecord?)? = nil,
        onGet: (@Sendable (String) async throws -> DeviceJoinRequestRecord?)? = nil,
        onRespond: (@Sendable (String, Data) async throws -> DeviceJoinRequestRecord?)? = nil
      ) {
        state.withLock { s in
          if let onCreate { s.onCreate = onCreate }
          if let onGet { s.onGet = onGet }
          if let onRespond { s.onRespond = onRespond }
        }
      }

      func createDeviceJoinRequest(requesterPayload: Data) async throws -> DeviceJoinRequestRecord? {
        let handler = state.withLock { $0.onCreate }
        return try await handler?(requesterPayload)
      }

      func getDeviceJoinRequest(id: String) async throws -> DeviceJoinRequestRecord? {
        let handler = state.withLock { $0.onGet }
        return try await handler?(id)
      }

      func respondDeviceJoinRequest(id: String, requesterNonce: Data) async throws -> DeviceJoinRequestRecord? {
        let handler = state.withLock { $0.onRespond }
        return try await handler?(id, requesterNonce)
      }
    }

    let clock = TestClock()
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let anchorStore = MemoryDeviceJoinAnchorStore()
    let approver = Curve25519.Signing.PrivateKey()
    let commitA = try DeviceRoster.joinCommit(nonce: EnrolTestSupport.nonceA)
    let roster = try EnrolTestSupport.signedRoster(approverKey: approver, macKeys: keys, cloudID: "viewer-race")
    let requestID = EnrolTestSupport.requestUUID.uuidString.lowercased()
    let expiresAt = EnrolTestSupport.baseDate.addingTimeInterval(600)

    await withDependencies {
      $0.continuousClock = clock
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let transport = GatedJoinTransport()
      let createStarted = AsyncStream<Void>.makeStream()
      let createRelease = AsyncStream<Void>.makeStream()
      let createAttempt = Mutex(0)
      transport.set(onCreate: { payload in
        let n = createAttempt.withLock { v -> Int in
          v += 1
          return v
        }
        if n == 1 {
          createStarted.continuation.yield()
          for await _ in createRelease.stream { break }
          throw BackendError(.failed, "canceled")
        }
        return DeviceJoinRequestRecord(id: requestID, requesterPayload: payload, state: .pending, expiresAt: expiresAt)
      })

      let model = DeviceEnrolModel(
        transport: transport,
        rosterReader: { .empty },
        deviceKeyStore: keyStore,
        joinAnchorStore: anchorStore,
        environment: .production,
        accountScope: EnrolTestSupport.userSubject,
        approvalBaseURL: CloudEnvironment.production.webURL.appendingPathComponent("devices/approve"),
        randomNonce: { EnrolTestSupport.nonceB }
      )

      model.start()
      let firstStart = model.startTask
      for await _ in createStarted.stream { break }
      model.confirmMismatch()
      #expect(model.phase == .mismatch)

      model.startAgain()
      await model.startTask?.value
      if case .waiting = model.phase {} else {
        Issue.record("expected .waiting for second attempt, got \(model.phase)")
      }
      #expect(model.isPollingActive)

      createRelease.continuation.yield()
      createRelease.continuation.finish()
      await firstStart?.value
      if case .waiting = model.phase {} else {
        Issue.record("stale beginRequest error overwrote .waiting: \(model.phase)")
      }
      #expect(model.isPollingActive)

      let poll1Started = AsyncStream<Void>.makeStream()
      let poll1Release = AsyncStream<Void>.makeStream()
      transport.set(onGet: { _ in
        poll1Started.continuation.yield()
        for await _ in poll1Release.stream { break }
        throw BackendError(.failed, "canceled")
      })

      let cancelledPoll = Task { await model.pollOnce() }
      for await _ in poll1Started.stream { break }
      cancelledPoll.cancel()
      poll1Release.continuation.yield()
      poll1Release.continuation.finish()
      await cancelledPoll.value
      if case .waiting = model.phase {} else {
        Issue.record("cancelled pollOnce error overwrote .waiting: \(model.phase)")
      }

      let poll2Started = AsyncStream<Void>.makeStream()
      let poll2Release = AsyncStream<Void>.makeStream()
      transport.set(onGet: { _ in
        poll2Started.continuation.yield()
        for await _ in poll2Release.stream { break }
        throw DeviceJoinRequester.Error.verificationFailed
      })

      let stalePoll = Task { await model.pollOnce() }
      for await _ in poll2Started.stream { break }
      let externalEnrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-ext")
      model.syncEnrolment(externalEnrolment)
      #expect(model.phase == .enrolled(externalEnrolment))

      poll2Release.continuation.yield()
      poll2Release.continuation.finish()
      await stalePoll.value
      #expect(model.phase == .enrolled(externalEnrolment))

      let adoptTransport = FakeJoinTransport(requestID: requestID)
      let adoptCallCount = Mutex(0)
      let secondAdoptStarted = AsyncStream<Void>.makeStream()
      let firstAdoptRelease = AsyncStream<Void>.makeStream()
      let secondAdoptRelease = AsyncStream<Void>.makeStream()

      let raceModel = DeviceEnrolModel(
        transport: adoptTransport,
        rosterReader: {
          let call = adoptCallCount.withLock { c -> Int in
            c += 1
            return c
          }
          if call == 1 {
            for await _ in firstAdoptRelease.stream { break }
            return .verified(roster)
          }
          secondAdoptStarted.continuation.yield()
          for await _ in secondAdoptRelease.stream { break }
          throw RosterError.badSignature
        },
        deviceKeyStore: keyStore,
        joinAnchorStore: anchorStore,
        environment: .production,
        accountScope: EnrolTestSupport.userSubject,
        approvalBaseURL: CloudEnvironment.production.webURL.appendingPathComponent("devices/approve"),
        randomNonce: { EnrolTestSupport.nonceB }
      )

      await raceModel.beginRequest()
      adoptTransport.mutate { rec in
        rec.state = .committed
        rec.approverCommit = commitA
        rec.approverSigningPublicKey = approver.publicKey.rawRepresentation
      }
      await raceModel.pollOnce()
      adoptTransport.mutate { rec in
        rec.state = .revealed
        rec.approverNonce = EnrolTestSupport.nonceA
      }
      await raceModel.pollOnce()
      adoptTransport.mutate { $0.state = .completed }
      await raceModel.pollOnce()

      raceModel.confirmMatches()
      let adoptTask = raceModel.adoptTask
      let concurrentPoll = Task { await raceModel.pollOnce() }
      for await _ in secondAdoptStarted.stream { break }

      firstAdoptRelease.continuation.yield()
      firstAdoptRelease.continuation.finish()
      await adoptTask?.value

      let expectedEnrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-race")
      #expect(raceModel.phase == .enrolled(expectedEnrolment))

      secondAdoptRelease.continuation.yield()
      secondAdoptRelease.continuation.finish()
      await concurrentPoll.value
      #expect(raceModel.phase == .enrolled(expectedEnrolment))
    }
  }

  @Test func cloudDeviceEnrolSectionDefersModelInitAndKeychainReads() async throws {
    final class CountingDeviceKeyStore: DeviceKeyStore, Sendable {
      private let inner: MemoryDeviceKeyStore
      private let counts = Mutex<(load: Int, loadOrCreate: Int)>((0, 0))

      init(_ keys: DeviceKeys?) {
        self.inner = MemoryDeviceKeyStore(keys)
      }

      var loadCount: Int { counts.withLock { $0.load } }
      var loadOrCreateCount: Int { counts.withLock { $0.loadOrCreate } }

      func load() throws -> DeviceKeys? {
        counts.withLock { $0.load += 1 }
        return try inner.load()
      }

      func loadOrCreate() throws -> DeviceKeys {
        counts.withLock { $0.loadOrCreate += 1 }
        return try inner.loadOrCreate()
      }

      func delete() throws {
        try inner.delete()
      }
    }

    let seedStore = MemoryDeviceKeyStore()
    let keys = try seedStore.loadOrCreate()
    let keyStore = CountingDeviceKeyStore(keys)
    let keyStoreFactoryCalls = Mutex(0)
    let hostNameCalls = Mutex(0)
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)
    let tokensA = EnrolTestSupport.tokens(environment: .production, subject: "user_redraw_a")
    let tokensB = EnrolTestSupport.tokens(environment: .production, subject: "user_redraw_b")
    let requestID = EnrolTestSupport.requestUUID.uuidString.lowercased()
    let transport = FakeJoinTransport(requestID: requestID)

    try await withDependencies {
      $0.backend = router
      $0.continuousClock = TestClock()
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore(tokensA)),
        local: { fake },
        moveViews: { _ in },
        enrolmentStore: MemoryDeviceEnrolmentStore(),
        deviceKeyStore: { _ in
          keyStoreFactoryCalls.withLock { $0 += 1 }
          return keyStore
        },
        joinAnchorStore: MemoryDeviceJoinAnchorStore(),
        enrolmentRefresher: { _, _ in throw BackendError(.offline, "offline") }
      )
      let cloudKeyless = try #require(account.initialBackend() as? CloudBackend)
      router.set(cloudKeyless)
      let appModel = AppModel(account: account, preferences: UserDefaults(suiteName: "enrol-redraw-\(UUID())")!)

      for _ in 0..<5 {
        _ = CloudDeviceEnrolSection(model: appModel, account: account, cloud: cloudKeyless)
      }
      #expect(keyStoreFactoryCalls.withLock { $0 } == 0)
      #expect(keyStore.loadCount == 0)

      let enrol = DeviceEnrolModel(
        transport: transport,
        rosterReader: { .empty },
        deviceKeyStore: keyStore,
        joinAnchorStore: MemoryDeviceJoinAnchorStore(),
        environment: .production,
        accountScope: "user_redraw_a",
        approvalBaseURL: CloudEnvironment.production.webURL.appendingPathComponent("devices/approve"),
        resolveHostName: {
          hostNameCalls.withLock { $0 += 1 }
          return "Studio"
        },
        randomNonce: { EnrolTestSupport.nonceB }
      )
      #expect(keyStore.loadCount == 0)
      #expect(hostNameCalls.withLock { $0 } == 0)
      #expect(enrol.fingerprint == nil)

      await enrol.loadFingerprint()
      #expect(keyStore.loadCount == 1)
      #expect(hostNameCalls.withLock { $0 } == 0)
      #expect(enrol.fingerprint == keys.fingerprint)

      await enrol.beginRequest()
      #expect(hostNameCalls.withLock { $0 } == 1)

      let idKeyless1 = CloudDeviceEnrolSection.Identity(account: account, cloud: cloudKeyless)
      let idKeyless2 = CloudDeviceEnrolSection.Identity(account: account, cloud: cloudKeyless)
      #expect(idKeyless1 == idKeyless2)

      let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "reg-1")
      account.enrolled(enrolment, environment: .production, accountScope: "user_redraw_a")
      let cloudEnrolled = try #require(router.current as? CloudBackend)
      let idEnrolled = CloudDeviceEnrolSection.Identity(account: account, cloud: cloudEnrolled)
      #expect(idEnrolled != idKeyless1)

      await account.adopt(tokensB)
      let cloudB = try #require(router.current as? CloudBackend)
      let idAccountB = CloudDeviceEnrolSection.Identity(account: account, cloud: cloudB)
      #expect(idAccountB != idKeyless1)
      #expect(idAccountB != idEnrolled)
    }
  }

  @Test func cancelPendingTasksWhileStartingResetsToIdleSoReopenCanStartAgain() async throws {
    let clock = TestClock()
    let keyStore = MemoryDeviceKeyStore()
    _ = try keyStore.loadOrCreate()
    let anchorStore = MemoryDeviceJoinAnchorStore()
    let requestID = EnrolTestSupport.requestUUID.uuidString.lowercased()
    let transport = FakeJoinTransport(requestID: requestID)
    let resolveStarted = AsyncStream<Void>.makeStream()
    let resolveRelease = AsyncStream<Void>.makeStream()
    let hostCalls = Mutex(0)

    await withDependencies {
      $0.continuousClock = clock
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let enrol = DeviceEnrolModel(
        transport: transport,
        rosterReader: { .empty },
        deviceKeyStore: keyStore,
        joinAnchorStore: anchorStore,
        environment: .production,
        accountScope: EnrolTestSupport.userSubject,
        approvalBaseURL: CloudEnvironment.production.webURL.appendingPathComponent("devices/approve"),
        resolveHostName: {
          let call = hostCalls.withLock { count -> Int in
            count += 1
            return count
          }
          if call == 1 {
            resolveStarted.continuation.yield()
            resolveStarted.continuation.finish()
            for await _ in resolveRelease.stream { break }
          }
          return "Studio"
        },
        randomNonce: { EnrolTestSupport.nonceB }
      )

      enrol.start()
      #expect(enrol.phase == .starting)
      let cancelledStartTask = enrol.startTask
      for await _ in resolveStarted.stream { break }

      enrol.cancelPendingTasks()
      #expect(enrol.phase == .idle)
      #expect(enrol.startTask == nil)
      #expect(!enrol.isPollingActive)

      resolveRelease.continuation.yield()
      resolveRelease.continuation.finish()
      await cancelledStartTask?.value
      #expect(enrol.phase == .idle)
      #expect(transport.counts.create == 0)

      enrol.start()
      await enrol.startTask?.value
      if case .waiting(let startedID, _) = enrol.phase {
        #expect(startedID == requestID)
      } else {
        Issue.record("expected .waiting after restarting, got \(enrol.phase)")
      }
      #expect(enrol.startTask == nil)
      #expect(transport.counts.create == 1)
    }
  }

  @Test("A reset past this Mac's pin fails closed, shows its date and fingerprint, and Trust this reset re-pins and forgets the revoked keys @device-roster.AC302007")
  func pendingResetFailsClosedAndTrustForgetsRevokedKeys() async throws {
    let fake = FakeBackend.preview()
    let tokens = EnrolTestSupport.tokens()
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let approver = Curve25519.Signing.PrivateKey()
    let stored = DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-reg-01")
    let revokedRoster = try EnrolTestSupport.signedRoster(approverKey: approver, macKeys: keys, revoked: true)
    let reset = RosterReset(
      seq: revokedRoster.head.seq + 1,
      hash: Data(repeating: 9, count: 32),
      createdAt: 1_800_000_000,
      deviceID: "dev_new",
      deviceKind: .browser,
      fingerprint: "ABCD-EFGH-IJKL-MNOP",
      isPending: true
    )
    let pending = PendingRosterReset(reset: reset, roster: revokedRoster, records: [])
    let enrolmentStore = MemoryDeviceEnrolmentStore(stored, environment: .production, accountScope: EnrolTestSupport.userSubject)
    let router = BackendRouter(fake)
    let trusted = Mutex<[PendingRosterReset]>([])
    await withDependencies { $0.backend = router } operation: {
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore(tokens)),
        local: { fake },
        moveViews: { _ in },
        enrolmentStore: enrolmentStore,
        deviceKeyStore: { _ in keyStore },
        joinAnchorStore: MemoryDeviceJoinAnchorStore(),
        enrolmentRefresher: { _, _ in .pendingReset(pending) },
        resetTruster: { _, _, pending in
          trusted.withLock { $0.append(pending) }
          return revokedRoster
        }
      )
      router.set(account.initialBackend())
      await account.refreshTask?.value
      #expect(account.pendingReset == pending)
      #expect(account.enrolment == nil)
      #expect((router.current as? CloudBackend)?.contentGate == .keyless)
      #expect(RosterResetNoticeSection.title(pending).hasPrefix("This account’s devices were reset on "))
      #expect(RosterResetNoticeSection.description(pending).contains("browser with fingerprint ABCD-EFGH-IJKL-MNOP"))
      #expect(trusted.withLock { $0.isEmpty })

      account.trustPendingReset()
      #expect(trusted.withLock { $0 } == [pending])
      #expect(account.pendingReset == nil)
      #expect((try? keyStore.load()) == nil)
      #expect(enrolmentStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == nil)
    }
  }
}

/// This Mac's daemon as the enrol model sees it: approving or refusing the app's own request, and
/// naming its own roster device (`ownDeviceID` nil stands for a daemon too old to name one).
private final class FakeLocalApprover: LocalDeviceApprover, Sendable {
  struct Refused: Error {}

  private let state = Mutex<(trusted: Bool, calls: [(id: String, payload: String)], identityCalls: Int)>((false, [], 0))
  private let onApprove: @Sendable () -> Void
  private let ownDeviceID: String?

  init(trusted: Bool, ownDeviceID: String? = nil, onApprove: @escaping @Sendable () -> Void = {}) {
    self.onApprove = onApprove
    self.ownDeviceID = ownDeviceID
    state.withLock { $0.trusted = trusted }
  }

  var calls: [(id: String, payload: String)] { state.withLock { $0.calls } }
  var identityCalls: Int { state.withLock { $0.identityCalls } }

  func trust() { state.withLock { $0.trusted = true } }

  func ownRosterDeviceID() async throws -> String? {
    state.withLock { $0.identityCalls += 1 }
    return ownDeviceID
  }

  func approveOwnDeviceJoin(id: String, requesterPayload: String) async throws {
    let trusted = state.withLock { s -> Bool in
      s.calls.append((id, requesterPayload))
      return s.trusted
    }
    guard trusted else { throw Refused() }
    onApprove()
  }
}

@MainActor
@Suite struct DeviceAutoEnrolTests {
  let requestID = EnrolTestSupport.requestUUID.uuidString.lowercased()

  fileprivate func enrolModel(
    transport: FakeJoinTransport,
    keyStore: MemoryDeviceKeyStore,
    roster: @escaping @Sendable () -> RosterRead,
    approver: FakeLocalApprover,
    anchorStore: MemoryDeviceJoinAnchorStore = MemoryDeviceJoinAnchorStore(),
    localRetryPolls: Int = 8,
    onEnrolled: @escaping @MainActor (DeviceEnrolment) -> Void = { _ in }
  ) -> DeviceEnrolModel {
    DeviceEnrolModel(
      transport: transport,
      rosterReader: { roster() },
      deviceKeyStore: keyStore,
      joinAnchorStore: anchorStore,
      environment: .production,
      accountScope: EnrolTestSupport.userSubject,
      approvalBaseURL: CloudEnvironment.production.webURL.appendingPathComponent("devices/approve"),
      randomNonce: { EnrolTestSupport.nonceB },
      localApprover: approver,
      localRetryPolls: localRetryPolls,
      onEnrolled: onEnrolled
    )
  }

  @Test("A trusted local daemon approves this Mac with no code to compare @device-roster.AC302101")
  func trustedDaemonApprovesWithoutComparison() async throws {
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let roster = try EnrolTestSupport.signedRoster(approverKey: Curve25519.Signing.PrivateKey(), macKeys: keys, cloudID: "viewer-local")
    let transport = FakeJoinTransport(requestID: requestID)
    let approver = FakeLocalApprover(trusted: true) { transport.mutate { $0.state = .completed } }
    var adopted: [DeviceEnrolment] = []

    try await withDependencies {
      $0.continuousClock = TestClock()
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let model = enrolModel(transport: transport, keyStore: keyStore, roster: { .verified(roster) }, approver: approver) {
        adopted.append($0)
      }
      await model.beginRequest()

      let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-local")
      #expect(model.phase == .enrolled(enrolment))
      #expect(adopted == [enrolment])
      #expect(transport.counts.respond == 0)
      #expect(!model.isLocalApprovalRefused)
      let call = try #require(approver.calls.first)
      #expect(approver.calls.count == 1)
      #expect(call.id == requestID)
      let payload = try DeviceRoster.decodeJoinPayload(call.payload)
      #expect(payload.requestID == requestID)
      #expect(payload.signingPub == keys.signingPublicKey)
      #expect(payload.sealingPub == keys.sealingPublicKey)
    }
  }

  /// Enrols through the local daemon, which names itself as `ownDeviceID`, and returns the anchor
  /// store it wrote to and the approver.
  private func enrolThroughLocalDaemon(
    ownDeviceID: String?,
    approverKey: Curve25519.Signing.PrivateKey
  ) async throws -> (anchor: MemoryDeviceJoinAnchorStore, approver: FakeLocalApprover, model: DeviceEnrolModel) {
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let roster = try EnrolTestSupport.signedRoster(approverKey: approverKey, macKeys: keys, cloudID: "viewer-local")
    let transport = FakeJoinTransport(requestID: requestID)
    let approver = FakeLocalApprover(trusted: true, ownDeviceID: ownDeviceID) {
      transport.mutate { $0.state = .completed }
    }
    let anchorStore = MemoryDeviceJoinAnchorStore()
    let model = try await withDependencies {
      $0.continuousClock = TestClock()
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let model = enrolModel(
        transport: transport, keyStore: keyStore, roster: { .verified(roster) }, approver: approver, anchorStore: anchorStore
      )
      await model.beginRequest()
      #expect(model.phase == .enrolled(DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-local")))
      #expect(transport.counts.respond == 0)
      return model
    }
    return (anchorStore, approver, model)
  }

  @Test("A local approval pins the admitting daemon's signing key as the join anchor @device-roster.AC302101")
  func localApprovalAnchorsTheAdmittingDaemon() async throws {
    let daemonKey = Curve25519.Signing.PrivateKey()
    let daemonPub = daemonKey.publicKey.rawRepresentation
    let (anchorStore, approver, _) = try await enrolThroughLocalDaemon(
      ownDeviceID: try DeviceRoster.deviceID(daemonPub),
      approverKey: daemonKey
    )
    #expect(approver.identityCalls == 1)
    #expect(anchorStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == daemonPub)
  }

  @Test("A daemon that names a device other than the admitter pins nothing")
  func localApprovalByAnotherAdmitterPinsNothing() async throws {
    let otherID = try DeviceRoster.deviceID(Curve25519.Signing.PrivateKey().publicKey.rawRepresentation)
    let (anchorStore, approver, _) = try await enrolThroughLocalDaemon(
      ownDeviceID: otherID,
      approverKey: Curve25519.Signing.PrivateKey()
    )
    #expect(approver.identityCalls == 1)
    #expect(anchorStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == nil)
  }

  @Test("A daemon too old to name its device enrols this Mac with no anchor, as before")
  func localApprovalByAnUnnamedDaemonPinsNothing() async throws {
    let (anchorStore, approver, _) = try await enrolThroughLocalDaemon(
      ownDeviceID: nil,
      approverKey: Curve25519.Signing.PrivateKey()
    )
    #expect(approver.identityCalls == 1)
    #expect(anchorStore.load(environment: .production, accountScope: EnrolTestSupport.userSubject) == nil)
  }

  @Test("An untrusted local daemon's refusal leaves the request for another device, and a later trusted daemon approves it @device-roster.AC302102")
  func untrustedDaemonRefusalFallsBackToAnotherDevice() async throws {
    let clock = TestClock()
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let roster = try EnrolTestSupport.signedRoster(approverKey: Curve25519.Signing.PrivateKey(), macKeys: keys, cloudID: "viewer-later")
    let transport = FakeJoinTransport(requestID: requestID)
    let approved = Mutex(false)
    let approver = FakeLocalApprover(trusted: false) {
      approved.withLock { $0 = true }
      transport.mutate { $0.state = .completed }
    }

    await withDependencies {
      $0.continuousClock = clock
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let model = enrolModel(
        transport: transport,
        keyStore: keyStore,
        roster: { approved.withLock { $0 } ? .verified(roster) : .empty },
        approver: approver,
        localRetryPolls: 2
      )
      await model.beginRequest()

      if case .waiting(let waitingID, _) = model.phase {
        #expect(waitingID == requestID)
      } else {
        Issue.record("expected the request to wait for another device, got \(model.phase)")
      }
      #expect(model.isLocalApprovalRefused)
      #expect(model.isPollingActive)
      #expect(model.ownRequestIDs == [requestID])
      #expect(approver.calls.count == 1)

      let pollTask = Task { await model.pollWhileVisible() }
      await clock.advance(by: .seconds(2))
      #expect(approver.calls.count == 1)
      approver.trust()
      await clock.advance(by: .seconds(2))
      #expect(approver.calls.count == 2)
      #expect(model.phase == .enrolled(DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-later")))
      #expect(transport.counts.respond == 0)
      await pollTask.value
    }
  }

  fileprivate func signedInAppModel(
    keyStore: MemoryDeviceKeyStore,
    roster: @escaping @Sendable () -> RosterRead,
    approver: FakeLocalApprover,
    router: BackendRouter,
    fake: FakeBackend
  ) throws -> (AppModel, AccountModel, CloudBackend) {
    let account = AccountModel(
      auth: CloudAuth(store: MemoryTokenStore(EnrolTestSupport.tokens())),
      local: { fake },
      moveViews: { _ in },
      enrolmentStore: MemoryDeviceEnrolmentStore(),
      deviceKeyStore: { _ in keyStore },
      joinAnchorStore: MemoryDeviceJoinAnchorStore(),
      enrolmentRefresher: { _, _ in roster() }
    )
    let cloud = try #require(account.initialBackend() as? CloudBackend)
    router.set(cloud)
    let model = AppModel(account: account, preferences: UserDefaults(suiteName: "auto-enrol-\(UUID())")!)
    model.thisMachine = fake
    model.localDeviceApprover = approver
    return (model, account, cloud)
  }

  @Test("Signing in enrols this Mac through its trusted daemon by itself and opens nothing @device-roster.AC302101")
  func signInEnrolsThroughTrustedDaemon() async throws {
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let roster = try EnrolTestSupport.signedRoster(approverKey: Curve25519.Signing.PrivateKey(), macKeys: keys, cloudID: "viewer-auto")
    let transport = FakeJoinTransport(requestID: requestID)
    let approved = Mutex(false)
    let approver = FakeLocalApprover(trusted: true) {
      approved.withLock { $0 = true }
      transport.mutate { $0.state = .completed }
    }
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)

    try await withDependencies {
      $0.backend = router
      $0.continuousClock = TestClock()
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let (model, account, cloud) = try signedInAppModel(
        keyStore: keyStore,
        roster: { approved.withLock { $0 } ? .verified(roster) : .empty },
        approver: approver,
        router: router,
        fake: fake
      )
      await model.enrolAutomatically(cloud: cloud, transport: transport)

      let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-auto")
      #expect(account.enrolment == enrolment)
      #expect((router.current as? CloudBackend)?.contentGate.enrolment == enrolment)
      #expect(model.settingsOpenRequest == 0)
      #expect(model.requestedSettingsPage == nil)
      #expect(approver.calls.count == 1)
      model.deviceEnrol?.stopPolling()
    }
  }

  @Test("With no trusted daemon, signing in starts enrolment once and opens Security & access @device-roster.AC302103")
  func signInWithoutTrustedDaemonStartsEnrolmentAndOpensSecurity() async throws {
    let keyStore = MemoryDeviceKeyStore()
    _ = try keyStore.loadOrCreate()
    let transport = FakeJoinTransport(requestID: requestID)
    let approver = FakeLocalApprover(trusted: false)
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)

    try await withDependencies {
      $0.backend = router
      $0.continuousClock = TestClock()
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let (model, account, cloud) = try signedInAppModel(keyStore: keyStore, roster: { .empty }, approver: approver, router: router, fake: fake)
      await model.enrolAutomatically(cloud: cloud, transport: transport)

      let enrol = try #require(model.deviceEnrol)
      if case .waiting(let waitingID, _) = enrol.phase {
        #expect(waitingID == requestID)
      } else {
        Issue.record("expected a live request waiting for another device, got \(enrol.phase)")
      }
      #expect(transport.counts.create == 1)
      #expect(model.settingsOpenRequest == 1)
      #expect(model.requestedSettingsPage == .security)
      #expect(account.enrolment == nil)
      #expect(model.deviceEnrolModel(account: account, cloud: cloud) === enrol)

      await model.enrolAutomatically(cloud: cloud, transport: transport)
      #expect(transport.counts.create == 1)
      #expect(model.settingsOpenRequest == 1)
      enrol.stopPolling()
    }
  }

  @Test func anUnapprovedRefusalStartsOneApprovalRequest() async throws {
    let keyStore = MemoryDeviceKeyStore()
    _ = try keyStore.loadOrCreate()
    let transport = FakeJoinTransport(requestID: requestID)
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)

    try await withDependencies {
      $0.backend = router
      $0.continuousClock = TestClock()
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let (model, _, cloud) = try signedInAppModel(
        keyStore: keyStore, roster: { .empty }, approver: FakeLocalApprover(trusted: false), router: router, fake: fake)
      model.requestDeviceApproval(cloud: cloud, transport: transport)
      model.requestDeviceApproval(cloud: cloud, transport: transport)
      let enrol = try #require(model.deviceEnrol)
      await enrol.startTask?.value
      model.requestDeviceApproval(cloud: cloud, transport: transport)
      await enrol.startTask?.value

      if case .waiting(let waitingID, _) = enrol.phase {
        #expect(waitingID == requestID)
      } else {
        Issue.record("expected a live request waiting for another device, got \(enrol.phase)")
      }
      #expect(transport.counts.create == 1)
      enrol.stopPolling()
    }
  }

  @Test func anEnrolledMacStartsNoApprovalRequest() async throws {
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let transport = FakeJoinTransport(requestID: requestID)
    let fake = FakeBackend.preview()
    let router = BackendRouter(fake)

    try await withDependencies {
      $0.backend = router
      $0.continuousClock = TestClock()
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let (model, account, cloud) = try signedInAppModel(
        keyStore: keyStore, roster: { .empty }, approver: FakeLocalApprover(trusted: false), router: router, fake: fake)
      let enrol = model.deviceEnrolModel(account: account, cloud: cloud, transport: transport)
      account.enrolled(
        DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-elsewhere"),
        environment: try #require(account.environment), accountScope: try #require(account.accountScope))
      try #require(account.enrolment != nil)

      model.requestDeviceApproval(cloud: cloud, transport: transport)
      await enrol.startTask?.value
      #expect(transport.counts.create == 0)
    }
  }

  @Test("Join requests notify while the app is in the background, and this Mac's own request never asks @device-roster.AC302104")
  func backgroundJoinRequestsNotifyButOwnRequestDoesNot() async throws {
    let keyStore = MemoryDeviceKeyStore()
    _ = try keyStore.loadOrCreate()
    let transport = FakeJoinTransport(requestID: requestID)
    let approver = FakeLocalApprover(trusted: false)
    var world = FakeBackend.World()
    world.pendingDeviceJoins = [
      PendingDeviceJoin(id: requestID, requesterName: "Dave Example", deviceLabel: "Bossanova for Mac on Studio", deviceKind: "browser"),
      PendingDeviceJoin(id: "join-phone", requesterName: "Dave Example", deviceLabel: "Safari on iPhone", deviceKind: "browser"),
    ]
    let fake = FakeBackend(world)
    let router = BackendRouter(fake)

    try await withDependencies {
      $0.backend = router
      $0.continuousClock = TestClock()
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let (model, _, cloud) = try signedInAppModel(keyStore: keyStore, roster: { .empty }, approver: approver, router: router, fake: fake)
      model.isApplicationActive = { false }
      await model.enrolAutomatically(cloud: cloud, transport: transport)

      var deliveries: [DeviceJoinNotifier.Delivery] = []
      let notifier = DeviceJoinNotifier(model: model, deliver: { deliveries.append($0) }, requestAuthorization: {})
      notifier.start()
      defer { notifier.stop() }
      await model.refreshDeviceJoins()
      for _ in 0..<20 where deliveries.isEmpty {
        try await Task.sleep(for: .milliseconds(10))
      }

      #expect(model.pendingDeviceJoins.map(\.id) == ["join-phone"])
      #expect(model.pendingDeviceJoin == nil)
      #expect(deliveries.map(\.requestID) == ["join-phone"])
      #expect(deliveries.first?.title == "Dave Example wants to add Safari on iPhone")

      let opened = DeviceJoinNotifier.handleNotification(
        userInfo: [DeviceJoinNotifier.requestIDKey: "join-phone"],
        model: model,
        activate: {}
      )
      #expect(opened)
      #expect(model.pendingDeviceJoin?.id == "join-phone")
      model.deviceEnrol?.stopPolling()
    }
  }

  @Test func unknownRosterEntryKindEntersUpgradeRequiredAndFlagsAccountRefresh() async throws {
    let clock = TestClock()
    let keyStore = MemoryDeviceKeyStore()
    let keys = try keyStore.loadOrCreate()
    let anchorStore = MemoryDeviceJoinAnchorStore()
    let approver = Curve25519.Signing.PrivateKey()
    let commitA = try DeviceRoster.joinCommit(nonce: EnrolTestSupport.nonceA)
    let requestID = EnrolTestSupport.requestUUID.uuidString.lowercased()
    let transport = FakeJoinTransport(requestID: requestID)

    await withDependencies {
      $0.continuousClock = clock
      $0.date = .constant(EnrolTestSupport.baseDate)
      $0.uuid = .constant(EnrolTestSupport.requestUUID)
    } operation: {
      let model = DeviceEnrolModel(
        transport: transport,
        rosterReader: { throw RosterError.unknownEntryKind },
        deviceKeyStore: keyStore,
        joinAnchorStore: anchorStore,
        environment: .production,
        accountScope: EnrolTestSupport.userSubject,
        approvalBaseURL: CloudEnvironment.production.webURL.appendingPathComponent("devices/approve"),
        randomNonce: { EnrolTestSupport.nonceB }
      )

      await model.beginRequest()
      transport.mutate { rec in
        rec.state = .committed
        rec.approverCommit = commitA
        rec.approverSigningPublicKey = approver.publicKey.rawRepresentation
      }
      await model.pollOnce()
      transport.mutate { rec in
        rec.state = .revealed
        rec.approverNonce = EnrolTestSupport.nonceA
      }
      await model.pollOnce()
      model.confirmMatches()
      transport.mutate { $0.state = .completed }
      await model.pollOnce()

      #expect(model.phase == .upgradeRequired)
      #expect(!model.isPollingActive)
      #expect(DeviceEnrolModel.upgradeTitle == "Upgrade Bossanova")
      #expect(DeviceEnrolModel.upgradeMessage.contains("Upgrade Bossanova on this machine: your device roster uses a newer format"))
    }

    let fake = FakeBackend.preview()
    let tokens = EnrolTestSupport.tokens()
    let stored = DeviceEnrolment(deviceID: keys.deviceID, registryID: "viewer-reg-01")
    let enrolmentStore = MemoryDeviceEnrolmentStore(
      stored,
      environment: .production,
      accountScope: EnrolTestSupport.userSubject
    )
    let router = BackendRouter(fake)
    await withDependencies { $0.backend = router } operation: {
      let account = AccountModel(
        auth: CloudAuth(store: MemoryTokenStore(tokens)),
        local: { fake },
        moveViews: { _ in },
        enrolmentStore: enrolmentStore,
        deviceKeyStore: { _ in keyStore },
        joinAnchorStore: MemoryDeviceJoinAnchorStore(),
        enrolmentRefresher: { _, _ in throw RosterError.unknownEntryKind }
      )
      router.set(account.initialBackend())
      await account.refreshTask?.value
      #expect(account.isRosterUpgradeRequired)
      #expect(account.enrolment == stored)
      account.signOut()
      #expect(!account.isRosterUpgradeRequired)
    }
  }
}
