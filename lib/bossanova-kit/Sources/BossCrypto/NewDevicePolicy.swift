#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation

/// One device's signed choice of whether signing in is enough for a new device to join. The user it
/// is for is part of the signed bytes and comes from the roster it is checked against.
public struct NewDevicePolicy: Sendable, Equatable {
  /// One more than the policy it replaces, starting at 1.
  public var revision: UInt64
  public var letsIn: Bool
  /// Unix seconds.
  public var setAt: UInt64
  public var signerDeviceID: String
  public var signature: Data

  public init(revision: UInt64, letsIn: Bool, setAt: UInt64, signerDeviceID: String, signature: Data = Data()) {
    self.revision = revision
    self.letsIn = letsIn
    self.setAt = setAt
    self.signerDeviceID = signerDeviceID
    self.signature = signature
  }

  static let domain = "bossanova new device policy v1\u{0}"

  /// The bytes its signer signs.
  public func statement(userScope: String) throws -> Data {
    guard revision > 0, !userScope.isEmpty, !signerDeviceID.isEmpty else { throw RosterError.invalidEntry }
    var (revisionBytes, setAtBytes) = (Data(), Data())
    revisionBytes.appendUInt64(revision)
    setAtBytes.appendUInt64(setAt)
    var framed = Data(Self.domain.utf8)
    framed.appendField(Data(userScope.utf8))
    framed.appendField(revisionBytes)
    framed.appendField(Data([letsIn ? 1 : 0]))
    framed.appendField(setAtBytes)
    framed.appendField(Data(signerDeviceID.utf8))
    return framed
  }
}

extension VerifiedRoster {
  /// Whether signing in is enough for a new device, by the rule every computer follows: yes until
  /// somebody changes it, off for good once a device turned it off, and on only while the device that
  /// turned it on is still trusted. Throws on a policy that does not verify, which lets nothing in.
  public func letsNewDevicesIn(_ policy: NewDevicePolicy?) throws -> Bool {
    guard let policy else { return true }
    guard let signer = devices.first(where: { $0.id == policy.signerDeviceID }),
      !signer.isPending, signer.kind.canSign, signer.signingPub.count == DeviceRoster.keySize
    else { throw RosterError.unauthorizedSigner }
    guard let key = try? Curve25519.Signing.PublicKey(rawRepresentation: signer.signingPub),
      key.isValidSignature(policy.signature, for: try policy.statement(userScope: userScope))
    else { throw RosterError.badSignature }
    return policy.letsIn && signer.isActive
  }
}
