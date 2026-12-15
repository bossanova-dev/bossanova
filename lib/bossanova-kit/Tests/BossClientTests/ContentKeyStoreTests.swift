import BossCore
import BossProto
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Synchronization
import Testing

@testable import BossClient
@testable import BossCrypto

@Suite struct ContentKeyStoreTests {
  private struct Vectors: Decodable {
    struct WrapVector: Decodable {
      var name: String
      var ref: KeyRef
      var recipientDeviceID: String
      var recipientPrivateKey: String
      var recipientPublicKey: String
      var signerDeviceID: String
      var signerSeed: String
      var signerPublicKey: String
      var contentKey: String
      var box: String
      var signature: String
    }

    var wraps: [WrapVector]
  }

  private static let vectors: Vectors = {
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("lib/bossalib/contract/cloud/contentkey/testdata/vectors.json")
    let data = try! Data(contentsOf: url)
    return try! JSONDecoder().decode(Vectors.self, from: data)
  }()

  private static var vector: Vectors.WrapVector { vectors.wraps[0] }

  private static func hex(_ s: String) -> Data {
    var out = Data()
    out.reserveCapacity(s.count / 2)
    var index = s.startIndex
    while index < s.endIndex {
      let next = s.index(index, offsetBy: 2)
      out.append(UInt8(s[index..<next], radix: 16)!)
      index = next
    }
    return out
  }

  private static func makeTempDir() throws -> URL {
    let dir = FileManager.default.temporaryDirectory
      .appendingPathComponent("boss-content-keys-tests-\(UUID().uuidString)", isDirectory: true)
    try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    return dir
  }

  private static func recipientPrivateKey() throws -> Curve25519.KeyAgreement.PrivateKey {
    try Curve25519.KeyAgreement.PrivateKey(rawRepresentation: hex(vector.recipientPrivateKey))
  }

  private static func recipientPublicKey() throws -> Curve25519.KeyAgreement.PublicKey {
    try Curve25519.KeyAgreement.PublicKey(rawRepresentation: hex(vector.recipientPublicKey))
  }

  private static func makeDevice(
    id: String,
    kind: RosterDeviceKind = .mac,
    signingPub: Data = Data(repeating: 0x11, count: 32),
    sealingPub: Data = Data(),
    isActive: Bool = true
  ) -> RosterDevice {
    RosterDevice(
      id: id,
      kind: kind,
      label: "",
      signingPub: signingPub,
      sealingPub: sealingPub,
      cloudID: "",
      isActive: isActive,
      addedSeq: 0,
      addedAt: 1,
      revokedSeq: isActive ? nil : 1,
      addedBy: "dev_genesis"
    )
  }

  private static func testRoster(
    userScope: String = vector.ref.scopeID,
    genesisHash: Data = Data(repeating: 0x01, count: 32),
    head: RosterHead = RosterHead(seq: 0, hash: Data(repeating: 0x02, count: 32)),
    extraDevices: [RosterDevice] = [],
    mutateDevices: (inout [RosterDevice]) -> Void = { _ in }
  ) -> VerifiedRoster {
    var devices = [
      makeDevice(id: vector.signerDeviceID, signingPub: hex(vector.signerPublicKey)),
      makeDevice(
        id: vector.recipientDeviceID,
        signingPub: Data(repeating: 0x22, count: 32),
        sealingPub: hex(vector.recipientPublicKey)
      ),
    ] + extraDevices
    mutateDevices(&devices)
    return VerifiedRoster(
      userScope: userScope,
      genesisHash: genesisHash,
      head: head,
      devices: devices
    )
  }

  private static func protoScope(_ kind: ContentKeyScopeKind) -> Bossanova_V1_ContentKeyScope {
    switch kind {
    case .unspecified: .unspecified
    case .user: .user
    case .organization: .organization
    }
  }

  private static func makeWireWrap(from wrap: BossCrypto.ContentKeyWrap) -> Bossanova_V1_ContentKeyWrap {
    var wire = Bossanova_V1_ContentKeyWrap()
    var keyRef = Bossanova_V1_ContentKeyRef()
    keyRef.scopeKind = protoScope(wrap.ref.scopeKind)
    keyRef.scopeID = wrap.ref.scopeID
    keyRef.keyVersion = wrap.ref.version
    wire.keyRef = keyRef
    wire.recipientDeviceID = wrap.recipientDeviceID
    wire.signerDeviceID = wrap.signerDeviceID
    wire.wrapBox = wrap.box
    wire.signature = wrap.signature
    return wire
  }

  private static func vectorWireWrap() -> Bossanova_V1_ContentKeyWrap {
    makeWireWrap(
      from: BossCrypto.ContentKeyWrap(
        ref: vector.ref,
        recipientDeviceID: vector.recipientDeviceID,
        signerDeviceID: vector.signerDeviceID,
        box: hex(vector.box),
        signature: hex(vector.signature)
      )
    )
  }

  private static func wrapKey(
    _ keyBytes: Data,
    ref: KeyRef,
    recipientDeviceID: String = vector.recipientDeviceID,
    recipientPublicKey: Curve25519.KeyAgreement.PublicKey? = nil,
    signerDeviceID: String,
    signerPrivateKey: Curve25519.Signing.PrivateKey
  ) throws -> Bossanova_V1_ContentKeyWrap {
    let pub = try recipientPublicKey ?? Self.recipientPublicKey()
    let wrapped = try BossCrypto.ContentKeyWrap.wrap(
      key: keyBytes,
      ref: ref,
      recipientDeviceID: recipientDeviceID,
      recipientPublicKey: pub,
      signerDeviceID: signerDeviceID,
      signerPrivateKey: signerPrivateKey
    )
    return makeWireWrap(from: wrapped)
  }

  private struct WrapRequest: Equatable, Sendable {
    var recipientDeviceID: String
    var scope: ContentKeyScopeFilter?
    var pageToken: String
  }

  private struct StubError: Error, Equatable, Sendable {
    var message: String
  }

  private actor AsyncGate {
    private var entered = false
    private var released = false
    private var enterWaiters: [CheckedContinuation<Void, Never>] = []
    private var releaseWaiters: [CheckedContinuation<Void, Never>] = []

    func enterAndWait() async {
      entered = true
      let waiters = enterWaiters
      enterWaiters.removeAll()
      for waiter in waiters {
        waiter.resume()
      }
      if released {
        return
      }
      await withCheckedContinuation { continuation in
        releaseWaiters.append(continuation)
      }
    }

    func waitUntilEntered() async {
      if entered {
        return
      }
      await withCheckedContinuation { continuation in
        enterWaiters.append(continuation)
      }
    }

    func release() {
      released = true
      let waiters = releaseWaiters
      releaseWaiters.removeAll()
      for waiter in waiters {
        waiter.resume()
      }
    }
  }

  private final class MockContentKeyService: ContentKeyService, Sendable {
    typealias WrapsHandler = @Sendable (WrapRequest) async throws -> (
      wraps: [Bossanova_V1_ContentKeyWrap], nextPageToken: String
    )
    typealias RotationHandler = @Sendable (String) async throws -> (
      latestVersion: UInt32, isRotationDue: Bool
    )
    typealias OrganizationsHandler = @Sendable () async throws -> [Organization]

    private struct State: Sendable {
      var wrapRequests: [WrapRequest] = []
      var organizationsCallCount = 0
      var wrapsHandler: WrapsHandler
      var rotationHandler: RotationHandler
      var organizationsHandler: OrganizationsHandler
    }

    private let state: Mutex<State>

    init(
      wraps: @escaping WrapsHandler = { _ in ([], "") },
      rotation: @escaping RotationHandler = { _ in (0, false) },
      organizations: @escaping OrganizationsHandler = { [] }
    ) {
      self.state = Mutex(
        State(wrapsHandler: wraps, rotationHandler: rotation, organizationsHandler: organizations)
      )
    }

    func setWrapsHandler(_ handler: @escaping WrapsHandler) {
      state.withLock { $0.wrapsHandler = handler }
    }

    func setRotationHandler(_ handler: @escaping RotationHandler) {
      state.withLock { $0.rotationHandler = handler }
    }

    func setOrganizationsHandler(_ handler: @escaping OrganizationsHandler) {
      state.withLock { $0.organizationsHandler = handler }
    }

    var wrapRequests: [WrapRequest] {
      state.withLock { $0.wrapRequests }
    }

    var organizationsCallCount: Int {
      state.withLock { $0.organizationsCallCount }
    }

    func contentKeyWraps(
      recipientDeviceID: String,
      scope: ContentKeyScopeFilter?,
      pageToken: String
    ) async throws -> (wraps: [Bossanova_V1_ContentKeyWrap], nextPageToken: String) {
      let request = WrapRequest(
        recipientDeviceID: recipientDeviceID,
        scope: scope,
        pageToken: pageToken
      )
      let handler = state.withLock { current -> WrapsHandler in
        current.wrapRequests.append(request)
        return current.wrapsHandler
      }
      return try await handler(request)
    }

