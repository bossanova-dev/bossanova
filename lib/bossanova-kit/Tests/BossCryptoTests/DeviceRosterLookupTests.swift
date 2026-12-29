#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Testing

@testable import BossCrypto

@Suite struct DeviceRosterLookupTests {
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

  @Test func browserKindEnrolledDeviceResolvesWhileHostedServiceIsRejected() throws {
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

    #expect(
      try extendedRoster.device(signingPublicKey: hostedSigning, sealingPublicKey: Data()) == nil
    )
  }
}
