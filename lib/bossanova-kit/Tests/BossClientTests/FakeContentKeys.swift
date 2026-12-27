import BossCrypto
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Synchronization

@testable import BossClient

/// Content keys that seal under one organization and one user key, so a test can open what the
/// Mac sealed and see which key it chose.
final class FakeContentKeys: ContentKeyProvider {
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

  func all() async throws -> [KeyRef: Data] {
    hasKeys ? [Self.organizationRef: Self.organizationKey, Self.userRef: Self.userKey] : [:]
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
