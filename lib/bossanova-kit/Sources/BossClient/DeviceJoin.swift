import BossCore
import BossCrypto
import Dependencies
import Foundation
#if canImport(Security)
import Security
#endif
import Synchronization

public enum DeviceJoin {
  public static let maxLabelScalars = 64
  public static let lifetime: Duration = .seconds(600)

  /// Truncates `label` to at most `maxScalars` Unicode scalar values so it matches the Go and web
  /// approvers' rune/code-point slicing.
  public static func truncateLabel(_ label: String, maxScalars: Int = maxLabelScalars) -> String {
    String(label.unicodeScalars.prefix(maxScalars))
  }

  /// Formats the Mac app's join label for `hostName`, truncated to 64 Unicode scalars.
  public static func macLabel(hostName: String?) -> String {
    let trimmed = (hostName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let raw = trimmed.isEmpty ? "Bossanova for Mac" : "Bossanova for Mac on \(trimmed)"
    return truncateLabel(raw)
  }
}

public enum DeviceJoinRequestState: Sendable, Equatable {
  case unspecified
  case pending
  case committed
  case revealed
  case completed
  case expired
  case canceled
}

public struct DeviceJoinRequestRecord: Sendable, Equatable {
  public var id: String
  public var requesterPayload: Data
  public var approverCommit: Data
  public var approverSigningPublicKey: Data
  public var requesterNonce: Data
  public var approverNonce: Data
  public var state: DeviceJoinRequestState
  public var expiresAt: Date?

  public init(
    id: String,
    requesterPayload: Data,
    approverCommit: Data = Data(),
    approverSigningPublicKey: Data = Data(),
    requesterNonce: Data = Data(),
    approverNonce: Data = Data(),
    state: DeviceJoinRequestState,
    expiresAt: Date?
  ) {
    self.id = id
    self.requesterPayload = requesterPayload
    self.approverCommit = approverCommit
    self.approverSigningPublicKey = approverSigningPublicKey
    self.requesterNonce = requesterNonce
    self.approverNonce = approverNonce
    self.state = state
    self.expiresAt = expiresAt
  }
}

/// Transport seam for the requester side of device join requests.
/// Requesters never call `CompleteDeviceJoinRequest`; completion is proven by the verified roster.
public protocol DeviceJoinTransport: Sendable {
  func createDeviceJoinRequest(requesterPayload: Data) async throws -> DeviceJoinRequestRecord?
  func getDeviceJoinRequest(id: String) async throws -> DeviceJoinRequestRecord?
  func respondDeviceJoinRequest(id: String, requesterNonce: Data) async throws -> DeviceJoinRequestRecord?
}

public final class DeviceJoinRequester: Sendable {
  public enum Outcome: Sendable, Equatable {
    case waiting
    case comparing(code: String)
    case completed
  }

  public enum Error: Swift.Error, Sendable, Equatable, LocalizedError {
    case expired
    case verificationFailed

    public var errorDescription: String? {
      switch self {
      case .expired:
        "This join request expired."
      case .verificationFailed:
        "Join verification failed."
      }
    }
  }

  private struct State {
    var deadline: AnyClock<Duration>.Instant
    var commitment: Data?
    var approver: Data?
    var nonce: Data?
    var code: String?
    var isCompleted = false

    var outcome: Outcome {
      if isCompleted { return .completed }
      if let code { return .comparing(code: code) }
      return .waiting
    }
  }

  public let payload: DeviceJoinPayload
  public let encodedPayload: String
  public var requestID: String { payload.requestID }

  private let encodedPayloadData: Data
  private let clock: AnyClock<Duration>
  private let date: DateGenerator
  private let randomNonce: @Sendable () throws -> Data
  private let state: Mutex<State>

  public convenience init(
    keys: DeviceKeys,
    label: String,
    requestID: String? = nil,
    randomNonce: @escaping @Sendable () throws -> Data = DeviceJoinRequester.generateNonce
  ) throws {
    @Dependency(\.uuid) var uuid
    let resolvedID = requestID ?? uuid().uuidString.lowercased()
    let payload = DeviceJoinPayload(
      version: DeviceRoster.joinPayloadVersion,
      requestID: resolvedID,
      deviceKind: .browser,
      signingPub: keys.signingPublicKey,
      sealingPub: keys.sealingPublicKey,
      label: DeviceJoin.truncateLabel(label)
    )
    try self.init(payload: payload, randomNonce: randomNonce)
  }

