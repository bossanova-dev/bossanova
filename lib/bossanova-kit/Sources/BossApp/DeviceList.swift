import BossClient
import BossCore
import BossCrypto
import Foundation
import Observation

/// The devices on this account, and which of its computers this one trusts (the web's Devices
/// page). A computer opens its terminal, takes files and hands over review pages here, unless its
/// key changed since a person confirmed it on this device: then they compare the new one once.
@MainActor
@Observable
public final class DeviceList {
  public struct Device: Identifiable, Sendable, Equatable {
    public let id: String
    public let kind: RosterDeviceKind
    /// The name the device gave itself, often empty for a computer.
    public let label: String
    /// A computer's daemon id, which its sessions name.
    public let cloudID: String
    public let fingerprint: String
    public let addedAt: Date
    public let isThisDevice: Bool
    /// Nil for anything but a computer.
    public let trust: ComputerTrust?
    /// The device that added it.
    public let addedBy: String
    /// The key the fingerprint was made from, so what is kept is what was compared.
    let signingPub: Data

    public init(
      id: String, kind: RosterDeviceKind, label: String, cloudID: String = "", fingerprint: String, addedAt: Date,
      isThisDevice: Bool = false, trust: ComputerTrust? = nil, addedBy: String = "", signingPub: Data = Data()
    ) {
      self.id = id
      self.kind = kind
      self.label = label
      self.cloudID = cloudID
      self.fingerprint = fingerprint
      self.addedAt = addedAt
      self.isThisDevice = isThisDevice
      self.trust = trust
      self.addedBy = addedBy
      self.signingPub = signingPub
    }

    /// The computer's host name where a daemon gave one, else its label, else what it is.
    public func title(_ machines: [Machine]) -> String {
      let host = kind == .daemon ? machines.first { $0.id == cloudID }?.hostname ?? "" : ""
      return [host, label].map(DisplayText.clean).first { !$0.isEmpty } ?? kindWords
    }

    /// The name in quotation marks and cut to size, for a sentence that asks the person to confirm
    /// this computer.
    public func quotedName(_ machines: [Machine]) -> String {
      let name = DisplayText.quoted(title(machines))
      return "“\(name.isEmpty ? kindWords : name)”"
    }

    /// The name as a sentence about the cloud, for beside a fingerprint to compare. The cloud can
    /// put another computer's fingerprint in the name, so the name never stands there on its own.
    public func cloudName(_ machines: [Machine]) -> String { "Bossanova Cloud calls this computer \(quotedName(machines))" }

    public var kindWords: String { kind.words }
  }

  /// What a person compares a fingerprint with. The cloud decides which computers are listed and
  /// what they are called, so only what a computer says about its own key proves anything: its own
  /// bossd reads that fingerprint, for the Mac app and the terminal alike.
  public static let comparison =
    "On the computer itself, open Bossanova, then Settings and Security & access. Confirm only if its own fingerprint there is the same as this one. The name shown here proves nothing. If you see no fingerprint there, update Bossanova on that computer first."

  /// Why a fingerprint that was opened to compare can no longer be confirmed.
  public nonisolated static let unlisted = "This fingerprint is no longer on your device list, so it can’t be confirmed. Close this and look at the list again."

  struct Unlisted: LocalizedError {
    var errorDescription: String? { DeviceList.unlisted }
  }

  /// Where the roster and the keys kept here come from.
  public struct Source {
    var roster: @MainActor () async throws -> RosterRead
    var deviceID: String
    var pin: (String) throws -> ComputerPin?
    var save: (Data, String) throws -> Void
    var forget: (String) throws -> Void
    var newDevices: NewDevicesSource?
  }

  /// Nil until the list has been read.
  public private(set) var devices: [Device]?
  public private(set) var error: String?
  /// Whether signing in is enough for a new device; nil until it was read.
  public private(set) var newDevices: NewDevices?
  /// The devices a computer let in because somebody signed in on them, as the cloud recorded it.
  public private(set) var letInIDs: Set<String> = []
  @ObservationIgnored private var roster: VerifiedRoster?
  @ObservationIgnored private let source: Source?
  @ObservationIgnored private let previewTrusts: (Device) -> Void

  public init(source: Source) {
    self.source = source
    previewTrusts = { _ in }
  }

  /// A list to look at, for previews and screenshots. Confirming works on it, and `trusts` hears of it.
  public init(
    preview devices: [Device], newDevices: NewDevices? = nil, letIn: Set<String> = [], trusts: @escaping (Device) -> Void = { _ in }
  ) {
    source = nil
    previewTrusts = trusts
    self.devices = devices
    self.newDevices = newDevices
    letInIDs = letIn
  }

  public func reload() async {
    guard let source else { return }
    do {
      let read = try await source.roster()
      guard !Task.isCancelled else { return }
      show(read)
      // What the setting cannot tell, the computers' trust does not wait for.
      try? await readNewDevices()
    } catch is CancellationError {
    } catch {
      fail(error)
    }
  }

  private func readNewDevices() async throws {
    guard let source = source?.newDevices, let roster else { return }
    let page = try await source.read(roster.head.seq + 1)
    letInIDs = page.letInDeviceIDs
    // A policy that does not verify lets nothing in, and shows as off.
    let letsIn = (try? roster.letsNewDevicesIn(page.policy)) ?? false
    newDevices = NewDevices(
      letsIn: letsIn, changedAt: page.policy.map { Date(timeIntervalSince1970: TimeInterval($0.setAt)) },
      changedOn: devices?.first { $0.id == page.policy?.signerDeviceID })
  }

