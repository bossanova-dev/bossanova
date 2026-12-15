import BossClient
import BossCore
import BossProto
import Foundation

/// The recovery phrase over bossd's own socket, as `boss devices recovery setup` sets it. The
/// phrase and its private key stay in the app; bossd receives only the public key.
extension LocalDaemonBackend: RecoveryPhraseSetup {
  public func recoveryPhraseNeeded() async throws -> Bool {
    let roster = try call(await client.listRosterDevices(request: .init(), headers: [:]))
    return Self.recoveryPhraseNeeded(roster)
  }

  public func setRecoveryKey(publicKey: Data) async throws {
    var req = Bossanova_V1_SetRecoveryKeyRequest()
    req.publicKey = publicKey
    _ = try call(await client.setRecoveryKey(request: req, headers: [:]))
  }

  /// The same rule the boss CLI applies: an active member of a verified roster with no recovery
  /// key. A daemon that is not a member cannot set one, so it is never asked.
  public static func recoveryPhraseNeeded(_ roster: Bossanova_V1_ListRosterDevicesResponse) -> Bool {
    roster.membershipStatus == "member" && !roster.hasRecoveryKey_p
  }
}