  public init(
    payload: DeviceJoinPayload,
    randomNonce: @escaping @Sendable () throws -> Data = DeviceJoinRequester.generateNonce
  ) throws {
    @Dependency(\.continuousClock) var continuousClock
    @Dependency(\.date) var date
    let encoded = try DeviceRoster.encodeJoinPayload(payload)
    let clock = AnyClock(continuousClock)
    self.payload = payload
    self.encodedPayload = encoded
    self.encodedPayloadData = Data(encoded.utf8)
    self.clock = clock
    self.date = date
    self.randomNonce = randomNonce
    self.state = Mutex(State(deadline: clock.now.advanced(by: DeviceJoin.lifetime)))
  }

  /// The approver's 32-byte Ed25519 signing public key once it commits.
  public var approverSigningPublicKey: Data? {
    state.withLock { $0.approver }
  }

  /// The verified six-digit SAS code once the approver reveals its nonce.
  public var code: String? {
    state.withLock { $0.code }
  }

  /// Whether the relay reported the request as completed.
  public var isCompleted: Bool {
    state.withLock { $0.isCompleted }
  }

  /// Remaining monotonic lifetime before local expiry.
  public var remaining: Duration {
    let now = clock.now
    let deadline = state.withLock { $0.deadline }
    return now.duration(to: deadline)
  }

  /// Wall-clock expiry estimate for display countdowns.
  public var expiresAt: Date {
    date().addingTimeInterval(Self.seconds(from: remaining))
  }

  @discardableResult
  public func start(using transport: any DeviceJoinTransport) async throws -> Outcome {
    try Task.checkCancellation()
    try checkNotExpired()
    let raw = try await transport.createDeviceJoinRequest(requesterPayload: encodedPayloadData)
    try Task.checkCancellation()
    _ = try validate(raw)
    return state.withLock { $0.outcome }
  }

  public func poll(using transport: any DeviceJoinTransport) async throws -> Outcome {
    try Task.checkCancellation()
    try checkNotExpired()
    let raw = try await transport.getDeviceJoinRequest(id: payload.requestID)
    try Task.checkCancellation()
    let record = try validate(raw)
    switch record.state {
    case .completed:
      let hasExchange = state.withLock { $0.commitment != nil }
      if hasExchange || !record.approverNonce.isEmpty || !record.requesterNonce.isEmpty {
        return try await exchange(using: transport, initial: record)
      }
      state.withLock { $0.isCompleted = true }
      return .completed
    case .pending:
      return state.withLock { $0.outcome }
    case .committed, .revealed:
      return try await exchange(using: transport, initial: record)
    case .expired, .canceled:
      throw Error.expired
    case .unspecified:
      throw Error.verificationFailed
    }
  }

  private func checkNotExpired() throws {
    let now = clock.now
    let deadline = state.withLock { $0.deadline }
    if now >= deadline {
      throw Error.expired
    }
  }

  private func validate(_ record: DeviceJoinRequestRecord?) throws -> DeviceJoinRequestRecord {
    let now = clock.now
    let wallNow = date()
    return try state.withLock { state in
      if now >= state.deadline {
        throw Error.expired
      }
      guard let record,
        record.id == payload.requestID,
        record.requesterPayload == encodedPayloadData,
        let serverExpiresAt = record.expiresAt
      else {
        throw Error.verificationFailed
      }
      let serverRemaining = serverExpiresAt.timeIntervalSince(wallNow)
      if serverRemaining > 0 {
        let currentRemaining = Self.seconds(from: now.duration(to: state.deadline))
        if serverRemaining < currentRemaining {
          state.deadline = now.advanced(by: .seconds(serverRemaining))
        }
      }
      if now >= state.deadline || record.state == .expired || record.state == .canceled {
        throw Error.expired
      }
      return record
    }
  }

