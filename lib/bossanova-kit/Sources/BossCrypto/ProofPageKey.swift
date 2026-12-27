#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation

/// Binds a hosted proof page's key to the daemon, this device, the page's head and the signed
/// request that asked for it (`services/bossd/internal/streamseal/proof_page_key.go`).
public struct ProofPageKeyContext: Sendable, Equatable {
  public var daemonID: String
  public var viewerDeviceID: String
  public var sessionID: String
  public var prNumber: Int
  public var headSHA: String
  public var requestNonce: Data

  public init(daemonID: String, viewerDeviceID: String, sessionID: String, prNumber: Int, headSHA: String, requestNonce: Data) {
    self.daemonID = daemonID
    self.viewerDeviceID = viewerDeviceID
    self.sessionID = sessionID
    self.prNumber = prNumber
    self.headSHA = headSHA
    self.requestNonce = requestNonce
  }

  var isValid: Bool {
    ![daemonID, viewerDeviceID, sessionID, headSHA].contains("") && prNumber > 0 && requestNonce.count == 16
  }

  private func fields(_ prefix: String) -> Data {
    var d = Data(prefix.utf8)
    for f in [daemonID, viewerDeviceID, sessionID, String(prNumber), headSHA] { d.appendField(Data(f.utf8)) }
    d.appendField(requestNonce)
    return d
  }

  var info: Data { fields("bossanova proof page key v1\u{0}") }

  func statement(viewerPublicKey: Data, box: Data) -> Data {
    var d = fields("bossanova signed proof page key v1\u{0}")
    d.appendField(viewerPublicKey)
    d.appendField(box)
    return d
  }
}

public enum ProofPageKey {
  /// Checks the daemon's signature against its pinned identity, then opens the box with this
  /// device's key. Returns the key as the page address's `#k=` fragment.
  public static func open(
    box: Data, signature: Data, viewer: Curve25519.KeyAgreement.PrivateKey,
    daemonIdentity: Curve25519.Signing.PublicKey, context: ProofPageKeyContext
  ) throws -> String {
    guard context.isValid, box.count > 32 else { throw StreamSealError.invalidContext }
    let statement = context.statement(viewerPublicKey: viewer.publicKey.rawRepresentation, box: box)
    guard daemonIdentity.isValidSignature(signature, for: statement) else { throw StreamSealError.badSignature }
    var recipient = try HPKE.Recipient(
      privateKey: viewer, ciphersuite: AttachKey.suite, info: context.info, encapsulatedKey: box.prefix(32))
    let key = try recipient.open(box.dropFirst(32))
    guard key.count == 32 else { throw StreamSealError.badKey }
    return "#k=" + DeviceSignature.base64URLEncode(key)
  }

  /// Seals `key` to the viewer and signs it, as the daemon does, so tests can round-trip.
  public static func seal(
    key: Data, viewer: Curve25519.KeyAgreement.PublicKey, identity: Curve25519.Signing.PrivateKey, context: ProofPageKeyContext
  ) throws -> (box: Data, signature: Data) {
    guard context.isValid else { throw StreamSealError.invalidContext }
    var sender = try HPKE.Sender(recipientKey: viewer, ciphersuite: AttachKey.suite, info: context.info)
    let sealed = try sender.seal(key)
    let box = sender.encapsulatedKey + sealed
    return (box, try identity.signature(for: context.statement(viewerPublicKey: viewer.rawRepresentation, box: box)))
  }
}
