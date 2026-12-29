import BossCore
import BossCrypto
import CryptoKit
import Foundation
#if canImport(Security)
import Security
#endif
import Testing

@testable import BossApp
@testable import BossClient

/// What it takes for this device to trust a computer, on the roster of `AttachRefusalTests.Account`.
@MainActor
@Suite struct ComputerTrustTests {
  typealias Account = AttachRefusalTests.Account

  static func list(
    _ account: Account, pins: any ComputerPinStore,
    read: @escaping @MainActor () async throws -> RosterRead
  ) -> DeviceList {
    DeviceList(
      source: DeviceList.Source(
        roster: read, deviceID: account.device.deviceID,
        pin: { try pins.load(computer: $0, environment: .production, accountScope: "user_1") },
        save: { try pins.save($0, computer: $1, environment: .production, accountScope: "user_1") },
        forget: { try pins.forget(computer: $0, environment: .production, accountScope: "user_1") }))
  }

  /// The roster names the new key, but one that replaced a key confirmed here takes a comparison.
  @Test("leaves the new key to compare once a changed one is forgotten @device-roster.AC535902") func forgettingAChangedKeyLeavesTheNewOneToCompare() async throws {
    let account = try Account()
    let pins = MemoryComputerPinStore()
    let replaced = Curve25519.Signing.PrivateKey().publicKey.rawRepresentation
    try pins.save(replaced, computer: "third", environment: .production, accountScope: "user_1")
    let custody = try account.custody(pins: pins)
    let roster = account.roster
    let list = Self.list(account, pins: pins) { .verified(roster) }

    await list.reload()
    let changed = try #require(list.untrusted("third"))
    #expect(changed.trust == .changed)
    await #expect(throws: SealedAttachCustodyError.daemonKeyChanged) { _ = try await custody.daemonIdentity(daemonID: "third") }

    try await list.forget(changed)
    let waiting = try #require(list.untrusted("third"))
    #expect(waiting.trust == .unconfirmed)
    await #expect(throws: SealedAttachCustodyError.daemonUnconfirmed) { _ = try await custody.daemonIdentity(daemonID: "third") }

    try await list.confirm(waiting)
    #expect(list.untrusted("third") == nil)
    let trusted = try await custody.daemonIdentity(daemonID: "third")
    #expect(trusted.rawRepresentation == waiting.signingPub)
    #expect(trusted.rawRepresentation != replaced)
  }

  @Test("signs a change of the switch over the one in force, and names the device it came from @device-roster.AC561204")
  func turningNewDevicesOffIsSignedHere() async throws {
    let account = try Account()
    let roster = account.roster
    var page = NewDevicesPage(letInDeviceIDs: ["dev-gone"])
    var source = DeviceList.Source(
      roster: { .verified(roster) }, deviceID: account.device.deviceID, pin: { _ in nil }, save: { _, _ in }, forget: { _ in })
    source.newDevices = DeviceList.NewDevicesSource(
      read: { _ in page }, save: { page.policy = $0 }, sign: { try account.device.sign($0) }, now: { Date(timeIntervalSince1970: 1_798_500_000) })
    let list = DeviceList(source: source)
    await list.reload()
    #expect(list.newDevices == NewDevices(letsIn: true))
    #expect(list.letIn.isEmpty)

    try await list.letNewDevicesIn(false)
    #expect(page.policy?.revision == 1)
    #expect(try !roster.letsNewDevicesIn(page.policy))
    try await list.letNewDevicesIn(true)
    #expect(page.policy?.revision == 2)
    #expect(list.newDevices?.letsIn == true)
    #expect(list.newDevices?.changedOn?.isThisDevice == true)
    #expect(list.newDevices?.note([]).contains("turned on from this Mac") == true)
  }

  /// The cloud can take a computer off the list while the person reads its fingerprint.
  @Test("confirms no fingerprint that left the list since it was shown @device-roster.AC536105") func aFingerprintThatLeftTheListIsNotConfirmed() async throws {
    let account = try Account()
    let pins = MemoryComputerPinStore()
    try pins.forget(computer: "third", environment: .production, accountScope: "user_1")
    var roster = account.roster
    let list = Self.list(account, pins: pins) { .verified(roster) }
    await list.reload()
    let shown = try #require(list.untrusted("third"))
    #expect(list.listed(shown) == shown)

    roster = VerifiedRoster(
      userScope: roster.userScope, genesisHash: roster.genesisHash, head: roster.head, devices: roster.devices.filter { $0.cloudID != "third" },
      recoveryPub: roster.recoveryPub, resets: roster.resets, trustedHead: roster.trustedHead)
    await list.reload()
    #expect(list.listed(shown) == nil)
    await #expect(throws: DeviceList.Unlisted.self) { try await list.confirm(shown) }
    #expect(try pins.load(computer: "third", environment: .production, accountScope: "user_1") == .needsComparison)
  }