  private func exchange(
    using transport: any DeviceJoinTransport,
    initial: DeviceJoinRequestRecord
  ) async throws -> Outcome {
    guard initial.approverCommit.count == 32,
      initial.approverSigningPublicKey.count == 32
    else {
      throw Error.verificationFailed
    }

    let prepared: (commitment: Data, approver: Data, nonce: Data, shouldSendNonce: Bool) = try state.withLock { state in
      if state.commitment == nil {
        guard initial.state == .committed,
          initial.requesterNonce.isEmpty,
          initial.approverNonce.isEmpty
        else {
          throw Error.verificationFailed
        }
        let generated: Data
        do {
          generated = try randomNonce()
        } catch {
          throw Error.verificationFailed
        }
        guard generated.count == DeviceRoster.nonceSize else {
          throw Error.verificationFailed
        }
        state.commitment = initial.approverCommit
        state.approver = initial.approverSigningPublicKey
        state.nonce = generated
      }

      guard let commitment = state.commitment,
        let approver = state.approver,
        let nonce = state.nonce,
        initial.approverCommit == commitment,
        initial.approverSigningPublicKey == approver
      else {
        throw Error.verificationFailed
      }

      let shouldSendNonce = initial.state == .committed && initial.requesterNonce.isEmpty
      return (commitment, approver, nonce, shouldSendNonce)
    }

    var record = initial
    if prepared.shouldSendNonce {
      let rawResponse = try await transport.respondDeviceJoinRequest(
        id: payload.requestID,
        requesterNonce: prepared.nonce
      )
      try Task.checkCancellation()
      record = try validate(rawResponse)
    }

    guard record.approverCommit == prepared.commitment,
      record.approverSigningPublicKey == prepared.approver,
      record.requesterNonce == prepared.nonce
    else {
      throw Error.verificationFailed
    }

    if record.approverNonce.isEmpty {
      return try state.withLock { state in
        if state.code != nil {
          throw Error.verificationFailed
        }
        if record.state == .completed {
          state.isCompleted = true
          return .completed
        }
        return .waiting
      }
    }

    guard DeviceRoster.verifyJoinCommit(prepared.commitment, nonce: record.approverNonce) else {
      throw Error.verificationFailed
    }

    let sasCode: String
    do {
      sasCode = try DeviceRoster.joinSAS(
        requestID: payload.requestID,
        approverSigningPub: prepared.approver,
        requesterSigningPub: payload.signingPub,
        requesterSealingPub: payload.sealingPub,
        nonceA: record.approverNonce,
        nonceB: prepared.nonce
      )
    } catch {
      throw Error.verificationFailed
    }

    return state.withLock { state in
      state.code = sasCode
      if record.state == .completed {
        state.isCompleted = true
        return .completed
      }
      return .comparing(code: sasCode)
    }
  }

  private static func seconds(from duration: Duration) -> Double {
    Double(duration.components.seconds) + Double(duration.components.attoseconds) / 1e18
  }

  public static func generateNonce() throws -> Data {
    #if canImport(Security)
    var bytes = Data(count: DeviceRoster.nonceSize)
    let status = bytes.withUnsafeMutableBytes { ptr in
      SecRandomCopyBytes(kSecRandomDefault, DeviceRoster.nonceSize, ptr.baseAddress!)
    }
    guard status == errSecSuccess else {
      throw Error.verificationFailed
    }
    return bytes
    #else
    var rng = SystemRandomNumberGenerator()
    var bytes = Data(capacity: DeviceRoster.nonceSize)
    for _ in 0..<DeviceRoster.nonceSize {
      bytes.append(UInt8.random(in: 0...255, using: &rng))
    }
    return bytes
    #endif
  }
}

public enum DeviceEnrolmentError: Error, Sendable, Equatable, LocalizedError {
  case keyMismatch
  case invalidAnchorKey
  case keychainError(Int32)

  public var errorDescription: String? {
    switch self {
    case .keyMismatch:
      "\(ThisDevice.subject)’s sealing key is registered on the device roster with a different signing key."
    case .invalidAnchorKey:
      "The join anchor must be a 32-byte signing public key."
    case .keychainError(let status):
      "Keychain operation failed (\(status))."
    }
  }
}

/// This Mac's verified roster device ID and cloud viewer registry ID.
public struct DeviceEnrolment: Sendable, Equatable, Codable {
  public var deviceID: String
  public var registryID: String

