#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Testing

@testable import BossCrypto

@Suite struct NewDevicePolicyTests {
  struct Vector: Decodable {
    var name: String
    var seedHex: String
    var userScope: String
    var revision: UInt64
    var letsIn: Bool
    var setAt: UInt64
    var signerDeviceId: String
    var statementHex: String
    var signatureHex: String

    var policy: NewDevicePolicy {
      NewDevicePolicy(
        revision: revision, letsIn: letsIn, setAt: setAt, signerDeviceID: signerDeviceId, signature: DeviceRosterVectorTests.hex(signatureHex))
    }

    /// The roster of the person the vector is for, with the device that signed it.
    func roster(isActive: Bool = true, isPending: Bool = false) throws -> VerifiedRoster {
      let key = try Curve25519.Signing.PrivateKey(rawRepresentation: DeviceRosterVectorTests.hex(seedHex)).publicKey.rawRepresentation
      let signer = RosterDevice(
        id: try DeviceRoster.deviceID(key), kind: .browser, label: "", signingPub: key, sealingPub: Data(), cloudID: "", isActive: isActive,
        addedSeq: 0, addedAt: 0, addedBy: "", isPending: isPending)
      return VerifiedRoster(userScope: userScope, genesisHash: Data(), head: RosterHead(seq: 0, hash: Data()), devices: [signer])
    }
  }

  /// The file the Go and TypeScript tests read too.
  static let vectors: [Vector] = {
    struct File: Decodable { var vectors: [Vector] }
    let root = (0..<5).reduce(URL(fileURLWithPath: #filePath)) { url, _ in url.deletingLastPathComponent() }
    let data = try! Data(contentsOf: root.appendingPathComponent("lib/bossalib/contract/cloud/deviceroster/testdata/new-device-policy.json"))
    let decoder = JSONDecoder()
    decoder.keyDecodingStrategy = .convertFromSnakeCase
    return try! decoder.decode(File.self, from: data).vectors
  }()

  @Test("signs the bytes the other clients sign, and accepts their signature @device-roster.AC561203", arguments: vectors)
  func matchesTheSharedVectors(_ v: Vector) throws {
    #expect(try v.policy.statement(userScope: v.userScope) == DeviceRosterVectorTests.hex(v.statementHex))
    #expect(try v.roster().letsNewDevicesIn(v.policy) == v.letsIn)
  }

  @Test("lets in until it was turned off, and on only while its signer is trusted @device-roster.AC561203")
  func followsTheRuleEveryComputerFollows() throws {
    let off = try #require(Self.vectors.first { !$0.letsIn })
    let on = try #require(Self.vectors.first { $0.letsIn })
    #expect(try on.roster().letsNewDevicesIn(nil))
    #expect(try !on.roster(isActive: false).letsNewDevicesIn(on.policy))
    #expect(try !off.roster(isActive: false).letsNewDevicesIn(off.policy))
    #expect(throws: RosterError.unauthorizedSigner) { try on.roster(isPending: true).letsNewDevicesIn(on.policy) }
    var forged = off.policy
    forged.letsIn = true
    #expect(throws: RosterError.badSignature) { try off.roster().letsNewDevicesIn(forged) }
  }
}
