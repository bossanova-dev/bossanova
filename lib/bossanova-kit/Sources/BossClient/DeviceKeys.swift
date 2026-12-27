import BossCrypto
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
#if canImport(Security)
import Security
#endif
import Synchronization

/// Errors thrown while loading, generating or deleting this device's identity keys.
public enum DeviceKeyError: Error, Sendable, Equatable, LocalizedError {
  /// The stored Keychain item was not a valid 64-byte X25519 + Ed25519 private key pair.
  /// Stored corrupt material is never overwritten automatically so an enrolled roster entry is not orphaned.
  case corruptKeyMaterial
  /// A Keychain Security framework call failed with the given `OSStatus`.
  case keychainError(Int32)

  public var errorDescription: String? {
    switch self {
    case .corruptKeyMaterial:
      "Stored device key material is corrupt and was not overwritten."
    case .keychainError(let status):
      "Keychain operation failed (\(status))."
    }
  }
}

/// This Mac's X25519 sealing key and Ed25519 signing key pair.
///
/// The private keys stay `internal` to `BossClient` so later parts can open HPKE boxes and sign
/// without exposing raw private bytes across the public API.
public struct DeviceKeys: Sendable, CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
  static let serializedByteCount = 64
  private static let keyByteCount = 32

  let sealingPrivateKey: Curve25519.KeyAgreement.PrivateKey
  let signingPrivateKey: Curve25519.Signing.PrivateKey

  /// The canonical `dev_...` roster device identifier derived from `signingPublicKey`.
  public let deviceID: String

  /// The unified `XXXX-XXXX-XXXX-XXXX` device fingerprint over both public keys.
  public let fingerprint: String

  /// Raw 32-byte Ed25519 signing public key.
  public var signingPublicKey: Data {
    signingPrivateKey.publicKey.rawRepresentation
  }

  /// Raw 32-byte X25519 sealing public key.
  public var sealingPublicKey: Data {
    sealingPrivateKey.publicKey.rawRepresentation
  }

  /// Signs `data` with this device's Ed25519 signing key.
  public func sign(_ data: Data) throws -> Data {
    try signingPrivateKey.signature(for: data)
  }

  public var description: String {
    "DeviceKeys(deviceID: \(deviceID), fingerprint: \(fingerprint))"
  }

  public var debugDescription: String {
    description
  }

  public var customMirror: Mirror {
    Mirror(
      self,
      children: [
        "deviceID": deviceID,
        "fingerprint": fingerprint,
        "signingPublicKey": signingPublicKey,
        "sealingPublicKey": sealingPublicKey,
      ],
      displayStyle: .struct
    )
  }

  init(
    sealingPrivateKey: Curve25519.KeyAgreement.PrivateKey,
    signingPrivateKey: Curve25519.Signing.PrivateKey
  ) throws {
    self.sealingPrivateKey = sealingPrivateKey
    self.signingPrivateKey = signingPrivateKey
    let signingPub = signingPrivateKey.publicKey.rawRepresentation
    let sealingPub = sealingPrivateKey.publicKey.rawRepresentation
    self.deviceID = try DeviceRoster.deviceID(signingPub)
    self.fingerprint = try Fingerprint.device(signingPublicKey: signingPub, sealingPublicKey: sealingPub)
  }

  var serializedPrivateKeys: Data {
    sealingPrivateKey.rawRepresentation + signingPrivateKey.rawRepresentation
  }

  init(serializedPrivateKeys data: Data) throws {
    guard data.count == Self.serializedByteCount else {
      throw DeviceKeyError.corruptKeyMaterial
    }
    let sealingBytes = Data(data.prefix(Self.keyByteCount))
    let signingBytes = Data(data.dropFirst(Self.keyByteCount))
    let sealing: Curve25519.KeyAgreement.PrivateKey
    let signing: Curve25519.Signing.PrivateKey
    do {
      sealing = try Curve25519.KeyAgreement.PrivateKey(rawRepresentation: sealingBytes)
      signing = try Curve25519.Signing.PrivateKey(rawRepresentation: signingBytes)
    } catch {
      throw DeviceKeyError.corruptKeyMaterial
    }
    try self.init(sealingPrivateKey: sealing, signingPrivateKey: signing)
  }

  static func generate() throws -> DeviceKeys {
    try DeviceKeys(
      sealingPrivateKey: Curve25519.KeyAgreement.PrivateKey(),
      signingPrivateKey: Curve25519.Signing.PrivateKey()
    )
  }
}

/// Custody interface for this device's key pair.
public protocol DeviceKeyStore: Sendable {
  func load() throws -> DeviceKeys?
  func loadOrCreate() throws -> DeviceKeys
  func delete() throws
}

#if canImport(Security)
/// Stores one device key pair per cloud environment in the login keychain as a single
/// non-synchronizable generic-password item (64 raw bytes: sealing then signing).
public struct KeychainDeviceKeyStore: DeviceKeyStore {
  public static let defaultService = KeychainScope.service("dev.bossanova.app.device")

  public let service: String
  public let account: String

  public init(service: String = defaultService, account: String) {
    self.service = service
    self.account = account
  }

  public init(service: String = defaultService, environment: CloudEnvironment) {
    self.init(service: service, account: environment.name)
  }

  private var baseQuery: [String: Any] {
    [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: service,
      kSecAttrAccount as String: account,
      kSecAttrSynchronizable as String: false,
    ]
  }

  public func load() throws -> DeviceKeys? {
    var query = baseQuery
    query[kSecReturnData as String] = true
    query[kSecMatchLimit as String] = kSecMatchLimitOne

    var output: CFTypeRef?
    let status = SecItemCopyMatching(query as CFDictionary, &output)
    switch status {
    case errSecSuccess:
      guard let data = output as? Data else {
        throw DeviceKeyError.corruptKeyMaterial
      }
      return try DeviceKeys(serializedPrivateKeys: data)
    case errSecItemNotFound:
      return nil
    default:
      throw DeviceKeyError.keychainError(status)
    }
  }

  public func loadOrCreate() throws -> DeviceKeys {
    if let existing = try load() {
      return existing
    }
    return try createOrLoadExisting()
  }

  func createOrLoadExisting() throws -> DeviceKeys {
    let fresh = try DeviceKeys.generate()
    var query = baseQuery
    query[kSecValueData as String] = fresh.serializedPrivateKeys
    query[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly

    let status = SecItemAdd(query as CFDictionary, nil)
    switch status {
    case errSecSuccess:
      return fresh
    case errSecDuplicateItem:
      guard let winner = try load() else {
        throw DeviceKeyError.keychainError(errSecItemNotFound)
      }
      return winner
    default:
      throw DeviceKeyError.keychainError(status)
    }
  }

  public func delete() throws {
    let status = SecItemDelete(baseQuery as CFDictionary)
    guard status == errSecSuccess || status == errSecItemNotFound else {
      throw DeviceKeyError.keychainError(status)
    }
  }
}
#endif

/// In-memory `DeviceKeyStore` for tests and previews.
public final class MemoryDeviceKeyStore: DeviceKeyStore, Sendable {
  private let stored: Mutex<DeviceKeys?>

  public init(_ keys: DeviceKeys? = nil) {
    self.stored = Mutex(keys)
  }

  public func load() throws -> DeviceKeys? {
    stored.withLock { $0 }
  }

  public func loadOrCreate() throws -> DeviceKeys {
    try stored.withLock { current in
      if let current {
        return current
      }
      let fresh = try DeviceKeys.generate()
      current = fresh
      return fresh
    }
  }

  public func delete() throws {
    stored.withLock { $0 = nil }
  }
}
