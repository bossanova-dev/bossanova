import BossClient
import BossCrypto
import Foundation

extension PendingRosterReset {
  /// What the reset notice says happened, on either app.
  public var noticeTitle: String {
    "This account’s devices were reset on \(resetAt.formatted(date: .abbreviated, time: .shortened))"
  }

  public var noticeDescription: String {
    let kind = reset.deviceKind == .hostedService ? "hosted service" : reset.deviceKind.rawValue
    return "It was done from a \(kind) with fingerprint \(reset.fingerprint). If you did this, "
      + "compare the fingerprint shown on that device, then choose Trust this reset. If you didn’t, "
      + "someone else signed in to your account: don’t trust it, and change your password."
  }
}