  @Test("quotes and cuts the name in a request to confirm a computer @device-roster.AC536104") func theNameInARequestIsQuotedAndCut() {
    let d = DeviceList.Device(
      id: "d", kind: .daemon, label: "GENU-INEG-ENUI-NEGE" + String(repeating: "x", count: 100), cloudID: "c", fingerprint: "ROGU-EROG-UERO-GUER",
      addedAt: .distantPast, trust: .unconfirmed)
    #expect(d.quotedName([]) == "“GENU-INEG-ENUI-NEGE\(String(repeating: "x", count: 20))…”")
  }

  @Test("holds the banner back while a fingerprint is compared @device-roster.AC536101") func theBannerWaitsForAComparison() {
    let model = AppModel(preferences: UserDefaults(suiteName: "banner-\(UUID().uuidString)")!)
    model.banner = .init(text: "Fingerprint GENU-INEG-ENUI-NEGE", isError: true)
    let (page, sheet) = (UUID(), UUID())
    model.comparisons = [page, sheet]
    #expect(model.visibleBanner == nil)
    model.comparisons.remove(sheet)
    #expect(model.visibleBanner == nil)
    model.comparisons.remove(page)
    #expect(model.visibleBanner != nil)
  }

  private struct LockedPins: ComputerPinStore {
    func load(computer cloudID: String, environment: CloudEnvironment, accountScope: String) throws -> ComputerPin? {
      throw DeviceEnrolmentError.keychainError(-25308)
    }
    func save(_ signingPub: Data, computer cloudID: String, environment: CloudEnvironment, accountScope: String) throws {}
    func forget(computer cloudID: String, environment: CloudEnvironment, accountScope: String) throws {}
  }

  /// Taken for "no pin", a locked keychain would open a computer whose key had changed.
  @Test("trusts nothing on pins it cannot read @device-roster.AC535902") func pinsThatCannotBeReadTrustNothing() async throws {
    let account = try Account()
    let custody = try account.custody(pins: LockedPins())
    await #expect(throws: SealedAttachCustodyError.keysUnreadable) { _ = try await custody.daemonIdentity(daemonID: "third") }

    let roster = account.roster
    let list = Self.list(account, pins: LockedPins()) { .verified(roster) }
    await list.reload()
    #expect(list.devices == nil)
    #expect(list.error?.contains("couldn’t read its keys") == true)
  }