    func contentKeyRotationState(
      organizationID: String
    ) async throws -> (latestVersion: UInt32, isRotationDue: Bool) {
      let handler = state.withLock { $0.rotationHandler }
      return try await handler(organizationID)
    }

    func organizations() async throws -> [Organization] {
      let handler = state.withLock { current -> OrganizationsHandler in
        current.organizationsCallCount += 1
        return current.organizationsHandler
      }
      return try await handler()
    }
  }

  private final class MockOrgRosters: ContentKeyOrganizationRosters, Sendable {
    typealias StateHandler = @Sendable (String, VerifiedRoster) async throws -> VerifiedOrganizationRoster
    typealias PinHandler = @Sendable (String, String) async throws -> Bool

    private struct State: Sendable {
      var stateHandler: StateHandler
      var pinHandler: PinHandler
      var stateCallCount = 0
    }

    private let state: Mutex<State>

    init(
      state: @escaping StateHandler = { orgID, _ in
        throw StubError(message: "no org roster for \(orgID)")
      },
      hasPin: @escaping PinHandler = { _, _ in false }
    ) {
      self.state = Mutex(State(stateHandler: state, pinHandler: hasPin))
    }

    func setStateHandler(_ handler: @escaping StateHandler) {
      state.withLock { $0.stateHandler = handler }
    }

    func setPinHandler(_ handler: @escaping PinHandler) {
      state.withLock { $0.pinHandler = handler }
    }

    var stateCallCount: Int {
      state.withLock { $0.stateCallCount }
    }

    func verifiedState(
      organizationID: String,
      roster: VerifiedRoster
    ) async throws -> VerifiedOrganizationRoster {
      let handler = state.withLock { current -> StateHandler in
        current.stateCallCount += 1
        return current.stateHandler
      }
      return try await handler(organizationID, roster)
    }

    func hasPinnedHead(organizationID: String, userScope: String) async throws -> Bool {
      let handler = state.withLock { $0.pinHandler }
      return try await handler(organizationID, userScope)
    }
  }

  private final class FailingContentKeyScopeStore: ContentKeyScopeStore, Sendable {
    private let failContains: Bool
    private let failInsert: Bool
    private let backing = MemoryContentKeyScopeStore()

    init(failContains: Bool = false, failInsert: Bool = false) {
      self.failContains = failContains
      self.failInsert = failInsert
    }

    func contains(_ scope: HeldScope) throws -> Bool {
      if failContains {
        throw StubError(message: "blocked-read")
      }
      return try backing.contains(scope)
    }

    func insert(_ scopes: Set<HeldScope>) throws {
      if failInsert {
        throw StubError(message: "blocked-write")
      }
      try backing.insert(scopes)
    }
  }

  private static func makeStore(
    service: any ContentKeyService,
    organizations: any ContentKeyOrganizationRosters = MockOrgRosters(),
    heldScopes: any ContentKeyScopeStore = MemoryContentKeyScopeStore(),
    roster: VerifiedRoster = testRoster(),
    recipientDeviceID: String = vector.recipientDeviceID,
    recipientKey: Curve25519.KeyAgreement.PrivateKey? = nil
  ) throws -> ContentKeyStore {
    let key = try recipientKey ?? recipientPrivateKey()
    return ContentKeyStore(
      service: service,
      organizations: organizations,
      heldScopes: heldScopes,
      roster: roster,
      recipientDeviceID: recipientDeviceID,
      recipientKey: key
    )
  }