  /// Reads which devices were let in by sign-in, and the list again when there is another one.
  public func refreshLetIn() async {
    let known = letInIDs
    do { try await readNewDevices() } catch { return }
    if error != nil || !letInIDs.isSubset(of: known) { await reload() }
  }

  /// Changes whether signing in is enough for a new device. This device signs it.
  public func letNewDevicesIn(_ letsIn: Bool) async throws {
    guard let source else {
      newDevices = NewDevices(letsIn: letsIn, changedAt: Date(), changedOn: devices?.first(where: \.isThisDevice))
      return
    }
    guard let to = source.newDevices, let roster else { throw SealedAttachCustodyError.checkFailed }
    try await to.save(try await signedPolicy(letsIn, roster: roster, by: source.deviceID, to))
    await reload()
  }

  /// The devices let in by sign-in that are still on the account, this one aside.
  public var letIn: [Device] { (devices ?? []).filter { letInIDs.contains($0.id) && !$0.isThisDevice } }

  /// Names the check that failed, in the app's own words: the error's can be the cloud's.
  static func words(_ error: any Error) -> String {
    let why = SealedAttachCustodyError(error)
    return why == .checkFailed ? "Your devices could not be read. Try again." : why.localizedDescription
  }

  /// Shows what a read of the roster found. Only a verified roster says whom to trust.
  func show(_ read: RosterRead) {
    guard let source else { return }
    do {
      devices = try Self.rows(read, source)
      if case .verified(let verified) = read { roster = verified } else { roster = nil }
      error = nil
    } catch {
      fail(error)
    }
  }

  /// A check that failed leaves no row standing, or a computer would read "Trusted" beside the error.
  /// A read that got no answer says nothing against the rows already checked.
  private func fail(_ error: any Error) {
    switch SealedAttachCustodyError(error) {
    case .checkFailed, .signInExpired: break
    default: devices = nil
    }
    self.error = Self.words(error)
  }

  private static func rows(_ read: RosterRead, _ source: Source) throws -> [Device] {
    if case .pendingReset = read { throw SealedAttachCustodyError.rosterResetPending }
    guard case .verified(let roster) = read, let me = roster.devices.first(where: { $0.id == source.deviceID && $0.isActive }) else { return [] }
    func trust(_ d: RosterDevice) throws -> ComputerTrust? {
      guard d.kind == .daemon, !d.cloudID.isEmpty else { return nil }
      do { return try ComputerTrust.of(d, pin: source.pin) } catch {
        throw SealedAttachCustodyError.keysUnreadable
      }
    }
    return try roster.devices.filter(\.isActive).map { d in
      Device(
        id: d.id, kind: d.kind, label: d.label, cloudID: d.cloudID,
        fingerprint: (try? Fingerprint.device(signingPublicKey: d.signingPub, sealingPublicKey: d.sealingPub)) ?? "",
        addedAt: Date(timeIntervalSince1970: TimeInterval(d.addedAt)), isThisDevice: d.id == me.id,
        trust: try trust(d), addedBy: d.addedBy, signingPub: d.signingPub)
    }
  }

  /// The computer behind `daemonID` when this device does not trust it yet.
  public func untrusted(_ daemonID: String) -> Device? {
    devices?.first { $0.cloudID == daemonID && $0.trust != nil && $0.trust != .trusted }
  }

  /// The computers a person is asked to compare, as their keys have changed.
  public var toCompare: [Device] { (devices ?? []).filter { $0.trust == .unconfirmed || $0.trust == .changed } }

  /// `device` as the list has it now, or nil once the list no longer has its fingerprint.
  public func listed(_ device: Device) -> Device? {
    devices?.first { $0.id == device.id && $0.signingPub == device.signingPub && $0.fingerprint == device.fingerprint }
  }

  /// Keeps the computer's key once the person has compared its fingerprint. The list can change
  /// under the person's hand, so a key it no longer has is refused.
  public func confirm(_ device: Device) async throws {
    guard listed(device) != nil else { throw Unlisted() }
    if let source {
      try source.save(device.signingPub, device.cloudID)
      await reload()
    } else {
      set(device, .trusted)
      previewTrusts(device)
    }
  }

  /// Drops a key confirmed here that the roster no longer names. The new one takes a comparison.
  public func forget(_ device: Device) async throws {
    if let source {
      try source.forget(device.cloudID)
      await reload()
    } else {
      set(device, .unconfirmed)
    }
  }

  private func set(_ device: Device, _ trust: ComputerTrust) {
    guard let at = devices?.firstIndex(where: { $0.id == device.id && $0.signingPub == device.signingPub }), let d = devices?[at] else { return }
    devices?[at] = Device(
      id: d.id, kind: d.kind, label: d.label, cloudID: d.cloudID, fingerprint: d.fingerprint, addedAt: d.addedAt,
      isThisDevice: d.isThisDevice, trust: trust, addedBy: d.addedBy, signingPub: d.signingPub)
  }
}

extension RosterDeviceKind {
  /// The kind as people know it: what the list and an approval call a device.
  public var words: String {
    switch self {
    case .daemon: "Computer"
    case .browser: "Browser"
    case .cli: "CLI"
    case .mac: "Mac"
    case .hostedService: "Hosted service"
    }
  }
}