  public init(deviceID: String, registryID: String) {
    self.deviceID = deviceID
    self.registryID = registryID
  }

  /// Adopts this Mac's enrolment from a verified roster.
  ///
  /// Returns an enrolment only when an active roster device holds this Mac's sealing key, matching
  /// signing key, and a non-empty cloud registry id. Throws `.keyMismatch` if an active device
  /// matches `sealingPub` with a different signing key; returns `nil` otherwise.
  public static func adopt(
    roster: VerifiedRoster,
    signingPub: Data,
    sealingPub: Data
  ) throws -> DeviceEnrolment? {
    guard signingPub.count == 32, sealingPub.count == 32 else {
      return nil
    }
    let matches = roster.devices.filter { $0.isActive && $0.sealingPub == sealingPub }
    guard !matches.isEmpty else {
      return nil
    }
    for device in matches {
      guard device.signingPub == signingPub else {
        throw DeviceEnrolmentError.keyMismatch
      }
    }
    guard let match = matches.first(where: { !$0.cloudID.isEmpty }) else {
      return nil
    }
    return DeviceEnrolment(deviceID: match.id, registryID: match.cloudID)
  }

  /// Whether the active roster entry for `deviceID` was signed by `approverSigningPublicKey`.
  public static func admittedByApprover(
    roster: VerifiedRoster,
    deviceID: String,
    approverSigningPublicKey: Data
  ) -> Bool {
    guard approverSigningPublicKey.count == 32,
      let device = roster.devices.first(where: { $0.id == deviceID && $0.isActive }),
      let admitter = roster.admittingDevice(for: device)
    else {
      return false
    }
    return admitter.signingPub == approverSigningPublicKey
  }

  /// The signing key of the device that admitted the active roster entry for `deviceID`, when that
  /// device is `admitterDeviceID`.
  ///
  /// A verified roster binds every device id to its signing key (`DeviceRoster.deviceID`), so an id
  /// learned over an authenticated channel authenticates the key this returns.
  public static func admitterSigningPublicKey(
    roster: VerifiedRoster,
    deviceID: String,
    admitterDeviceID: String
  ) -> Data? {
    guard !admitterDeviceID.isEmpty,
      let device = roster.devices.first(where: { $0.id == deviceID && $0.isActive }),
      let admitter = roster.admittingDevice(for: device),
      admitter.id == admitterDeviceID
    else {
      return nil
    }
    return admitter.signingPub
  }

  /// Pins this machine's own daemon as the join anchor for `deviceID` when `roster` shows that
  /// daemon admitted it. The daemon names itself over its local socket, the same local-user
  /// boundary that let it approve the join, so its key is trusted for the reason a compared code
  /// would establish. A daemon that reports no id, or one that did not sign the admission, pins
  /// nothing.
  public static func anchorToLocalDaemon(
    roster: VerifiedRoster,
    deviceID: String,
    daemon: any LocalDeviceApprover,
    store: any DeviceJoinAnchorStore,
    environment: CloudEnvironment,
    accountScope: String
  ) async {
    guard !accountScope.isEmpty,
      let daemonID = try? await daemon.ownRosterDeviceID(),
      let key = admitterSigningPublicKey(roster: roster, deviceID: deviceID, admitterDeviceID: daemonID)
    else {
      return
    }
    try? store.save(key, environment: environment, accountScope: accountScope)
  }
}

public protocol DeviceEnrolmentStore: Sendable {
  func load(environment: CloudEnvironment, accountScope: String) -> DeviceEnrolment?
  func save(_ enrolment: DeviceEnrolment, environment: CloudEnvironment, accountScope: String) throws
  func clear(environment: CloudEnvironment, accountScope: String) throws
}

/// Scoped store for the approver signing public key confirmed out-of-band via the SAS code.
public protocol DeviceJoinAnchorStore: Sendable {
  func load(environment: CloudEnvironment, accountScope: String) -> Data?
  func save(_ approverSigningPublicKey: Data, environment: CloudEnvironment, accountScope: String) throws
  func clear(environment: CloudEnvironment, accountScope: String) throws
}

/// The keychain account of an item kept per cloud and signed-in account, and per `item` when there
/// are several.
func scopedKeychainAccount(environment: CloudEnvironment, accountScope: String, item: String? = nil) -> String {
  let encode: (String) -> String = { value in
    let allowed = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_")
    var out = ""
    out.reserveCapacity(value.utf8.count)
    for byte in value.utf8 {
      let scalar = UnicodeScalar(byte)
      if allowed.contains(scalar) {
        out.unicodeScalars.append(scalar)
      } else {
        out += String(format: "%%%02X", byte)
      }
    }
    return out
  }
  return ([environment.name, accountScope] + [item].compactMap { $0 }).map(encode).joined(separator: ":")
}

#if canImport(Security)
/// Persists a verified `DeviceEnrolment` in the login keychain as a non-synchronizable
/// generic-password item accessible after first unlock on this device only.
public struct KeychainDeviceEnrolmentStore: DeviceEnrolmentStore {
  public static let defaultService = KeychainScope.service("dev.bossanova.app.device-enrolment")

