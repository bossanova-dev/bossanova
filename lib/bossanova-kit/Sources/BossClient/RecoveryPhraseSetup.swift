import BossCore
import Foundation

/// Setting up the account's recovery phrase on this machine's own daemon, over its local socket.
/// bossd signs the new recovery key into the verified roster, so only something on this Mac can
/// do it, and only the public key ever reaches the daemon.
public protocol RecoveryPhraseSetup: Sendable {
  /// Whether this daemon is an active member of a verified roster that has no recovery key: the
  /// one state in which the person should be asked, since only a member can set the key.
  func recoveryPhraseNeeded() async throws -> Bool
  /// Installs `publicKey` as the roster's recovery key, replacing any previous one.
  func setRecoveryKey(publicKey: Data) async throws
}

extension UnconfiguredBackend: RecoveryPhraseSetup {
  public func recoveryPhraseNeeded() async throws -> Bool { throw Self.error }
  public func setRecoveryKey(publicKey: Data) async throws { throw Self.error }
}

/// The fake's roster has a recovery key once one is set; `recoveryKey` starts empty.
extension FakeBackend: RecoveryPhraseSetup {
  public func recoveryPhraseNeeded() async throws -> Bool {
    try read(\.recoveryKey).isEmpty
  }

  public func setRecoveryKey(publicKey: Data) async throws {
    record("setRecoveryKey")
    update { $0.recoveryKey = publicKey }
  }
}