  @Test func unwrapsVectorForRecipientAndClearsCache() async throws {
    let service = MockContentKeyService(wraps: { _ in ([Self.vectorWireWrap()], "") })
    let store = try Self.makeStore(service: service)

    try await store.refresh()

    let expected = SymmetricKey(data: Self.hex(Self.vector.contentKey))
    #expect(await store.key(for: Self.vector.ref) == expected)
    #expect(service.wrapRequests == [
      WrapRequest(recipientDeviceID: Self.vector.recipientDeviceID, scope: nil, pageToken: "")
    ])

    await store.clear()
    #expect(await store.key(for: Self.vector.ref) == nil)
  }

  @Test func enrolledKeysOpenAKeyWrappedAfterTheFirstLoadAndThrottleMissRefreshes() async throws {
    let service = MockContentKeyService()
    let store = try Self.makeStore(service: service)
    let keys = EnrolledContentKeys {
      try await store.refresh()
      return store
    }
    await keys.prepare()
    service.setWrapsHandler { _ in ([Self.vectorWireWrap()], "") }

    #expect(await keys.key(for: Self.vector.ref) == Self.hex(Self.vector.contentKey))

    let requests = service.wrapRequests.count
    let unknown = KeyRef(scopeKind: .organization, scopeID: "org-unknown", version: 1)
    #expect(await keys.key(for: unknown) == nil)
    #expect(await keys.key(for: unknown) == nil)
    #expect(service.wrapRequests.count == requests)
  }

  @Test func enrolledKeysKeepLoadedKeysWhenAMissReloadFails() async throws {
    struct Unavailable: Error {}
    let service = MockContentKeyService(wraps: { _ in ([Self.vectorWireWrap()], "") })
    let keys = EnrolledContentKeys {
      let store = try Self.makeStore(service: service)
      try await store.refresh()
      return store
    }
    await keys.prepare()
    service.setWrapsHandler { _ in throw Unavailable() }

    let unknown = KeyRef(scopeKind: .organization, scopeID: "org-unknown", version: 1)
    #expect(await keys.key(for: unknown) == nil)
    #expect(await keys.key(for: Self.vector.ref) == Self.hex(Self.vector.contentKey))
  }

  @Test func enrolledKeysDropLoadedKeysWhenAMissReloadFindsTheDeviceInactive() async throws {
    let service = MockContentKeyService(wraps: { _ in ([Self.vectorWireWrap()], "") })
    let loads = Mutex(0)
    let keys = EnrolledContentKeys {
      let isFirstLoad = loads.withLock { count in
        count += 1
        return count == 1
      }
      guard isFirstLoad else { throw ContentKeyError.recipientNotActive }
      let store = try Self.makeStore(service: service)
      try await store.refresh()
      return store
    }
    await keys.prepare()
    #expect(await keys.key(for: Self.vector.ref) == Self.hex(Self.vector.contentKey))

    let unknown = KeyRef(scopeKind: .organization, scopeID: "org-unknown", version: 1)
    #expect(await keys.key(for: unknown) == nil)
    #expect(await keys.key(for: Self.vector.ref) == nil)
  }

  @Test func enrolledKeysMissReloadReadsARosterWithASignerEnrolledAfterLaunch() async throws {
    let service = MockContentKeyService()
    let loads = Mutex(0)
    let keys = EnrolledContentKeys {
      let isFirstLoad = loads.withLock { count in
        count += 1
        return count == 1
      }
      let roster = isFirstLoad
        ? Self.testRoster { $0.removeAll { $0.id == Self.vector.signerDeviceID } }
        : Self.testRoster()
      let store = try Self.makeStore(service: service, roster: roster)
      try await store.refresh()
      return store
    }
    await keys.prepare()
    service.setWrapsHandler { _ in ([Self.vectorWireWrap()], "") }

    #expect(await keys.key(for: Self.vector.ref) == Self.hex(Self.vector.contentKey))
    #expect(loads.withLock { $0 } == 2)
  }

  private final class LoadCount: Sendable {
    let value = Mutex(0)
  }

  private static func enrolledKeys(
    rosterMaxAge: Duration,
    later: @escaping @Sendable () throws -> VerifiedRoster
  ) -> (keys: EnrolledContentKeys, loads: LoadCount) {
    let service = MockContentKeyService(wraps: { _ in ([Self.vectorWireWrap()], "") })
    let loads = LoadCount()
    let keys = EnrolledContentKeys(rosterMaxAge: rosterMaxAge) {
      let isFirstLoad = loads.value.withLock { count in
        count += 1
        return count == 1
      }
      let roster = isFirstLoad ? Self.testRoster(extraDevices: [Self.makeDevice(id: "other-dev")]) : try later()
      let store = try Self.makeStore(service: service, roster: roster)
      try await store.refresh()
      return store
    }
    return (keys, loads)
  }

  @Test func enrolledKeysRereadAStaleRosterBeforeSealingSoARevokedHolderBlocksItsKey() async throws {
    let revoked: @Sendable () -> VerifiedRoster = {
      Self.testRoster(extraDevices: [Self.makeDevice(id: "other-dev", isActive: false)])
    }
    let loaded = SealingKey.ready(key: SymmetricKey(data: Self.hex(Self.vector.contentKey)), ref: Self.vector.ref)

    let fresh = Self.enrolledKeys(rosterMaxAge: EnrolledContentKeys.defaultRosterMaxAge, later: revoked)
    await fresh.keys.prepare()
    #expect(try await fresh.keys.userSealingKey() == loaded)
    #expect(fresh.loads.value.withLock { $0 } == 1)

    let stale = Self.enrolledKeys(rosterMaxAge: .zero, later: revoked)
    await stale.keys.prepare()
    #expect(try await stale.keys.userSealingKey() == .rotationPending)
    #expect(stale.loads.value.withLock { $0 } == 2)
  }

  @Test func enrolledKeysSealWithLoadedKeysWhenAStaleRosterRereadFails() async throws {
    struct Unavailable: Error {}
    let loaded = SealingKey.ready(key: SymmetricKey(data: Self.hex(Self.vector.contentKey)), ref: Self.vector.ref)
    let stale = Self.enrolledKeys(rosterMaxAge: .zero) { throw Unavailable() }
    await stale.keys.prepare()

    #expect(try await stale.keys.userSealingKey() == loaded)
    #expect(stale.loads.value.withLock { $0 } == 2)
  }

  @Test func enrolledKeysRefuseToSealWhenAStaleRosterRereadFindsTheDeviceInactive() async throws {
    let stale = Self.enrolledKeys(rosterMaxAge: .zero) { throw ContentKeyError.recipientNotActive }
    await stale.keys.prepare()

    await #expect(throws: ContentKeyError.recipientNotActive) { _ = try await stale.keys.userSealingKey() }
  }

  @Test func convenienceInitUsesDeviceKeysIdentity() async throws {
    let deviceKeys = try DeviceKeys.generate()
    let signerKey = Curve25519.Signing.PrivateKey()
    let ref = KeyRef(scopeKind: .user, scopeID: "user-device-keys", version: 1)
    let rawContentKey = Data(repeating: 0x5A, count: 32)
    let recipientPub = try Curve25519.KeyAgreement.PublicKey(
      rawRepresentation: deviceKeys.sealingPublicKey
    )
    let wire = try Self.wrapKey(
      rawContentKey,
      ref: ref,
      recipientDeviceID: deviceKeys.deviceID,
      recipientPublicKey: recipientPub,
      signerDeviceID: "signer-1",
      signerPrivateKey: signerKey
    )
    let roster = VerifiedRoster(
      userScope: "user-device-keys",
      genesisHash: Data(repeating: 0x01, count: 32),
      head: RosterHead(seq: 0, hash: Data(repeating: 0x02, count: 32)),
      devices: [
        Self.makeDevice(id: "signer-1", signingPub: signerKey.publicKey.rawRepresentation),
        Self.makeDevice(
          id: deviceKeys.deviceID,
          signingPub: deviceKeys.signingPublicKey,
          sealingPub: deviceKeys.sealingPublicKey
        ),
      ]
    )
    let service = MockContentKeyService(wraps: { _ in ([wire], "") })
    let store = ContentKeyStore(
      service: service,
      organizations: MockOrgRosters(),
      heldScopes: MemoryContentKeyScopeStore(),
      roster: roster,
      deviceKeys: deviceKeys
    )

    try await store.refresh()
    #expect(await store.key(for: ref) == SymmetricKey(data: rawContentKey))
    #expect(service.wrapRequests.first?.recipientDeviceID == deviceKeys.deviceID)
  }

  enum BadWrapKind: String, CaseIterable, Sendable {
    case unknownSigner
    case revokedSigner
    case hostedServiceSigner
    case forgedSignature
    case otherUser
    case otherRecipient
  }

  @Test(arguments: BadWrapKind.allCases)
  func rejectsBadWrapsAndErasesCachedKeys(_ kind: BadWrapKind) async throws {
    let service = MockContentKeyService(wraps: { _ in ([Self.vectorWireWrap()], "") })
    let store = try Self.makeStore(service: service)

    try await store.refresh()
    #expect(await store.key(for: Self.vector.ref) == SymmetricKey(data: Self.hex(Self.vector.contentKey)))

    var mutableBadWrap = Self.vectorWireWrap()
    switch kind {
    case .unknownSigner:
      mutableBadWrap.signerDeviceID = "outsider"
    case .revokedSigner:
      let updated = Self.testRoster { $0[0].isActive = false }
      try await store.setRoster(updated)
    case .hostedServiceSigner:
      let updated = Self.testRoster { $0[0].kind = .hostedService }
      try await store.setRoster(updated)
    case .forgedSignature:
      var sig = mutableBadWrap.signature
      sig[0] ^= 0x01
      mutableBadWrap.signature = sig
    case .otherUser:
      mutableBadWrap.keyRef.scopeID = "other-user"
    case .otherRecipient:
      mutableBadWrap.recipientDeviceID = "other-device"
    }

    let badWrap = mutableBadWrap
    service.setWrapsHandler { _ in ([badWrap], "") }

    do {
      try await store.refresh()
      Issue.record("Expected refresh() to throw for \(kind)")
    } catch {
      switch kind {
      case .unknownSigner, .revokedSigner, .hostedServiceSigner:
        #expect(error as? ContentKeyError == .unauthorizedSigner)
      case .forgedSignature:
        #expect(error as? ContentSealError == .invalidSignature)
      case .otherUser:
        #expect(error as? ContentKeyError == .otherUser)
      case .otherRecipient:
        #expect(error as? ContentKeyError == .invalidWrap)
      }
    }

    #expect(await store.key(for: Self.vector.ref) == nil)
  }

  @Test func pagesAllWrapsAndRejectsRepeatedPageToken() async throws {
    let service = MockContentKeyService(wraps: { req in
      if req.pageToken.isEmpty {
        return ([], "next")
      }
      return ([Self.vectorWireWrap()], "")
    })
    let store = try Self.makeStore(service: service)

    try await store.refresh()

    #expect(service.wrapRequests.map(\.pageToken) == ["", "next"])
    #expect(await store.key(for: Self.vector.ref) == SymmetricKey(data: Self.hex(Self.vector.contentKey)))

    service.setWrapsHandler { _ in ([], "repeat") }
    await #expect(throws: ContentKeyError.repeatedPageToken) {
      try await store.refresh()
    }
    #expect(await store.key(for: Self.vector.ref) == nil)
  }

  @Test func rejectsConflictingWrapsForSameKeyRef() async throws {
    let signer = Curve25519.Signing.PrivateKey()
    let roster = Self.testRoster(extraDevices: [
      Self.makeDevice(id: "signer-alt", signingPub: signer.publicKey.rawRepresentation)
    ])
    let conflicting = try Self.wrapKey(
      Data(repeating: 0xAA, count: 32),
      ref: Self.vector.ref,
      signerDeviceID: "signer-alt",
      signerPrivateKey: signer
    )
    let service = MockContentKeyService(wraps: { _ in ([Self.vectorWireWrap()], "") })
    let store = try Self.makeStore(service: service, roster: roster)

    try await store.refresh()
    #expect(await store.key(for: Self.vector.ref) != nil)

    service.setWrapsHandler { _ in ([Self.vectorWireWrap(), conflicting], "") }
    await #expect(throws: ContentKeyError.conflictingWraps) {
      try await store.refresh()
    }
    #expect(await store.key(for: Self.vector.ref) == nil)
  }

  @Test func skipsBadOlderVersionWrapAndThrowsOnBadNewestVersion() async throws {
    let signer = Curve25519.Signing.PrivateKey()
    let roster = Self.testRoster(extraDevices: [
      Self.makeDevice(id: "signer-v2", signingPub: signer.publicKey.rawRepresentation)
    ])
    let v2Ref = KeyRef(
      scopeKind: Self.vector.ref.scopeKind,
      scopeID: Self.vector.ref.scopeID,
      version: Self.vector.ref.version + 1
    )
    let v2KeyBytes = Data(repeating: 0x77, count: 32)
    let validV2 = try Self.wrapKey(
      v2KeyBytes,
      ref: v2Ref,
      signerDeviceID: "signer-v2",
      signerPrivateKey: signer
    )
    var mutableForgedV1 = Self.vectorWireWrap()
    mutableForgedV1.signature[0] ^= 0xFF
    let forgedV1 = mutableForgedV1

    let service = MockContentKeyService(wraps: { _ in ([forgedV1, validV2], "") })
    let store = try Self.makeStore(service: service, roster: roster)

    try await store.refresh()
    #expect(await store.key(for: Self.vector.ref) == nil)
    #expect(await store.key(for: v2Ref) == SymmetricKey(data: v2KeyBytes))

    var mutableForgedV2 = validV2
    mutableForgedV2.signature[0] ^= 0xFF
    let forgedV2 = mutableForgedV2
    service.setWrapsHandler { _ in ([Self.vectorWireWrap(), forgedV2], "") }
    await #expect(throws: ContentSealError.invalidSignature) {
      try await store.refresh()
    }
    #expect(await store.key(for: v2Ref) == nil)
  }

  @Test(arguments: [false, true])
  func acceptsCurrentWrapAfterSignerRevocation(warmCache: Bool) async throws {
    let service = MockContentKeyService(wraps: { _ in ([Self.vectorWireWrap()], "") })
    let store = try Self.makeStore(service: service)

    if warmCache {
      try await store.refresh()
    }

    let adminKey = Curve25519.Signing.PrivateKey()
    let currentRef = KeyRef(
      scopeKind: Self.vector.ref.scopeKind,
      scopeID: Self.vector.ref.scopeID,
      version: Self.vector.ref.version + 1
    )
    let currentKeyBytes = Data(repeating: 0x63, count: 32)
    let currentWire = try Self.wrapKey(
      currentKeyBytes,
      ref: currentRef,
      signerDeviceID: "current-admin",
      signerPrivateKey: adminKey
    )

    let updatedRoster = Self.testRoster(
      extraDevices: [
        Self.makeDevice(id: "current-admin", signingPub: adminKey.publicKey.rawRepresentation)
      ],
      mutateDevices: { $0[0].isActive = false }
    )
    try await store.setRoster(updatedRoster)

    service.setWrapsHandler { req in
      if req.pageToken.isEmpty {
        return ([Self.vectorWireWrap()], "current")
      }
      return ([currentWire], "")
    }

    try await store.refresh()
    #expect(await store.key(for: currentRef) == SymmetricKey(data: currentKeyBytes))
    let expectedV1 = warmCache ? SymmetricKey(data: Self.hex(Self.vector.contentKey)) : nil
    #expect(await store.key(for: Self.vector.ref) == expectedV1)

    var mutableTampered = currentWire
    mutableTampered.signature[0] ^= 0x01
    let tampered = mutableTampered
    service.setWrapsHandler { _ in ([Self.vectorWireWrap(), tampered], "") }
    await #expect(throws: ContentSealError.invalidSignature) {
      try await store.refresh()
    }
    #expect(await store.key(for: currentRef) == nil)
  }

  enum RosterMutation: String, CaseIterable, Sendable {
    case userScope
    case genesisHash
    case inactiveRecipient
    case recipientSealingKey
  }

  @Test func setRosterWithNewerHeadKeepsKeys() async throws {
    let service = MockContentKeyService(wraps: { _ in ([Self.vectorWireWrap()], "") })
    let store = try Self.makeStore(service: service)
    try await store.refresh()

    let newer = Self.testRoster(head: RosterHead(seq: 1, hash: Data(repeating: 0x09, count: 32)))
    try await store.setRoster(newer)

    #expect(await store.key(for: Self.vector.ref) == SymmetricKey(data: Self.hex(Self.vector.contentKey)))
  }

  @Test(arguments: RosterMutation.allCases)
  func setRosterRejectsAccountOrRecipientChangeAndInvalidatesStore(_ mutation: RosterMutation) async throws {
    let service = MockContentKeyService(
      wraps: { _ in ([Self.vectorWireWrap()], "") },
      organizations: { [Organization(id: "org-personal", name: "Personal", isPersonal: true)] }
    )
    let store = try Self.makeStore(service: service)
    try await store.refresh()

    let mutated: VerifiedRoster
    switch mutation {
    case .userScope:
      mutated = Self.testRoster(userScope: "other-account")
    case .genesisHash:
      mutated = Self.testRoster(genesisHash: Data(repeating: 0xEE, count: 32))
    case .inactiveRecipient:
      mutated = Self.testRoster { $0[1].isActive = false }
    case .recipientSealingKey:
      mutated = Self.testRoster { $0[1].sealingPub = Data(repeating: 0xCC, count: 32) }
    }

    await #expect(throws: ContentKeyError.accountChanged) {
      try await store.setRoster(mutated)
    }
    #expect(await store.key(for: Self.vector.ref) == nil)
    #expect(try await store.sealingKey(organizationID: "org-personal") == .rotationPending)
    #expect(try await store.userSealingKey() == .rotationPending)

    await #expect(throws: ContentKeyError.accountChanged) {
      try await store.setRoster(Self.testRoster())
    }
    #expect(try await store.userSealingKey() == .rotationPending)
  }

  @Test func personalOrganizationReturnsReadyAndRotatesWhenRevokedDeviceHoldsVersion() async throws {
    let activeSigner = Curve25519.Signing.PrivateKey()
    let roster = Self.testRoster(extraDevices: [
      Self.makeDevice(id: "revoked-dev", isActive: false),
      Self.makeDevice(id: "active-signer", signingPub: activeSigner.publicKey.rawRepresentation),
    ])
    let v2Ref = KeyRef(
      scopeKind: .user,
      scopeID: Self.vector.ref.scopeID,
      version: Self.vector.ref.version + 1
    )
    let v2Bytes = Data(repeating: 0x58, count: 32)
    let v2Wire = try Self.wrapKey(
      v2Bytes,
      ref: v2Ref,
      signerDeviceID: "active-signer",
      signerPrivateKey: activeSigner
    )

    let wrapsState = Mutex<(own: [Bossanova_V1_ContentKeyWrap], revoked: [Bossanova_V1_ContentKeyWrap])>(
      ([Self.vectorWireWrap()], [])
    )
    let service = MockContentKeyService(
      wraps: { req in
        let snapshot = wrapsState.withLock { $0 }
        return (req.recipientDeviceID == "revoked-dev" ? snapshot.revoked : snapshot.own, "")
      },
      organizations: { [Organization(id: "org-personal", name: "Personal", isPersonal: true)] }
    )
    let store = try Self.makeStore(service: service, roster: roster)

    #expect(
      try await store.sealingKey(organizationID: "org-personal")
        == .ready(key: SymmetricKey(data: Self.hex(Self.vector.contentKey)), ref: Self.vector.ref)
    )

    wrapsState.withLock { $0.revoked = [Self.vectorWireWrap()] }
    #expect(try await store.sealingKey(organizationID: "org-personal") == .rotationPending)

    wrapsState.withLock { $0.own = [Self.vectorWireWrap(), v2Wire] }
    #expect(
      try await store.sealingKey(organizationID: "org-personal")
        == .ready(key: SymmetricKey(data: v2Bytes), ref: v2Ref)
    )

    wrapsState.withLock { $0.revoked = [Self.vectorWireWrap(), v2Wire] }
    #expect(try await store.sealingKey(organizationID: "org-personal") == .rotationPending)
  }

  @Test func teamOrganizationEnforcesRotationStateRosterAndRevokedHolders() async throws {
    let adminSigner = Curve25519.Signing.PrivateKey()
    let orgID = "org-team-1"
    let orgRef = KeyRef(scopeKind: .organization, scopeID: orgID, version: 1)
    let orgKeyBytes = Data(repeating: 0x2A, count: 32)
    let orgWire = try Self.wrapKey(
      orgKeyBytes,
      ref: orgRef,
      signerDeviceID: "admin-dev",
      signerPrivateKey: adminSigner
    )
    let adminRoster = VerifiedRoster(
      userScope: "user-admin",
      genesisHash: Data(repeating: 0x0A, count: 32),
      head: RosterHead(seq: 0, hash: Data(repeating: 0x0B, count: 32)),
      devices: [Self.makeDevice(id: "admin-dev", signingPub: adminSigner.publicKey.rawRepresentation)]
    )

    struct TeamFixtureState: Sendable {
      var wraps: [Bossanova_V1_ContentKeyWrap] = []
      var revokedWraps: [Bossanova_V1_ContentKeyWrap] = []
      var failWraps = false
      var rotation: (UInt32, Bool) = (0, false)
      var revokedOrgDevices: Set<String> = []
      var failOrgRoster = false
    }
    let state = Mutex(TeamFixtureState())

    let service = MockContentKeyService(
      wraps: { req in
        let s = state.withLock { $0 }
        if s.failWraps {
          throw StubError(message: "refresh failed")
        }
        if req.recipientDeviceID == Self.vector.recipientDeviceID {
          return (s.wraps, "")
        }
        return (s.revokedWraps, "")
      },
      rotation: { _ in state.withLock { $0.rotation } },
      organizations: { [Organization(id: orgID, name: "Team", isPersonal: false)] }
    )
    let orgRosters = MockOrgRosters(state: { _, _ in
      let s = state.withLock { $0 }
      if s.failOrgRoster {
        throw StubError(message: "org roster unreadable")
      }
      return VerifiedOrganizationRoster(admins: [adminRoster], revokedDeviceIDs: s.revokedOrgDevices)
    })

    let store = try Self.makeStore(service: service, organizations: orgRosters)

    #expect(try await store.sealingKey(organizationID: orgID) == .rotationPending)

    state.withLock {
      $0.wraps = [orgWire]
      $0.rotation = (1, true)
    }
    #expect(try await store.sealingKey(organizationID: orgID) == .rotationPending)

    state.withLock { $0.rotation = (1, false) }
    #expect(
      try await store.sealingKey(organizationID: orgID)
        == .ready(key: SymmetricKey(data: orgKeyBytes), ref: orgRef)
    )

    state.withLock {
      $0.rotation = (2, false)
      $0.failWraps = true
    }
    #expect(try await store.sealingKey(organizationID: orgID) == .rotationPending)

    state.withLock {
      $0.failWraps = false
      $0.wraps = [orgWire]
      $0.rotation = (2, false)
    }
    #expect(try await store.sealingKey(organizationID: orgID) == .rotationPending)

    state.withLock {
      $0.rotation = (1, false)
      $0.failOrgRoster = true
    }
    await store.clear()
    let failingRosterStore = try Self.makeStore(
      service: MockContentKeyService(
        wraps: { _ in ([orgWire], "") },
        rotation: { _ in (1, false) },
        organizations: { [Organization(id: orgID, name: "Team", isPersonal: false)] }
      ),
      organizations: MockOrgRosters(state: { _, _ in throw StubError(message: "unreadable") })
    )
    #expect(try await failingRosterStore.sealingKey(organizationID: orgID) == .rotationPending)

    state.withLock {
      $0.failOrgRoster = false
      $0.rotation = (1, false)
      $0.revokedOrgDevices = ["revoked-member-dev"]
      $0.revokedWraps = [orgWire]
    }
    try await store.refresh()
    #expect(try await store.sealingKey(organizationID: orgID) == .rotationPending)
  }

  @Test func classificationBlocksOmittedOrgAndSpoofedPersonalFlag() async throws {
    let orgID = "org-team-classified"
    let userScope = Self.vector.ref.scopeID

    let omittedService = MockContentKeyService(
      wraps: { _ in ([Self.vectorWireWrap()], "") },
      organizations: { [Organization(id: "other-org", name: "Other", isPersonal: true)] }
    )
    let omittedStore = try Self.makeStore(service: omittedService)
    try await omittedStore.refresh()
    #expect(try await omittedStore.sealingKey(organizationID: "org-missing") == .rotationPending)

    let heldScopes = MemoryContentKeyScopeStore([
      HeldScope(userScope: userScope, scopeKind: .organization, scopeID: orgID)
    ])
    let heldSpoofService = MockContentKeyService(
      wraps: { _ in ([Self.vectorWireWrap()], "") },
      rotation: { _ in (0, false) },
      organizations: { [Organization(id: orgID, name: "Spoofed", isPersonal: true)] }
    )
    let heldSpoofStore = try Self.makeStore(service: heldSpoofService, heldScopes: heldScopes)
    try await heldSpoofStore.refresh()
    #expect(try await heldSpoofStore.sealingKey(organizationID: orgID) == .rotationPending)
    #expect(heldSpoofService.organizationsCallCount == 0)

    let pinnedOrgs = MockOrgRosters(hasPin: { id, scope in id == orgID && scope == userScope })
    let pinnedSpoofService = MockContentKeyService(
      wraps: { _ in ([Self.vectorWireWrap()], "") },
      rotation: { _ in (0, false) },
      organizations: { [Organization(id: orgID, name: "Spoofed", isPersonal: true)] }
    )
    let pinnedSpoofStore = try Self.makeStore(service: pinnedSpoofService, organizations: pinnedOrgs)
    try await pinnedSpoofStore.refresh()
    #expect(try await pinnedSpoofStore.sealingKey(organizationID: orgID) == .rotationPending)
    #expect(pinnedSpoofService.organizationsCallCount == 0)
  }

  @Test func fileScopeStorePersistsHeldScopesAndFailsClosedOnErrors() async throws {
    let tempDir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: tempDir) }
    let fileURL = tempDir.appendingPathComponent("held-scopes.json")

    let adminSigner = Curve25519.Signing.PrivateKey()
    let orgID = "org-persisted"
    let orgRef = KeyRef(scopeKind: .organization, scopeID: orgID, version: 1)
    let orgWire = try Self.wrapKey(
      Data(repeating: 0x33, count: 32),
      ref: orgRef,
      signerDeviceID: "admin-dev",
      signerPrivateKey: adminSigner
    )
    let adminRoster = VerifiedRoster(
      userScope: "user-admin",
      genesisHash: Data(repeating: 0x0A, count: 32),
      head: RosterHead(seq: 0, hash: Data(repeating: 0x0B, count: 32)),
      devices: [Self.makeDevice(id: "admin-dev", signingPub: adminSigner.publicKey.rawRepresentation)]
    )
    let orgRosters = MockOrgRosters(state: { _, _ in
      VerifiedOrganizationRoster(admins: [adminRoster], revokedDeviceIDs: [])
    })

    let fileStore1 = FileContentKeyScopeStore(fileURL: fileURL)
    let service1 = MockContentKeyService(
      wraps: { _ in ([Self.vectorWireWrap(), orgWire], "") },
      rotation: { _ in (1, false) },
      organizations: { [Organization(id: orgID, name: "Team", isPersonal: false)] }
    )
    let store1 = try Self.makeStore(
      service: service1,
      organizations: orgRosters,
      heldScopes: fileStore1
    )
    try await store1.refresh()

    let expectedUserScope = HeldScope(
      userScope: Self.vector.ref.scopeID,
      scopeKind: .user,
      scopeID: Self.vector.ref.scopeID
    )
    let expectedOrgScope = HeldScope(
      userScope: Self.vector.ref.scopeID,
      scopeKind: .organization,
      scopeID: orgID
    )
    #expect(try fileStore1.contains(expectedUserScope))
    #expect(try fileStore1.contains(expectedOrgScope))

    let fileStore2 = FileContentKeyScopeStore(fileURL: fileURL)
    let service2 = MockContentKeyService(
      wraps: { _ in ([Self.vectorWireWrap()], "") },
      rotation: { _ in (0, false) },
      organizations: { [Organization(id: orgID, name: "Spoofed", isPersonal: true)] }
    )
    let store2 = try Self.makeStore(
      service: service2,
      organizations: orgRosters,
      heldScopes: fileStore2
    )
    try await store2.refresh()
    #expect(try await store2.sealingKey(organizationID: orgID) == .rotationPending)
    #expect(service2.organizationsCallCount == 0)

    let failingContainsStore = try Self.makeStore(
      service: MockContentKeyService(
        wraps: { _ in ([], "") },
        rotation: { _ in (0, false) },
        organizations: { [Organization(id: "org-personal", name: "Personal", isPersonal: true)] }
      ),
      heldScopes: FailingContentKeyScopeStore(failContains: true)
    )
    try await failingContainsStore.refresh()
    #expect(try await failingContainsStore.sealingKey(organizationID: "org-personal") == .rotationPending)

    let failingInsertStore = try Self.makeStore(
      service: MockContentKeyService(
        wraps: { _ in ([Self.vectorWireWrap()], "") },
        organizations: { [Organization(id: "org-personal", name: "Personal", isPersonal: true)] }
      ),
      heldScopes: FailingContentKeyScopeStore(failInsert: true)
    )
    await #expect(throws: StubError(message: "blocked-write")) {
      try await failingInsertStore.refresh()
    }
    #expect(await failingInsertStore.key(for: Self.vector.ref) == nil)
    #expect(try await failingInsertStore.sealingKey(organizationID: "org-personal") == .rotationPending)
  }

  @Test func sealingKeyWaitsForInFlightRefreshAndHandlesFailure() async throws {
    let successGate = AsyncGate()
    let service = MockContentKeyService(
      wraps: { _ in
        await successGate.enterAndWait()
        return ([Self.vectorWireWrap()], "")
      },
      organizations: { [Organization(id: "org-personal", name: "Personal", isPersonal: true)] }
    )
    let store = try Self.makeStore(service: service)

    let inflightSuccess = Task { try await store.refresh() }
    await successGate.waitUntilEntered()
    let pendingReady = Task { try await store.sealingKey(organizationID: "org-personal") }
    await successGate.release()

    try await inflightSuccess.value
    #expect(
      try await pendingReady.value
        == .ready(key: SymmetricKey(data: Self.hex(Self.vector.contentKey)), ref: Self.vector.ref)
    )

    let failureGate = AsyncGate()
    service.setWrapsHandler { _ in
      await failureGate.enterAndWait()
      throw StubError(message: "network down")
    }
    let inflightFailure = Task { try await store.refresh() }
    await failureGate.waitUntilEntered()
    let pendingFailed = Task { try await store.sealingKey(organizationID: "org-personal") }
    let pendingUserFailed = Task { try await store.userSealingKey() }
    await failureGate.release()

    await #expect(throws: StubError(message: "network down")) {
      try await inflightFailure.value
    }
    #expect(try await pendingFailed.value == .rotationPending)
    #expect(try await pendingUserFailed.value == .rotationPending)
  }

  @Test func clearDuringSlowRefreshDiscardsStaleKeys() async throws {
    let gate = AsyncGate()
    let service = MockContentKeyService(wraps: { _ in
      await gate.enterAndWait()
      return ([Self.vectorWireWrap()], "")
    })
    let store = try Self.makeStore(service: service)

    let inflight = Task { try await store.refresh() }
    await gate.waitUntilEntered()
    await store.clear()
    await gate.release()

    try await inflight.value
    #expect(await store.key(for: Self.vector.ref) == nil)
  }

  @Test func userSealingKeyNeverListsOrganizationsAndEnforcesRotation() async throws {
    let activeSigner = Curve25519.Signing.PrivateKey()
    let roster = Self.testRoster(extraDevices: [
      Self.makeDevice(id: "revoked-dev", isActive: false),
      Self.makeDevice(id: "active-signer", signingPub: activeSigner.publicKey.rawRepresentation),
    ])
    let v2Ref = KeyRef(
      scopeKind: .user,
      scopeID: Self.vector.ref.scopeID,
      version: Self.vector.ref.version + 1
    )
    let v2Bytes = Data(repeating: 0x44, count: 32)
    let v2Wire = try Self.wrapKey(
      v2Bytes,
      ref: v2Ref,
      signerDeviceID: "active-signer",
      signerPrivateKey: activeSigner
    )

    let wrapsState = Mutex<(own: [Bossanova_V1_ContentKeyWrap], revoked: [Bossanova_V1_ContentKeyWrap])>(
      ([], [])
    )
    let service = MockContentKeyService(
      wraps: { req in
        let s = wrapsState.withLock { $0 }
        return (req.recipientDeviceID == "revoked-dev" ? s.revoked : s.own, "")
      },
      organizations: {
        Issue.record("userSealingKey must never call organizations()")
        return []
      }
    )
    let store = try Self.makeStore(service: service, roster: roster)

    #expect(try await store.userSealingKey() == .rotationPending)

    wrapsState.withLock { $0.own = [Self.vectorWireWrap()] }
    #expect(
      try await store.userSealingKey()
        == .ready(key: SymmetricKey(data: Self.hex(Self.vector.contentKey)), ref: Self.vector.ref)
    )

    wrapsState.withLock { $0.revoked = [Self.vectorWireWrap()] }
    #expect(try await store.userSealingKey() == .rotationPending)

    wrapsState.withLock { $0.own = [Self.vectorWireWrap(), v2Wire] }
    #expect(
      try await store.userSealingKey()
        == .ready(key: SymmetricKey(data: v2Bytes), ref: v2Ref)
    )
    #expect(service.organizationsCallCount == 0)
  }

  @Test func neverProducesPlaintextStateWhenNothingHeld() async throws {
    let service = MockContentKeyService(
      wraps: { _ in ([], "") },
      rotation: { _ in (0, false) },
      organizations: {
        [
          Organization(id: "org-team-fresh", name: "Team", isPersonal: false),
          Organization(id: "org-personal-fresh", name: "Personal", isPersonal: true),
        ]
      }
    )
    let store = try Self.makeStore(service: service)

    let teamResult = try await store.sealingKey(organizationID: "org-team-fresh")
    let personalResult = try await store.sealingKey(organizationID: "org-personal-fresh")
    let userResult = try await store.userSealingKey()

    #expect(teamResult == .rotationPending)
    #expect(personalResult == .rotationPending)
    #expect(userResult == .rotationPending)
  }

  @Test func concurrentRefreshDuringRevokedCheckPreservesSealingKeyResult() async throws {
    let revokedGate = AsyncGate()
    let roster = Self.testRoster(extraDevices: [
      Self.makeDevice(id: "revoked-dev", isActive: false)
    ])
    let service = MockContentKeyService(
      wraps: { req in
        if req.recipientDeviceID == "revoked-dev" {
          await revokedGate.enterAndWait()
          return ([], "")
        }
        return ([Self.vectorWireWrap()], "")
      },
      organizations: { [Organization(id: "org-personal", name: "Personal", isPersonal: true)] }
    )
    let store = try Self.makeStore(service: service, roster: roster)
    try await store.refresh()

    let sealingTask = Task { try await store.sealingKey(organizationID: "org-personal") }
    await revokedGate.waitUntilEntered()

    try await store.refresh()
    await revokedGate.release()

    let result = try await sealingTask.value
    guard case .ready(let key, let ref) = result else {
      Issue.record("Expected .ready, got \(result)")
      return
    }
    #expect(ref == Self.vector.ref)
    let rawBytes = key.withUnsafeBytes { Data($0) }
    #expect(rawBytes == Self.hex(Self.vector.contentKey))
  }

  @Test func clearDuringOrganizationsAwaitDoesNotRepopulateClassificationCache() async throws {
    let orgListGate = AsyncGate()
    let orgsReturned = Mutex<[Organization]>([
      Organization(id: "org-personal", name: "Personal", isPersonal: true)
    ])
    let service = MockContentKeyService(
      wraps: { _ in ([Self.vectorWireWrap()], "") },
      organizations: {
        await orgListGate.enterAndWait()
        return orgsReturned.withLock { $0 }
      }
    )
    let store = try Self.makeStore(service: service)
    try await store.refresh()

    let firstLookup = Task { try await store.sealingKey(organizationID: "org-personal") }
    await orgListGate.waitUntilEntered()
    await store.clear()
    orgsReturned.withLock { $0 = [] }
    await orgListGate.release()
    _ = try await firstLookup.value

    let countBefore = service.organizationsCallCount
    let secondResult = try await store.sealingKey(organizationID: "org-personal")
    #expect(service.organizationsCallCount == countBefore + 1)
    #expect(secondResult == .rotationPending)
  }

  @Test func refreshRejectsInactiveRecipientAndMalformedKeyRefs() async throws {
    let inactiveRoster = Self.testRoster { $0[1].isActive = false }
    let service = MockContentKeyService(wraps: { _ in ([Self.vectorWireWrap()], "") })
    let inactiveStore = try Self.makeStore(service: service, roster: inactiveRoster)

    await #expect(throws: ContentKeyError.recipientNotActive) {
      try await inactiveStore.refresh()
    }

    var missingRef = Self.vectorWireWrap()
    missingRef.clearKeyRef()
    let badMissing = missingRef
    let store = try Self.makeStore(service: MockContentKeyService(wraps: { _ in ([badMissing], "") }))
    await #expect(throws: ContentKeyError.invalidWrap) {
      try await store.refresh()
    }

    var zeroVersion = Self.vectorWireWrap()
    zeroVersion.keyRef.keyVersion = 0
    let badZero = zeroVersion
    let store2 = try Self.makeStore(service: MockContentKeyService(wraps: { _ in ([badZero], "") }))
    await #expect(throws: ContentKeyError.invalidWrap) {
      try await store2.refresh()
    }
  }

  @Test func personalLookupSwitchesToTeamPathWhenRefreshDiscoversVerifiedTeamOrg() async throws {
    let adminSigner = Curve25519.Signing.PrivateKey()
    let orgID = "org-upgraded"
    let orgRef = KeyRef(scopeKind: .organization, scopeID: orgID, version: 1)
    let orgKeyBytes = Data(repeating: 0x7E, count: 32)
    let orgWire = try Self.wrapKey(
      orgKeyBytes,
      ref: orgRef,
      signerDeviceID: "admin-dev",
      signerPrivateKey: adminSigner
    )
    let adminRoster = VerifiedRoster(
      userScope: "user-admin",
      genesisHash: Data(repeating: 0x0A, count: 32),
      head: RosterHead(seq: 0, hash: Data(repeating: 0x0B, count: 32)),
      devices: [Self.makeDevice(id: "admin-dev", signingPub: adminSigner.publicKey.rawRepresentation)]
    )
    let service = MockContentKeyService(
      wraps: { _ in ([orgWire], "") },
      rotation: { _ in (1, false) },
      organizations: { [Organization(id: orgID, name: "Spoofed Personal", isPersonal: true)] }
    )
    let orgRosters = MockOrgRosters(state: { _, _ in
      VerifiedOrganizationRoster(admins: [adminRoster], revokedDeviceIDs: [])
    })
    let store = try Self.makeStore(service: service, organizations: orgRosters)

    let result = try await store.sealingKey(organizationID: orgID)
    #expect(result == .ready(key: SymmetricKey(data: orgKeyBytes), ref: orgRef))
  }

  @Test func fileScopeStoreMergesAndOrganizationRosterReaderChecksPins() async throws {
    let tempDir = try Self.makeTempDir()
    defer { try? FileManager.default.removeItem(at: tempDir) }
    let fileURL = tempDir.appendingPathComponent("nested/scopes.json")

    let store = FileContentKeyScopeStore(fileURL: fileURL)
    let scopeA = HeldScope(userScope: "user-1", scopeKind: .user, scopeID: "user-1")
    let scopeB = HeldScope(userScope: "user-1", scopeKind: .organization, scopeID: "org-1")

    #expect(try !store.contains(scopeA))
    try store.insert([scopeA])
    try store.insert([scopeB])

    let reloaded = FileContentKeyScopeStore(fileURL: fileURL)
    #expect(try reloaded.contains(scopeA))
    #expect(try reloaded.contains(scopeB))

    let defaultURL = FileContentKeyScopeStore.defaultFileURL(
      environment: .production,
      userScope: "user/with:slashes/../dotdot"
    )
    #expect(defaultURL.deletingLastPathComponent() == FileContentKeyScopeStore.defaultDirectory)
    #expect(defaultURL.pathExtension == "json")

    let pins = InMemoryOrgRosterPinStore()
    let reader = OrganizationRosterReader(
      listEntries: { _ in Bossanova_V1_ListOrganizationRosterEntriesResponse() },
      listMemberRosters: { _ in Bossanova_V1_ListOrganizationMemberRostersResponse() },
      pins: pins,
      memberRosters: { _ in RosterStore(fileURL: tempDir.appendingPathComponent("member.json")) }
    )
    #expect(try await !reader.hasPinnedHead(organizationID: "org-1", userScope: "user-1"))
    let pinKey = OrganizationRosterReader.pinKey(ownUserScope: "user-1", organizationID: "org-1")
    await pins.set(OrgRoster.Head(seq: 0, hash: Data(repeating: 0x11, count: 32)), forKey: pinKey)
    #expect(try await reader.hasPinnedHead(organizationID: "org-1", userScope: "user-1"))
  }

  @Test func setRosterClearsCachedOrgRostersForRevokedDeviceHoldback() async throws {
    let adminSigner = Curve25519.Signing.PrivateKey()
    let orgID = "org-team-setroster"
    let orgRef = KeyRef(scopeKind: .organization, scopeID: orgID, version: 1)
    let orgKeyBytes = Data(repeating: 0x4C, count: 32)
    let orgWire = try Self.wrapKey(
      orgKeyBytes,
      ref: orgRef,
      signerDeviceID: "admin-dev",
      signerPrivateKey: adminSigner
    )
    let adminRoster = VerifiedRoster(
      userScope: "user-admin",
      genesisHash: Data(repeating: 0x0A, count: 32),
      head: RosterHead(seq: 0, hash: Data(repeating: 0x0B, count: 32)),
      devices: [Self.makeDevice(id: "admin-dev", signingPub: adminSigner.publicKey.rawRepresentation)]
    )

    let initialRoster = Self.testRoster(extraDevices: [
      Self.makeDevice(id: "own-other-dev", isActive: true)
    ])
    let service = MockContentKeyService(
      wraps: { req in
        if req.recipientDeviceID == Self.vector.recipientDeviceID
          || req.recipientDeviceID == "own-other-dev"
        {
          return ([orgWire], "")
        }
        return ([], "")
      },
      rotation: { _ in (1, false) },
      organizations: { [Organization(id: orgID, name: "Team", isPersonal: false)] }
    )
    let orgRosters = MockOrgRosters(state: { _, ownRoster in
      let ownRevoked = Set(ownRoster.devices.filter { !$0.isActive }.map(\.id))
      return VerifiedOrganizationRoster(admins: [adminRoster], revokedDeviceIDs: ownRevoked)
    })
    let store = try Self.makeStore(
      service: service,
      organizations: orgRosters,
      roster: initialRoster
    )

    try await store.refresh()
    #expect(
      try await store.sealingKey(organizationID: orgID)
        == .ready(key: SymmetricKey(data: orgKeyBytes), ref: orgRef)
    )
    #expect(orgRosters.stateCallCount == 1)

    let revokedRoster = Self.testRoster(
      head: RosterHead(seq: 1, hash: Data(repeating: 0x09, count: 32)),
      extraDevices: [Self.makeDevice(id: "own-other-dev", isActive: false)]
    )
    try await store.setRoster(revokedRoster)

    #expect(try await store.sealingKey(organizationID: orgID) == .rotationPending)
    #expect(orgRosters.stateCallCount == 2)
  }

  @Test func inFlightSealingKeyFailsClosedAfterClearOrFailedRefresh() async throws {
    let personalClearGate = AsyncGate()
    let roster = Self.testRoster(extraDevices: [
      Self.makeDevice(id: "revoked-dev", isActive: false)
    ])
    let userService = MockContentKeyService(
      wraps: { req in
        if req.recipientDeviceID == "revoked-dev" {
          await personalClearGate.enterAndWait()
          return ([], "")
        }
        return ([Self.vectorWireWrap()], "")
      },
      organizations: { [Organization(id: "org-personal", name: "Personal", isPersonal: true)] }
    )
    let userStore = try Self.makeStore(service: userService, roster: roster)
    try await userStore.refresh()

    let pendingUser = Task { try await userStore.userSealingKey() }
    await personalClearGate.waitUntilEntered()
    await userStore.clear()
    await personalClearGate.release()
    #expect(try await pendingUser.value == .rotationPending)

    let failedRefreshGate = AsyncGate()
    let failWraps = Mutex(false)
    let personalService = MockContentKeyService(
      wraps: { req in
        if req.recipientDeviceID == "revoked-dev" {
          await failedRefreshGate.enterAndWait()
          return ([], "")
        }
        if failWraps.withLock({ $0 }) {
          throw StubError(message: "refresh failed")
        }
        return ([Self.vectorWireWrap()], "")
      },
      organizations: { [Organization(id: "org-personal", name: "Personal", isPersonal: true)] }
    )
    let personalStore = try Self.makeStore(service: personalService, roster: roster)
    try await personalStore.refresh()

    let pendingPersonal = Task { try await personalStore.sealingKey(organizationID: "org-personal") }
    await failedRefreshGate.waitUntilEntered()
    failWraps.withLock { $0 = true }
    await #expect(throws: StubError(message: "refresh failed")) {
      try await personalStore.refresh()
    }
    await failedRefreshGate.release()
    #expect(try await pendingPersonal.value == .rotationPending)

    let adminSigner = Curve25519.Signing.PrivateKey()
    let orgID = "org-team-inflight-clear"
    let orgRef = KeyRef(scopeKind: .organization, scopeID: orgID, version: 1)
    let orgWire = try Self.wrapKey(
      Data(repeating: 0x39, count: 32),
      ref: orgRef,
      signerDeviceID: "admin-dev",
      signerPrivateKey: adminSigner
    )
    let adminRoster = VerifiedRoster(
      userScope: "user-admin",
      genesisHash: Data(repeating: 0x0A, count: 32),
      head: RosterHead(seq: 0, hash: Data(repeating: 0x0B, count: 32)),
      devices: [Self.makeDevice(id: "admin-dev", signingPub: adminSigner.publicKey.rawRepresentation)]
    )
    let teamGate = AsyncGate()
    let teamService = MockContentKeyService(
      wraps: { req in
        if req.recipientDeviceID == "revoked-member-dev" {
          await teamGate.enterAndWait()
          return ([], "")
        }
        return ([orgWire], "")
      },
      rotation: { _ in (1, false) },
      organizations: { [Organization(id: orgID, name: "Team", isPersonal: false)] }
    )
    let teamRosters = MockOrgRosters(state: { _, _ in
      VerifiedOrganizationRoster(admins: [adminRoster], revokedDeviceIDs: ["revoked-member-dev"])
    })
    let teamStore = try Self.makeStore(service: teamService, organizations: teamRosters)
    try await teamStore.refresh()

    let pendingTeam = Task { try await teamStore.sealingKey(organizationID: orgID) }
    await teamGate.waitUntilEntered()
    await teamStore.clear()
    await teamGate.release()
    #expect(try await pendingTeam.value == .rotationPending)
  }

  @Test func inFlightSealingKeyRechecksConcurrentRosterRevocation() async throws {
    let activeSigner = Curve25519.Signing.PrivateKey()
    let initialRoster = Self.testRoster(extraDevices: [
      Self.makeDevice(id: "revoked-1", isActive: false),
      Self.makeDevice(id: "revoked-2", isActive: true),
      Self.makeDevice(id: "active-signer", signingPub: activeSigner.publicKey.rawRepresentation),
    ])
    let updatedRoster = Self.testRoster(
      head: RosterHead(seq: 1, hash: Data(repeating: 0x09, count: 32)),
      extraDevices: [
        Self.makeDevice(id: "revoked-1", isActive: false),
        Self.makeDevice(id: "revoked-2", isActive: false),
        Self.makeDevice(id: "active-signer", signingPub: activeSigner.publicKey.rawRepresentation),
      ]
    )

    let initialGate = AsyncGate()
    let initialService = MockContentKeyService(
      wraps: { req in
        switch req.recipientDeviceID {
        case "revoked-1":
          await initialGate.enterAndWait()
          return ([], "")
        case "revoked-2":
          return ([Self.vectorWireWrap()], "")
        default:
          return ([Self.vectorWireWrap()], "")
        }
      }
    )
    let initialStore = try Self.makeStore(service: initialService, roster: initialRoster)
    try await initialStore.refresh()

    let pendingUser = Task { try await initialStore.userSealingKey() }
    await initialGate.waitUntilEntered()
    try await initialStore.setRoster(updatedRoster)
    await initialGate.release()
    #expect(try await pendingUser.value == .rotationPending)

    let v2Ref = KeyRef(
      scopeKind: .user,
      scopeID: Self.vector.ref.scopeID,
      version: Self.vector.ref.version + 1
    )
    let v2Wire = try Self.wrapKey(
      Data(repeating: 0x6A, count: 32),
      ref: v2Ref,
      signerDeviceID: "active-signer",
      signerPrivateKey: activeSigner
    )
    let rotatedGate = AsyncGate()
    let rotatedCheckCount = Mutex(0)
    let seededStore = try Self.makeStore(
      service: MockContentKeyService(
        wraps: { req in
          switch req.recipientDeviceID {
          case "revoked-1":
            let call = rotatedCheckCount.withLock { count -> Int in
              count += 1
              return count
            }
            if call == 1 {
              return ([Self.vectorWireWrap()], "")
            }
            await rotatedGate.enterAndWait()
            return ([Self.vectorWireWrap()], "")
          case "revoked-2":
            return ([Self.vectorWireWrap(), v2Wire], "")
          default:
            let hasRotated = rotatedCheckCount.withLock { $0 >= 1 }
            return (hasRotated ? [Self.vectorWireWrap(), v2Wire] : [Self.vectorWireWrap()], "")
          }
        },
        organizations: { [Organization(id: "org-personal", name: "Personal", isPersonal: true)] }
      ),
      roster: initialRoster
    )
    try await seededStore.refresh()

    let pendingRotated = Task { try await seededStore.sealingKey(organizationID: "org-personal") }
    await rotatedGate.waitUntilEntered()
    try await seededStore.setRoster(updatedRoster)
    await rotatedGate.release()
    #expect(try await pendingRotated.value == .rotationPending)

    let adminSigner = Curve25519.Signing.PrivateKey()
    let orgID = "org-team-inflight-revoke"
    let orgRef = KeyRef(scopeKind: .organization, scopeID: orgID, version: 1)
    let orgWire = try Self.wrapKey(
      Data(repeating: 0x5E, count: 32),
      ref: orgRef,
      signerDeviceID: "admin-dev",
      signerPrivateKey: adminSigner
    )
    let adminRoster = VerifiedRoster(
      userScope: "user-admin",
      genesisHash: Data(repeating: 0x0A, count: 32),
      head: RosterHead(seq: 0, hash: Data(repeating: 0x0B, count: 32)),
      devices: [Self.makeDevice(id: "admin-dev", signingPub: adminSigner.publicKey.rawRepresentation)]
    )
    let teamRevokeGate = AsyncGate()
    let teamService = MockContentKeyService(
      wraps: { req in
        switch req.recipientDeviceID {
        case "revoked-1":
          await teamRevokeGate.enterAndWait()
          return ([], "")
        case "revoked-2":
          return ([orgWire], "")
        default:
          return ([orgWire], "")
        }
      },
      rotation: { _ in (1, false) },
      organizations: { [Organization(id: orgID, name: "Team", isPersonal: false)] }
    )
    let teamRosters = MockOrgRosters(state: { _, ownRoster in
      let ownRevoked = Set(ownRoster.devices.filter { !$0.isActive }.map(\.id))
      return VerifiedOrganizationRoster(admins: [adminRoster], revokedDeviceIDs: ownRevoked)
    })
    let teamStore = try Self.makeStore(
      service: teamService,
      organizations: teamRosters,
      roster: initialRoster
    )
    try await teamStore.refresh()

    let pendingTeam = Task { try await teamStore.sealingKey(organizationID: orgID) }
    await teamRevokeGate.waitUntilEntered()
    try await teamStore.setRoster(updatedRoster)
    await teamRevokeGate.release()
    #expect(try await pendingTeam.value == .rotationPending)
  }

  @Test func classifyOrganizationRechecksTeamVerificationAfterListingOrgs() async throws {
    let adminSigner = Curve25519.Signing.PrivateKey()
    let orgID = "org-team-classify-race"
    let orgRef = KeyRef(scopeKind: .organization, scopeID: orgID, version: 1)
    let orgKeyBytes = Data(repeating: 0x6D, count: 32)
    let orgWire = try Self.wrapKey(
      orgKeyBytes,
      ref: orgRef,
      signerDeviceID: "admin-dev",
      signerPrivateKey: adminSigner
    )
    let adminRoster = VerifiedRoster(
      userScope: "user-admin",
      genesisHash: Data(repeating: 0x0A, count: 32),
      head: RosterHead(seq: 0, hash: Data(repeating: 0x0B, count: 32)),
      devices: [Self.makeDevice(id: "admin-dev", signingPub: adminSigner.publicKey.rawRepresentation)]
    )

    let orgListGate = AsyncGate()
    let service = MockContentKeyService(
      wraps: { _ in ([Self.vectorWireWrap(), orgWire], "") },
      rotation: { _ in (1, false) },
      organizations: {
        await orgListGate.enterAndWait()
        return [Organization(id: orgID, name: "Spoofed Personal", isPersonal: true)]
      }
    )
    let orgRosters = MockOrgRosters(state: { _, _ in
      VerifiedOrganizationRoster(admins: [adminRoster], revokedDeviceIDs: [])
    })
    let store = try Self.makeStore(service: service, organizations: orgRosters)

    let pendingLookup = Task { try await store.sealingKey(organizationID: orgID) }
    await orgListGate.waitUntilEntered()
    try await store.refresh()
    await orgListGate.release()

    #expect(
      try await pendingLookup.value
        == .ready(key: SymmetricKey(data: orgKeyBytes), ref: orgRef)
    )

    let pinGate = AsyncGate()
    let pinned = Mutex(false)
    let pinnedOrgID = "org-team-pin-race"
    let pinService = MockContentKeyService(
      wraps: { _ in ([Self.vectorWireWrap()], "") },
      rotation: { _ in (0, false) },
      organizations: {
        await pinGate.enterAndWait()
        return [Organization(id: pinnedOrgID, name: "Spoofed Personal", isPersonal: true)]
      }
    )
    let pinRosters = MockOrgRosters(hasPin: { id, _ in
      id == pinnedOrgID && pinned.withLock { $0 }
    })
    let pinStore = try Self.makeStore(service: pinService, organizations: pinRosters)
    try await pinStore.refresh()

    let pendingPinned = Task { try await pinStore.sealingKey(organizationID: pinnedOrgID) }
    await pinGate.waitUntilEntered()
    pinned.withLock { $0 = true }
    await pinGate.release()

    #expect(try await pendingPinned.value == .rotationPending)
  }

  @Test func unknownRosterEntryKindPropagatesFromSealingKeyAndUserSealingKey() async throws {
    let adminSigner = Curve25519.Signing.PrivateKey()
    let orgID = "org-unknown-kind"
    let orgRef = KeyRef(scopeKind: .organization, scopeID: orgID, version: 1)
    let orgKeyBytes = Data(repeating: 0x7A, count: 32)
    let orgWire = try Self.wrapKey(
      orgKeyBytes,
      ref: orgRef,
      signerDeviceID: "admin-dev",
      signerPrivateKey: adminSigner
    )
    let adminRoster = VerifiedRoster(
      userScope: "user-admin",
      genesisHash: Data(repeating: 0x0A, count: 32),
      head: RosterHead(seq: 0, hash: Data(repeating: 0x0B, count: 32)),
      devices: [Self.makeDevice(id: "admin-dev", signingPub: adminSigner.publicKey.rawRepresentation)]
    )
    let unknownOrgError = OrgRosterError(rule: .unknownEntryKind, seq: 1, detail: "unknown kind future_org_kind")

    // 1. tryRefresh propagates OrgRosterError(.unknownEntryKind) instead of returning .rotationPending.
    let tryRefreshStore = try Self.makeStore(
      service: MockContentKeyService(
        wraps: { _ in ([orgWire], "") },
        rotation: { _ in (1, false) },
        organizations: { [Organization(id: orgID, name: "Team", isPersonal: false)] }
      ),
      organizations: MockOrgRosters(state: { _, _ in throw unknownOrgError })
    )
    await #expect(throws: unknownOrgError) {
      _ = try await tryRefreshStore.sealingKey(organizationID: orgID)
    }

    // 2. awaitInFlightRefresh propagates RosterError.unknownEntryKind to both sealingKey and userSealingKey.
    let gate = AsyncGate()
    let inFlightStore = try Self.makeStore(
      service: MockContentKeyService(
        wraps: { _ in
          await gate.enterAndWait()
          return ([orgWire], "")
        },
        rotation: { _ in (1, false) },
        organizations: { [Organization(id: orgID, name: "Team", isPersonal: false)] }
      ),
      organizations: MockOrgRosters(state: { _, _ in throw RosterError.unknownEntryKind })
    )
    let inFlight = Task { try await inFlightStore.refresh() }
    await gate.waitUntilEntered()
    let pendingOrg = Task { try await inFlightStore.sealingKey(organizationID: orgID) }
    let pendingUser = Task { try await inFlightStore.userSealingKey() }
    await gate.release()

    await #expect(throws: RosterError.unknownEntryKind) {
      try await inFlight.value
    }
    await #expect(throws: RosterError.unknownEntryKind) {
      _ = try await pendingOrg.value
    }
    await #expect(throws: RosterError.unknownEntryKind) {
      _ = try await pendingUser.value
    }

    // 3. revokedOrgDevices propagates OrgRosterError(.unknownEntryKind) after orgRosters cache is cleared.
    let shouldFailOrgRoster = Mutex(false)
    let revokedCheckStore = try Self.makeStore(
      service: MockContentKeyService(
        wraps: { _ in ([orgWire], "") },
        rotation: { _ in (1, false) },
        organizations: { [Organization(id: orgID, name: "Team", isPersonal: false)] }
      ),
      organizations: MockOrgRosters(state: { _, _ in
        if shouldFailOrgRoster.withLock({ $0 }) {
          throw unknownOrgError
        }
        return VerifiedOrganizationRoster(admins: [adminRoster], revokedDeviceIDs: [])
      })
    )
    try await revokedCheckStore.refresh()
    try await revokedCheckStore.setRoster(Self.testRoster())
    shouldFailOrgRoster.withLock { $0 = true }
    await #expect(throws: unknownOrgError) {
      _ = try await revokedCheckStore.sealingKey(organizationID: orgID)
    }
  }
}