  private struct StoredRecord: Codable, Equatable {
    var environment: String
    var accountScope: String
    var deviceID: String
    var registryID: String
  }

  public let service: String

  public init(service: String = defaultService) {
    self.service = service
  }

  private func baseQuery(environment: CloudEnvironment, accountScope: String) -> [String: Any] {
    [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: service,
      kSecAttrAccount as String: scopedKeychainAccount(environment: environment, accountScope: accountScope),
      kSecAttrSynchronizable as String: false,
    ]
  }

  public func load(environment: CloudEnvironment, accountScope: String) -> DeviceEnrolment? {
    guard !accountScope.isEmpty else { return nil }
    var query = baseQuery(environment: environment, accountScope: accountScope)
    query[kSecReturnData as String] = true
    query[kSecMatchLimit as String] = kSecMatchLimitOne
    var output: CFTypeRef?
    guard SecItemCopyMatching(query as CFDictionary, &output) == errSecSuccess,
      let data = output as? Data,
      let record = try? JSONDecoder().decode(StoredRecord.self, from: data),
      record.environment == environment.name,
      record.accountScope == accountScope,
      !record.deviceID.isEmpty,
      !record.registryID.isEmpty
    else {
      return nil
    }
    return DeviceEnrolment(deviceID: record.deviceID, registryID: record.registryID)
  }

  public func save(
    _ enrolment: DeviceEnrolment,
    environment: CloudEnvironment,
    accountScope: String
  ) throws {
    let base = baseQuery(environment: environment, accountScope: accountScope)
    let deleteStatus = SecItemDelete(base as CFDictionary)
    guard deleteStatus == errSecSuccess || deleteStatus == errSecItemNotFound else {
      throw DeviceEnrolmentError.keychainError(deleteStatus)
    }
    let record = StoredRecord(
      environment: environment.name,
      accountScope: accountScope,
      deviceID: enrolment.deviceID,
      registryID: enrolment.registryID
    )
    var addQuery = base
    addQuery[kSecValueData as String] = try JSONEncoder().encode(record)
    addQuery[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
    let addStatus = SecItemAdd(addQuery as CFDictionary, nil)
    guard addStatus == errSecSuccess else {
      throw DeviceEnrolmentError.keychainError(addStatus)
    }
  }

  public func clear(environment: CloudEnvironment, accountScope: String) throws {
    let status = SecItemDelete(baseQuery(environment: environment, accountScope: accountScope) as CFDictionary)
    guard status == errSecSuccess || status == errSecItemNotFound else {
      throw DeviceEnrolmentError.keychainError(status)
    }
  }
}

public struct KeychainDeviceJoinAnchorStore: DeviceJoinAnchorStore {
  public static let defaultService = KeychainScope.service("dev.bossanova.app.device-join-anchor")

  public let service: String

  public init(service: String = defaultService) {
    self.service = service
  }

  private func baseQuery(environment: CloudEnvironment, accountScope: String) -> [String: Any] {
    [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: service,
      kSecAttrAccount as String: scopedKeychainAccount(environment: environment, accountScope: accountScope),
      kSecAttrSynchronizable as String: false,
    ]
  }

