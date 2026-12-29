import BossClient
import BossCore
import BossCrypto
import Foundation

/// Whether the account's computers let in a device that only signed in, and since when.
public struct NewDevices: Sendable, Equatable {
  public var letsIn: Bool
  /// Unset while nobody ever changed it.
  public var changedAt: Date?
  /// The device that changed it, while it is still on the account.
  public var changedOn: DeviceList.Device?

  public init(letsIn: Bool, changedAt: Date? = nil, changedOn: DeviceList.Device? = nil) {
    self.letsIn = letsIn
    self.changedAt = changedAt
    self.changedOn = changedOn
  }

  public static let title = "Let new devices in when I sign in"
  public static let question = "Let new devices in when you sign in?"
  public static let cost =
    "Whoever signs in as you can then read every session, on any device. That includes someone who gets into your email, and it means Bossanova’s own servers could let a device in too. Today neither can, without one of your devices.\n\nYou get an email and an alert each time a device is let in."
  public static let tag = "Let in by sign-in"
  public static let failure = "Could not change this. Check your connection and try again."

  /// What it does now, with who set it and when once somebody has.
  public func note(_ machines: [Machine]) -> String {
    guard letsIn else {
      return "A new device is approved as soon as you sign in on it, with no tap on another one. Anyone who gets into your account gets in too."
    }
    guard let changedAt else {
      return "A new device is approved as soon as you sign in on it, while one of your computers is running. Anyone who gets into your account gets in too."
    }
    let day = changedAt.formatted(.dateTime.month(.abbreviated).day())
    let from = changedOn.map { $0.isThisDevice ? ThisDevice.words : $0.title(machines) }
    return "On since \(day)\(from.map { ", turned on from \($0)" } ?? ""). One of your computers has to be running to let a device in."
  }
}

extension DeviceEnrolModel {
  public static let noComputerTitle = "None of your computers is running"
  public static let noComputerNote = "So nothing could let \(ThisDevice.words) in by itself. Start one of them, or approve it below."

  /// Which computer is letting this device in.
  public func lettingInNote(_ machines: [Machine]) -> String {
    let name = machines.first { connectedDaemonIDs.contains($0.id) }.map { DisplayText.clean($0.hostname) } ?? ""
    return "\(name.isEmpty ? "One of your computers" : name) is adding it to your devices. This takes a few seconds."
  }
}

extension DeviceList {
  /// Where the setting is kept, and the key this device signs a change with.
  public struct NewDevicesSource {
    var read: @MainActor (_ sinceSeq: UInt64) async throws -> NewDevicesPage
    var save: @MainActor (NewDevicePolicy) async throws -> Void
    var sign: @MainActor (Data) throws -> Data
    var now: @MainActor () -> Date = { Date() }
  }

  /// Signs whether signing in is enough for a new device, over the policy in force now.
  func signedPolicy(_ letsIn: Bool, roster: VerifiedRoster, by deviceID: String, _ source: NewDevicesSource) async throws -> NewDevicePolicy {
    let current = try await source.read(roster.head.seq + 1).policy
    var policy = NewDevicePolicy(
      revision: (current?.revision ?? 0) + 1, letsIn: letsIn, setAt: UInt64(source.now().timeIntervalSince1970), signerDeviceID: deviceID)
    policy.signature = try source.sign(try policy.statement(userScope: roster.userScope))
    return policy
  }
}
