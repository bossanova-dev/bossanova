import BossCrypto
import Foundation
#if canImport(Security)
import Security
#endif

/// The content keys the iPhone app leaves for its notification extension, so a notification can
/// show the question it carries. They sit in the keychain, on this phone only, while the person has
/// "Answer from the notification" on.
public struct SharedContentKeys: Sendable {
  private struct Entry: Codable {
    let ref: KeyRef
    let key: Data
  }

  static func encode(_ keys: [KeyRef: Data]) throws -> Data {
    try JSONEncoder().encode(keys.map { Entry(ref: $0.key, key: $0.value) })
  }

  static func decode(_ data: Data) -> [KeyRef: Data] {
    let entries = (try? JSONDecoder().decode([Entry].self, from: data)) ?? []
    return Dictionary(entries.map { ($0.ref, $0.key) }, uniquingKeysWith: { first, _ in first })
  }

  #if canImport(Security)
  let service: String
  let group: String?

  /// `group` is an app group both can read; nil, for a test, is the caller's own keychain.
  public init(service: String = "dev.bossanova.notification-keys", group: String? = "group.dev.bossanova.ios") {
    self.service = service
    self.group = group
  }

  private var query: [String: Any] {
    var query: [String: Any] = [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: service,
      kSecAttrAccount as String: "content-keys",
      kSecAttrSynchronizable as String: false,
    ]
    if let group { query[kSecAttrAccessGroup as String] = group }
    return query
  }

  /// Replaces what was there. False when the keychain refused.
  @discardableResult
  public func save(_ keys: [KeyRef: Data]) -> Bool {
    guard !keys.isEmpty else { return clear() }
    guard let data = try? Self.encode(keys) else { return false }
    // A notification arrives while the phone is locked, but only after its first unlock.
    let values: [String: Any] = [
      kSecValueData as String: data,
      kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
    ]
    let status = SecItemUpdate(query as CFDictionary, values as CFDictionary)
    guard status == errSecItemNotFound else { return status == errSecSuccess }
    return SecItemAdd(query.merging(values) { $1 } as CFDictionary, nil) == errSecSuccess
  }

  public func load() -> [KeyRef: Data] {
    var result: CFTypeRef?
    let read = query.merging([kSecReturnData as String: true, kSecMatchLimit as String: kSecMatchLimitOne]) { $1 }
    guard SecItemCopyMatching(read as CFDictionary, &result) == errSecSuccess, let data = result as? Data else { return [:] }
    return Self.decode(data)
  }

  /// Forgets every key, as signing out and turning the setting off must.
  @discardableResult
  public func clear() -> Bool {
    let status = SecItemDelete(query as CFDictionary)
    return status == errSecSuccess || status == errSecItemNotFound
  }
  #endif
}