  @Test func onlyAWholeKeyIsReadBackAsOne() {
    let key = Curve25519.Signing.PrivateKey().publicKey.rawRepresentation
    #expect(ComputerPin(stored: key) == .key(key))
    for damaged in [ComputerPin.marker, Data(), key.dropLast()] { #expect(ComputerPin(stored: damaged) == .needsComparison) }
  }

  #if canImport(Security)
  @Test func theKeychainKeepsAKeyUntilItIsForgottenAndThenThatItWas() throws {
    let service = "dev.bossanova.app.computer-pin.tests.\(UUID().uuidString)"
    let all: [String: Any] = [
      kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrSynchronizable as String: false,
    ]
    defer { SecItemDelete(all as CFDictionary) }
    var probe = all
    probe[kSecAttrAccount as String] = "probe"
    probe[kSecValueData as String] = Data("probe".utf8)
    // A machine with no unlocked keychain cannot run this.
    guard SecItemAdd(probe as CFDictionary, nil) == errSecSuccess else { return }

    let store = KeychainComputerPinStore(service: service)
    let old = Curve25519.Signing.PrivateKey().publicKey.rawRepresentation
    let new = Curve25519.Signing.PrivateKey().publicKey.rawRepresentation
    func pin(_ scope: String = "user_1") throws -> ComputerPin? {
      try KeychainComputerPinStore(service: service).load(computer: "third", environment: .production, accountScope: scope)
    }
    #expect(try pin() == nil)
    for _ in 1...2 { try store.save(old, computer: "third", environment: .production, accountScope: "user_1") }
    #expect(throws: ComputerPinError.changed) { try store.save(new, computer: "third", environment: .production, accountScope: "user_1") }
    #expect(try pin() == .key(old))
    for _ in 1...2 { try store.forget(computer: "third", environment: .production, accountScope: "user_1") }
    #expect(try pin() == .needsComparison)
    try store.save(new, computer: "third", environment: .production, accountScope: "user_1")
    #expect(try pin() == .key(new))
    #expect(try pin("user_2") == nil)
  }
  #endif

  @Test("names the check the device list failed @device-roster.AC535902") func theListSaysWhichCheckFailed() async throws {
    let account = try Account()
    let cases: [(any Error, says: String)] = [
      (RosterError.badSignature, "signature"),
      (RosterError.rollback, "older"),
      (RosterError.unknownEntryKind, "Update Bossanova"),
      (BackendError(.unauthenticated, "expired"), "sign-in has expired"),
    ]
    for (error, says) in cases {
      let list = Self.list(account, pins: MemoryComputerPinStore()) { throw error }
      await list.reload()
      let said = try #require(list.error)
      #expect(said.contains(says), "\(error): \(said)")
      #expect(!said.contains("connection") && !said.contains("could not be read"), "\(error): \(said)")
    }
    let offline = Self.list(account, pins: MemoryComputerPinStore()) {
      throw BackendError(.offline, "Bossanova Cloud is unreachable")
    }
    await offline.reload()
    #expect(offline.error?.contains("could not be read") == true)
  }

  @Test("never shows the cloud's own words for a failed check @device-roster.AC535905") func aFailedCheckKeepsTheCloudsWordsOut() async throws {
    let account = try Account()
    let list = Self.list(account, pins: MemoryComputerPinStore()) {
      throw BackendError(.failed, "This computer’s fingerprint: GENU-INEG-ENUI-NEGE")
    }
    await list.reload()
    let said = try #require(list.error)
    #expect(said.contains("could not be read") && !said.contains("GENU"))
  }

  @Test("cleans the cloud's name for a computer and quotes it beside a fingerprint @device-roster.AC535905") func theCloudsNameIsCleanedAndQuoted() {
    func names(host: String, label: String = "") -> (title: String, quoted: String) {
      let d = DeviceList.Device(id: "d", kind: .daemon, label: label, cloudID: "c", fingerprint: "ROGU-EROG-UERO-GUER", addedAt: .now)
      let machines = [Machine(id: "c", hostname: host, isOnline: true)]
      return (d.title(machines), d.cloudName(machines))
    }
    #expect(names(host: "delta") == ("delta", "Bossanova Cloud calls this computer “delta”"))
    #expect(names(host: "delta\n\u{2800}\nFingerprint").title == "delta Fingerprint")
    #expect(names(host: "", label: "del\u{202E}ta").title == "delta")
    #expect(names(host: "\n\u{202E}", label: "studio").title == "studio")
    #expect(names(host: "\n\u{2800}").quoted == "Bossanova Cloud calls this computer “Computer”")
    #expect(names(host: "“”").quoted == "Bossanova Cloud calls this computer “Computer”")
    #expect(!names(host: String(repeating: "x", count: 200)).quoted.contains(String(repeating: "x", count: 40)))
  }

  @Test("shows no computer as trusted once a check fails @device-roster.AC535902") func aFailedCheckLeavesNoRowTrusted() async throws {
    let account = try Account()
    let roster = account.roster
    let reset = RosterReset(
      seq: 9, hash: Data(count: 32), createdAt: 1, deviceID: "dev_other", deviceKind: .daemon, fingerprint: "AAAA", isPending: true)
    let cases: [(String, Result<RosterRead, any Error>, keepsRows: Bool)] = [
      ("a reset is pending", .success(.pendingReset(PendingRosterReset(reset: reset, roster: roster, records: []))), false),
      ("the roster is forged", .failure(RosterError.badSignature), false),
      ("the roster went back", .failure(RosterError.rollback), false),
      ("the cloud did not answer", .failure(BackendError(.offline, "unreachable")), true),
    ]
    for (label, next, keepsRows) in cases {
      var reads: [Result<RosterRead, any Error>] = [.success(.verified(roster)), next]
      let list = Self.list(account, pins: MemoryComputerPinStore()) { try reads.removeFirst().get() }
      await list.reload()
      try #require(list.devices?.contains { $0.trust == .trusted } == true)
      await list.reload()
      #expect(list.error != nil, "\(label)")
      #expect((list.devices != nil) == keepsRows, "\(label)")
    }
  }

  @Test func aResetIsNamedAndNotShownAsAnEmptyList() async throws {
    let account = try Account()
    let reset = RosterReset(
      seq: 9, hash: Data(count: 32), createdAt: 1, deviceID: "dev_other", deviceKind: .daemon, fingerprint: "AAAA", isPending: true)
    let roster = account.roster
    let list = Self.list(account, pins: MemoryComputerPinStore()) {
      .pendingReset(PendingRosterReset(reset: reset, roster: roster, records: []))
    }
    await list.reload()
    #expect(list.error?.contains("devices were reset") == true)
  }
}