  public func load(environment: CloudEnvironment, accountScope: String) -> Data? {
    guard !accountScope.isEmpty else { return nil }
    var query = baseQuery(environment: environment, accountScope: accountScope)
    query[kSecReturnData as String] = true
    query[kSecMatchLimit as String] = kSecMatchLimitOne
    var output: CFTypeRef?
    guard SecItemCopyMatching(query as CFDictionary, &output) == errSecSuccess,
      let data = output as? Data,
      data.count == 32
    else {
      return nil
    }
    return data
  }

  public func save(
    _ approverSigningPublicKey: Data,
    environment: CloudEnvironment,
    accountScope: String
  ) throws {
    guard approverSigningPublicKey.count == 32 else {
      throw DeviceEnrolmentError.invalidAnchorKey
    }
    let base = baseQuery(environment: environment, accountScope: accountScope)
    let deleteStatus = SecItemDelete(base as CFDictionary)
    guard deleteStatus == errSecSuccess || deleteStatus == errSecItemNotFound else {
      throw DeviceEnrolmentError.keychainError(deleteStatus)
    }
    var addQuery = base
    addQuery[kSecValueData as String] = approverSigningPublicKey
    addQuery[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
    let addStatus = SecItemAdd(addQuery as CFDictionary, nil)
    guard addStatus == errSecSuccess else {
      throw DeviceEnrolmentError.keychainError(addStatus)
    }
  }

  public func clear(environment: CloudEnvironment, accountScope: String) throws {
    let status = SecItemDelete(baseQuery(environment: environment, accountScope: accountScope) as CFDictionary)
    guard status == errSecSuccess || status == errSecItemNotFound else {
      throw DeviceEnrolmentError.keychainError(status)
    }
  }
}
#endif

public final class MemoryDeviceEnrolmentStore: DeviceEnrolmentStore, Sendable {
  private struct ScopeKey: Hashable, Sendable {
    var environment: String
    var accountScope: String
  }

  private let stored: Mutex<[ScopeKey: DeviceEnrolment]>

  public init() {
    self.stored = Mutex([:])
  }

  public init(
    _ enrolment: DeviceEnrolment,
    environment: CloudEnvironment,
    accountScope: String
  ) {
    self.stored = Mutex([ScopeKey(environment: environment.name, accountScope: accountScope): enrolment])
  }

  public func load(environment: CloudEnvironment, accountScope: String) -> DeviceEnrolment? {
    stored.withLock { $0[ScopeKey(environment: environment.name, accountScope: accountScope)] }
  }

  public func save(_ enrolment: DeviceEnrolment, environment: CloudEnvironment, accountScope: String) throws {
    stored.withLock { $0[ScopeKey(environment: environment.name, accountScope: accountScope)] = enrolment }
  }

  public func clear(environment: CloudEnvironment, accountScope: String) throws {
    _ = stored.withLock { $0.removeValue(forKey: ScopeKey(environment: environment.name, accountScope: accountScope)) }
  }
}

public final class MemoryDeviceJoinAnchorStore: DeviceJoinAnchorStore, Sendable {
  private struct ScopeKey: Hashable, Sendable {
    var environment: String
    var accountScope: String
  }

  private let stored: Mutex<[ScopeKey: Data]>

  public init() {
    self.stored = Mutex([:])
  }

  public func load(environment: CloudEnvironment, accountScope: String) -> Data? {
    stored.withLock { $0[ScopeKey(environment: environment.name, accountScope: accountScope)] }
  }

  public func save(_ approverSigningPublicKey: Data, environment: CloudEnvironment, accountScope: String) throws {
    guard approverSigningPublicKey.count == 32 else {
      throw DeviceEnrolmentError.invalidAnchorKey
    }
    stored.withLock { $0[ScopeKey(environment: environment.name, accountScope: accountScope)] = approverSigningPublicKey }
  }

  public func clear(environment: CloudEnvironment, accountScope: String) throws {
    _ = stored.withLock { $0.removeValue(forKey: ScopeKey(environment: environment.name, accountScope: accountScope)) }
  }
}
