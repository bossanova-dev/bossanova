import BossCore
import BossCrypto
import Foundation
#if canImport(Security)
import Security
#endif
import Synchronization

/// What this device keeps about one computer.
public enum ComputerPin: Sendable, Equatable {
  /// The signing key the person confirmed by comparing fingerprints.
  case key(Data)
  /// The person forgot a key the computer no longer has. Only a comparison trusts it again,
  /// whoever else vouches for it.
  case needsComparison

  static let marker = Data("needs-comparison".utf8)

  /// Anything but a key takes a comparison, so a pin that was damaged trusts nothing.
  init(stored: Data) { self = stored.count == 32 ? .key(stored) : .needsComparison }
}

/// The computers a person confirmed on this device, one pin per computer and account. The web keeps
/// the confirmed keys too (`viewerKeyStore.ts`).
public protocol ComputerPinStore: Sendable {
  /// Throws when the pin cannot be read, so that a computer whose key changed never passes for one
  /// without a pin.
  func load(computer cloudID: String, environment: CloudEnvironment, accountScope: String) throws -> ComputerPin?
  /// Keeps the first key: a different one is refused until the person forgets the old.
  func save(_ signingPub: Data, computer cloudID: String, environment: CloudEnvironment, accountScope: String) throws
  /// Drops the key and leaves `.needsComparison` in its place.
  func forget(computer cloudID: String, environment: CloudEnvironment, accountScope: String) throws
}

public enum ComputerPinError: Error, Equatable, LocalizedError {
  case invalidKey, changed

  public var errorDescription: String? {
    switch self {
    case .invalidKey: "This computer’s key could not be read. Pull to refresh, then try again."
    case .changed: "\(ThisDevice.subject) confirmed a different key for this computer. Forget the old one first."
    }
  }
}

/// How far this device trusts one computer on the account's roster.
public enum ComputerTrust: Sendable, Equatable {
  /// On the verified roster, with no other key confirmed here.
  case trusted
  /// Its key changed since it was confirmed here, and the person forgot the old one: they compare
  /// the new one once.
  case unconfirmed
  /// Confirmed here with another key than the roster now names.
  case changed

  /// An approved device trusts every active computer on the roster it has verified: one of the
  /// person's own devices signed each of them in, and they share the content keys already. The
  /// pinned head keeps a later roster from replacing one (`daemonTrust.ts`). `pin` returns what is
  /// kept here for a computer's cloud id, by those who confirmed it before that was so.
  public static func of(_ computer: RosterDevice, pin: (String) throws -> ComputerPin?) rethrows -> ComputerTrust {
    switch try pin(computer.cloudID) {
    case .key(let pinned)?: pinned == computer.signingPub ? .trusted : .changed
    case .needsComparison?: .unconfirmed
    case nil: .trusted
    }
  }
}

#if canImport(Security)
/// Keeps the pins in the keychain of this device alone.
public struct KeychainComputerPinStore: ComputerPinStore {
  public let service: String

  public init(service: String = KeychainScope.service("dev.bossanova.app.computer-pin")) { self.service = service }

  private func query(_ cloudID: String, _ environment: CloudEnvironment, _ accountScope: String) -> [String: Any] {
    [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: service,
      kSecAttrAccount as String: scopedKeychainAccount(environment: environment, accountScope: accountScope, item: cloudID),
      kSecAttrSynchronizable as String: false,
    ]
  }

  public func load(computer cloudID: String, environment: CloudEnvironment, accountScope: String) throws -> ComputerPin? {
    guard !accountScope.isEmpty, !cloudID.isEmpty else { return nil }
    var q = query(cloudID, environment, accountScope)
    q[kSecReturnData as String] = true
    q[kSecMatchLimit as String] = kSecMatchLimitOne
    var output: CFTypeRef?
    let status = SecItemCopyMatching(q as CFDictionary, &output)
    if status == errSecItemNotFound { return nil }
    guard status == errSecSuccess, let data = output as? Data else { throw DeviceEnrolmentError.keychainError(status) }
    return ComputerPin(stored: data)
  }

  public func save(_ signingPub: Data, computer cloudID: String, environment: CloudEnvironment, accountScope: String) throws {
    guard signingPub.count == 32, !cloudID.isEmpty, !accountScope.isEmpty else { throw ComputerPinError.invalidKey }
    let q = query(cloudID, environment, accountScope)
    guard try !add(signingPub, q) else { return }
    if case .key(let kept)? = try load(computer: cloudID, environment: environment, accountScope: accountScope) {
      guard kept == signingPub else { throw ComputerPinError.changed }
      return
    }
    try update(signingPub, q)
  }

  /// False when something is kept under `query` already.
  private func add(_ value: Data, _ query: [String: Any]) throws -> Bool {
    var item = query
    item[kSecValueData as String] = value
    item[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
    let status = SecItemAdd(item as CFDictionary, nil)
    guard status == errSecSuccess || status == errSecDuplicateItem else { throw DeviceEnrolmentError.keychainError(status) }
    return status == errSecSuccess
  }

  private func update(_ value: Data, _ query: [String: Any]) throws {
    let status = SecItemUpdate(query as CFDictionary, [kSecValueData as String: value] as CFDictionary)
    guard status == errSecSuccess else { throw DeviceEnrolmentError.keychainError(status) }
  }

  public func forget(computer cloudID: String, environment: CloudEnvironment, accountScope: String) throws {
    let q = query(cloudID, environment, accountScope)
    if try !add(ComputerPin.marker, q) { try update(ComputerPin.marker, q) }
  }
}
#endif

public final class MemoryComputerPinStore: ComputerPinStore, Sendable {
  private let pins = Mutex<[String: ComputerPin]>([:])

  public init() {}

  private func key(_ cloudID: String, _ environment: CloudEnvironment, _ accountScope: String) -> String {
    scopedKeychainAccount(environment: environment, accountScope: accountScope, item: cloudID)
  }

  public func load(computer cloudID: String, environment: CloudEnvironment, accountScope: String) -> ComputerPin? {
    pins.withLock { $0[key(cloudID, environment, accountScope)] }
  }

  public func save(_ signingPub: Data, computer cloudID: String, environment: CloudEnvironment, accountScope: String) throws {
    guard signingPub.count == 32, !cloudID.isEmpty, !accountScope.isEmpty else { throw ComputerPinError.invalidKey }
    try pins.withLock {
      let at = key(cloudID, environment, accountScope)
      if case .key(let kept)? = $0[at], kept != signingPub { throw ComputerPinError.changed }
      $0[at] = .key(signingPub)
    }
  }

  public func forget(computer cloudID: String, environment: CloudEnvironment, accountScope: String) throws {
    pins.withLock { $0[key(cloudID, environment, accountScope)] = .needsComparison }
  }
}
