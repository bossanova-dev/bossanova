#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Testing

@testable import BossCrypto

@Suite struct DeviceRosterAnchorTests {
  static func loadLifecycle() throws -> (
    roster: VerifiedRoster,
    records: [RosterRecord],
    daemonSeed: Data,
    daemon: RosterDevice,
    cli: RosterDevice,
    mac: RosterDevice
  ) {
    let v = DeviceRosterVectorTests.vectors
    let hex = DeviceRosterVectorTests.hex
    let lifecycleCase = try #require(v.verifyCases.first { $0.name == "valid_full_lifecycle" })
    let records = lifecycleCase.records.map {
      RosterRecord(entry: hex($0.entry), signature: hex($0.signature))
    }
    let roster = try RosterVerifier.verify(userScope: lifecycleCase.userScope, records: records)
    let daemonSeed = hex(try #require(v.entries.first { $0.name == "genesis_daemon" }).signerSeed)
    let daemon = try #require(roster.devices.first { $0.kind == .daemon })
    let cli = try #require(roster.devices.first { $0.kind == .cli })
    let mac = try #require(roster.devices.first { $0.kind == .mac })
    return (roster, records, daemonSeed, daemon, cli, mac)
  }

  @Test func anchoredSetWithAuthenticatedAdmitterIsExactlyCLIAndMac() throws {
    let fixture = try Self.loadLifecycle()
    #expect(fixture.roster.admittingDevice(for: fixture.mac)?.id == fixture.cli.id)

    let anchored = fixture.roster.anchoredDevices(
      from: fixture.mac,
      authenticated: [fixture.cli.signingPub]
    )
    #expect(anchored == Set([fixture.cli.id, fixture.mac.id]))
  }

  @Test func anchoredSetIsEmptyWithoutAuthenticatedAdmitterOrForNonMac() throws {
    let fixture = try Self.loadLifecycle()

    #expect(
      fixture.roster.anchoredDevices(from: fixture.mac, authenticated: [fixture.daemon.signingPub]).isEmpty
    )
    #expect(fixture.roster.anchoredDevices(from: fixture.mac, authenticated: []).isEmpty)
    #expect(fixture.roster.anchoredDevices(from: nil, authenticated: [fixture.cli.signingPub]).isEmpty)
    #expect(
      fixture.roster.anchoredDevices(from: fixture.cli, authenticated: [fixture.cli.signingPub, fixture.daemon.signingPub]).isEmpty
    )
    #expect(
      fixture.roster.anchoredDevices(from: fixture.daemon, authenticated: [fixture.daemon.signingPub]).isEmpty
    )
    var revokedMac = fixture.mac
    revokedMac.isActive = false
    #expect(
      fixture.roster.anchoredDevices(from: revokedMac, authenticated: [fixture.cli.signingPub]).isEmpty
    )
  }

  @Test func revokedAdmitterLeavesAnchoredSetEmpty() throws {
    let fixture = try Self.loadLifecycle()
    let daemonKey = try Curve25519.Signing.PrivateKey(rawRepresentation: fixture.daemonSeed)

    let revokeCLIEntry = try DeviceRoster.encode(
      RosterEntry(
        userScope: fixture.roster.userScope,
        seq: fixture.roster.head.seq + 1,
        prevHash: fixture.roster.head.hash,
        kind: .revoke,
        deviceID: fixture.cli.id,
        createdAt: 1_700_000_008_000,
        signer: fixture.daemon.id
      )
    )
    let revokeCLISig = try daemonKey.signature(for: revokeCLIEntry)
    let updatedRecords = fixture.records + [RosterRecord(entry: revokeCLIEntry, signature: revokeCLISig)]

    let updatedRoster = try RosterVerifier.verify(userScope: fixture.roster.userScope, records: updatedRecords)
    let updatedCLI = try #require(updatedRoster.devices.first { $0.id == fixture.cli.id })
    #expect(!updatedCLI.isActive)
    let updatedMac = try #require(updatedRoster.devices.first { $0.id == fixture.mac.id })
    #expect(updatedMac.isActive)

    #expect(
      updatedRoster.anchoredDevices(from: updatedMac, authenticated: [fixture.cli.signingPub]).isEmpty
    )
  }

  @Test func revokedVoucherStopsTransitiveAnchoring() throws {
    let fixture = try Self.loadLifecycle()
    let daemonKey = try Curve25519.Signing.PrivateKey(rawRepresentation: fixture.daemonSeed)
    let cliSeed = DeviceRosterVectorTests.hex(
      try #require(DeviceRosterVectorTests.vectors.entries.first { $0.name == "add_mac" }).signerSeed
    )
    let cliKey = try Curve25519.Signing.PrivateKey(rawRepresentation: cliSeed)

    let helperKey = Curve25519.Signing.PrivateKey()
    let helperPub = helperKey.publicKey.rawRepresentation
    let helperID = try DeviceRoster.deviceID(helperPub)
    let addHelperEntry = try DeviceRoster.encode(
      RosterEntry(
        userScope: fixture.roster.userScope,
        seq: fixture.roster.head.seq + 1,
        prevHash: fixture.roster.head.hash,
        kind: .add,
        deviceID: helperID,
        deviceKind: .cli,
        label: "Helper CLI",
        signingPub: helperPub,
        createdAt: 1_700_000_008_000,
        signer: fixture.cli.id
      )
    )
    let rec8 = RosterRecord(entry: addHelperEntry, signature: try cliKey.signature(for: addHelperEntry))

    let leafKey = Curve25519.Signing.PrivateKey()
    let leafPub = leafKey.publicKey.rawRepresentation
    let leafID = try DeviceRoster.deviceID(leafPub)
    let addLeafEntry = try DeviceRoster.encode(
      RosterEntry(
        userScope: fixture.roster.userScope,
        seq: fixture.roster.head.seq + 2,
        prevHash: DeviceRoster.entryHash(addHelperEntry),
        kind: .add,
        deviceID: leafID,
        deviceKind: .daemon,
        label: "Leaf Daemon",
        signingPub: leafPub,
        createdAt: 1_700_000_009_000,
        signer: helperID
      )
    )
    let rec9 = RosterRecord(entry: addLeafEntry, signature: try helperKey.signature(for: addLeafEntry))

    let activeRoster = try RosterVerifier.verify(
      userScope: fixture.roster.userScope,
      records: fixture.records + [rec8, rec9]
    )
    let anchoredBefore = activeRoster.anchoredDevices(
      from: fixture.mac,
      authenticated: [fixture.cli.signingPub]
    )
    #expect(anchoredBefore == Set([fixture.cli.id, fixture.mac.id, helperID, leafID]))

    let revokeHelperEntry = try DeviceRoster.encode(
      RosterEntry(
        userScope: fixture.roster.userScope,
        seq: fixture.roster.head.seq + 3,
        prevHash: DeviceRoster.entryHash(addLeafEntry),
        kind: .revoke,
        deviceID: helperID,
        createdAt: 1_700_000_010_000,
        signer: fixture.daemon.id
      )
    )
    let rec10 = RosterRecord(entry: revokeHelperEntry, signature: try daemonKey.signature(for: revokeHelperEntry))
    let revokedRoster = try RosterVerifier.verify(
      userScope: fixture.roster.userScope,
      records: fixture.records + [rec8, rec9, rec10]
    )
    let anchoredAfter = revokedRoster.anchoredDevices(
      from: fixture.mac,
      authenticated: [fixture.cli.signingPub]
    )
    #expect(anchoredAfter == Set([fixture.cli.id, fixture.mac.id, helperID]))
    #expect(!anchoredAfter.contains(leafID))
  }

  @Test func deviceLookupFindsMacReturnsNilForUnknownAndThrowsOnKeyMismatch() throws {
    let fixture = try Self.loadLifecycle()

    let found = try fixture.roster.device(
      signingPublicKey: fixture.mac.signingPub,
      sealingPublicKey: Data()
    )
    #expect(found == fixture.mac)

    let unknownSigning = Curve25519.Signing.PrivateKey().publicKey.rawRepresentation
    #expect(
      try fixture.roster.device(signingPublicKey: unknownSigning, sealingPublicKey: Data()) == nil
    )

    #expect(
      try fixture.roster.device(signingPublicKey: fixture.daemon.signingPub, sealingPublicKey: Data()) == nil
    )

    let daemonKey = try Curve25519.Signing.PrivateKey(rawRepresentation: fixture.daemonSeed)
    let mac2Signing = Curve25519.Signing.PrivateKey().publicKey.rawRepresentation
    let mac2Sealing = Curve25519.KeyAgreement.PrivateKey().publicKey.rawRepresentation
    let mac2ID = try DeviceRoster.deviceID(mac2Signing)

    let addMac2Entry = try DeviceRoster.encode(
      RosterEntry(
        userScope: fixture.roster.userScope,
        seq: fixture.roster.head.seq + 1,
        prevHash: fixture.roster.head.hash,
        kind: .add,
        deviceID: mac2ID,
        deviceKind: .mac,
        label: "Second Mac",
        signingPub: mac2Signing,
        sealingPub: mac2Sealing,
        createdAt: 1_700_000_008_000,
        signer: fixture.daemon.id
      )
    )
    let addMac2Rec = RosterRecord(
      entry: addMac2Entry,
      signature: try daemonKey.signature(for: addMac2Entry)
    )
    let extendedRoster = try RosterVerifier.verify(
      userScope: fixture.roster.userScope,
      records: fixture.records + [addMac2Rec]
    )

    let foundMac2 = try extendedRoster.device(
      signingPublicKey: mac2Signing,
      sealingPublicKey: mac2Sealing
    )
    #expect(foundMac2?.id == mac2ID)

    let differentSealing = Curve25519.KeyAgreement.PrivateKey().publicKey.rawRepresentation
    #expect(throws: RosterError.deviceKeyMismatch) {
      try extendedRoster.device(signingPublicKey: mac2Signing, sealingPublicKey: differentSealing)
    }
  }

  @Test func browserKindEnrolledDeviceAnchorsAndResolvesWhileHostedServiceIsRejected() throws {
    let fixture = try Self.loadLifecycle()
    let daemonKey = try Curve25519.Signing.PrivateKey(rawRepresentation: fixture.daemonSeed)

    let browserSigning = Curve25519.Signing.PrivateKey().publicKey.rawRepresentation
    let browserSealing = Curve25519.KeyAgreement.PrivateKey().publicKey.rawRepresentation
    let browserID = try DeviceRoster.deviceID(browserSigning)
    let addBrowserEntry = try DeviceRoster.encode(
      RosterEntry(
        userScope: fixture.roster.userScope,
        seq: fixture.roster.head.seq + 1,
        prevHash: fixture.roster.head.hash,
        kind: .add,
        deviceID: browserID,
        deviceKind: .browser,
        label: "Bossanova for Mac",
        signingPub: browserSigning,
        sealingPub: browserSealing,
        createdAt: 1_700_000_008_000,
        signer: fixture.daemon.id
      )
    )
    let addBrowserRec = RosterRecord(
      entry: addBrowserEntry,
      signature: try daemonKey.signature(for: addBrowserEntry)
    )

    let hostedSigning = Curve25519.Signing.PrivateKey().publicKey.rawRepresentation
    let hostedID = try DeviceRoster.deviceID(hostedSigning)
    let addHostedEntry = try DeviceRoster.encode(
      RosterEntry(
        userScope: fixture.roster.userScope,
        seq: fixture.roster.head.seq + 2,
        prevHash: DeviceRoster.entryHash(addBrowserEntry),
        kind: .add,
        deviceID: hostedID,
        deviceKind: .hostedService,
        label: "Hosted",
        signingPub: hostedSigning,
        createdAt: 1_700_000_009_000,
        signer: fixture.daemon.id
      )
    )
    let addHostedRec = RosterRecord(
      entry: addHostedEntry,
      signature: try daemonKey.signature(for: addHostedEntry)
    )

    let extendedRoster = try RosterVerifier.verify(
      userScope: fixture.roster.userScope,
      records: fixture.records + [addBrowserRec, addHostedRec]
    )

    let foundBrowser = try #require(
      try extendedRoster.device(signingPublicKey: browserSigning, sealingPublicKey: browserSealing)
    )
    #expect(foundBrowser.id == browserID)
    #expect(foundBrowser.kind == .browser)

    let wrongSealing = Curve25519.KeyAgreement.PrivateKey().publicKey.rawRepresentation
    #expect(throws: RosterError.deviceKeyMismatch) {
      try extendedRoster.device(signingPublicKey: browserSigning, sealingPublicKey: wrongSealing)
    }

    let anchored = extendedRoster.anchoredDevices(
      from: foundBrowser,
      authenticated: [fixture.daemon.signingPub]
    )
    #expect(anchored.contains(fixture.daemon.id))
    #expect(anchored.contains(browserID))
    #expect(anchored.contains(hostedID))
    #expect(!anchored.contains(fixture.cli.id))
    #expect(!anchored.contains(fixture.mac.id))

    let hostedDevice = try #require(extendedRoster.devices.first { $0.id == hostedID })
    #expect(
      extendedRoster.anchoredDevices(from: hostedDevice, authenticated: [fixture.daemon.signingPub]).isEmpty
    )
    #expect(
      try extendedRoster.device(signingPublicKey: hostedSigning, sealingPublicKey: Data()) == nil
    )
  }
}
