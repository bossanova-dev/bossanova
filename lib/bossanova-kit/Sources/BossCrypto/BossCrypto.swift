#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation

// The terminal's end-to-end encryption, ported from bossd's streamseal
// (services/bossd/internal/streamseal) and checked against its vectors.json byte for byte. The
// daemon seals a fresh attach key to the viewer device's X25519 key with HPKE and signs the
// result with its Ed25519 identity; both sides then derive one AES-256-GCM key per direction and
// number frames from 1.

public enum StreamSealError: Error, Equatable {
  case invalidContext
  case badSignature
  case badKey
  case closed
}

/// What an attach key is bound to.
public struct AttachContext: Sendable, Equatable {
  public var daemonID: String
  public var viewerDeviceID: String
  public var attachID: String
  public var chatID: String

  public init(daemonID: String, viewerDeviceID: String, attachID: String, chatID: String) {
    self.daemonID = daemonID
    self.viewerDeviceID = viewerDeviceID
    self.attachID = attachID
    self.chatID = chatID
  }

  var isValid: Bool { !daemonID.isEmpty && !viewerDeviceID.isEmpty && !attachID.isEmpty && !chatID.isEmpty }

  func fields(_ prefix: String) -> Data {
    var d = Data(prefix.utf8)
    for f in [daemonID, viewerDeviceID, attachID, chatID] { d.appendField(Data(f.utf8)) }
    return d
  }

  /// The HPKE info string.
  public var info: Data { fields("bossanova terminal attach key v1\u{0}") }

  /// What the daemon signs: the context, the viewer's public key and the sealed box.
  public func statement(viewerPublicKey: Data, box: Data) -> Data {
    var d = fields("bossanova signed terminal attach key v1\u{0}")
    d.appendField(viewerPublicKey)
    d.appendField(box)
    return d
  }
}

extension Data {
  /// A uint32 big-endian length, then the bytes.
  mutating func appendField(_ field: Data) {
    var n = UInt32(field.count).bigEndian
    Swift.withUnsafeBytes(of: &n) { append(contentsOf: $0) }
    append(field)
  }

  mutating func appendUInt64(_ v: UInt64) {
    var n = v.bigEndian
    Swift.withUnsafeBytes(of: &n) { append(contentsOf: $0) }
  }
}

public enum AttachKey {
  static let suite = HPKE.Ciphersuite(kem: .Curve25519_HKDF_SHA256, kdf: .HKDF_SHA256, aead: .AES_GCM_256)

  /// Verifies the daemon's signature, then opens the sealed box (`enc || ciphertext`) with the
  /// viewer's key. Returns the 32-byte attach key.
  public static func open(
    box: Data, signature: Data, viewer: Curve25519.KeyAgreement.PrivateKey,
    daemonIdentity: Curve25519.Signing.PublicKey, context: AttachContext
  ) throws -> SymmetricKey {
    guard context.isValid, box.count > 32 else { throw StreamSealError.invalidContext }
    let statement = context.statement(viewerPublicKey: viewer.publicKey.rawRepresentation, box: box)
    guard daemonIdentity.isValidSignature(signature, for: statement) else { throw StreamSealError.badSignature }
    let enc = box.prefix(32)
    let ciphertext = box.dropFirst(32)
    var recipient = try HPKE.Recipient(privateKey: viewer, ciphersuite: suite, info: context.info, encapsulatedKey: enc)
    let key = try recipient.open(ciphertext)
    guard key.count == 32 else { throw StreamSealError.badKey }
    return SymmetricKey(data: key)
  }

  /// Seals `key` to the viewer and signs it, as the daemon does. The app needs only `open`; this
  /// side exists so tests can round-trip.
  public static func seal(
    key: SymmetricKey, viewer: Curve25519.KeyAgreement.PublicKey, identity: Curve25519.Signing.PrivateKey,
    context: AttachContext
  ) throws -> (box: Data, signature: Data) {
    guard context.isValid else { throw StreamSealError.invalidContext }
    var sender = try HPKE.Sender(recipientKey: viewer, ciphersuite: suite, info: context.info)
    let ct = try sender.seal(key.withUnsafeBytes { Data($0) })
    let box = sender.encapsulatedKey + ct
    let sig = try identity.signature(for: context.statement(viewerPublicKey: viewer.rawRepresentation, box: box))
    return (box, sig)
  }
}

public enum FrameDirection: UInt8, Sendable {
  case daemonToViewer = 1
  case viewerToDaemon = 2
  case viewerUploadToDaemon = 3
}

enum FrameCipher {
  static func key(_ attachKey: SymmetricKey, _ direction: FrameDirection) -> SymmetricKey {
    var info = Data("bossanova terminal frame v1\u{0}".utf8)
    info.append(direction.rawValue)
    return HKDF<SHA256>.deriveKey(inputKeyMaterial: attachKey, salt: Data(), info: info, outputByteCount: 32)
  }

  static func nonce(_ counter: UInt64) throws -> AES.GCM.Nonce {
    var n = Data(count: 4)
    n.appendUInt64(counter)
    return try AES.GCM.Nonce(data: n)
  }

  static func aad(_ attachID: String, _ direction: FrameDirection, _ counter: UInt64) -> Data {
    var d = Data()
    d.appendField(Data(attachID.utf8))
    d.append(direction.rawValue)
    d.appendUInt64(counter)
    return d
  }
}

/// Seals outgoing frames, numbering them from 1.
public struct FrameSealer: Sendable {
  let key: SymmetricKey
  let direction: FrameDirection
  let attachID: String
  public private(set) var counter: UInt64 = 0

  public init(attachKey: SymmetricKey, direction: FrameDirection, attachID: String) throws {
    guard !attachID.isEmpty else { throw StreamSealError.invalidContext }
    key = FrameCipher.key(attachKey, direction)
    self.direction = direction
    self.attachID = attachID
  }

  /// The frame's counter and its ciphertext with the tag appended.
  public mutating func seal(_ plain: Data) throws -> (counter: UInt64, ciphertext: Data) {
    guard counter < UInt64.max else { throw StreamSealError.closed }
    counter += 1
    let box = try AES.GCM.seal(
      plain, using: key, nonce: FrameCipher.nonce(counter),
      authenticating: FrameCipher.aad(attachID, direction, counter))
    return (counter, box.ciphertext + box.tag)
  }
}

/// Opens incoming frames in order. Upload counters may skip discarded chunks; terminal counters
/// must be contiguous. A bad or out-of-order frame closes it for good.
public struct FrameOpener: Sendable {
  let key: SymmetricKey
  let direction: FrameDirection
  let attachID: String
  public private(set) var counter: UInt64 = 0
  public private(set) var isClosed = false

  public init(attachKey: SymmetricKey, direction: FrameDirection, attachID: String) throws {
    guard !attachID.isEmpty else { throw StreamSealError.invalidContext }
    key = FrameCipher.key(attachKey, direction)
    self.direction = direction
    self.attachID = attachID
  }

  /// For vector tests: start as if `counter` frames had been opened.
  init(attachKey: SymmetricKey, direction: FrameDirection, attachID: String, after counter: UInt64) throws {
    try self.init(attachKey: attachKey, direction: direction, attachID: attachID)
    self.counter = counter
  }

  public mutating func open(counter c: UInt64, ciphertext: Data) throws -> Data {
    guard !isClosed, counter < UInt64.max, c > counter,
      direction == .viewerUploadToDaemon || c == counter + 1, ciphertext.count >= 16 else {
      isClosed = true
      throw StreamSealError.closed
    }
    do {
      let box = try AES.GCM.SealedBox(
        nonce: FrameCipher.nonce(c), ciphertext: ciphertext.dropLast(16), tag: ciphertext.suffix(16))
      let plain = try AES.GCM.open(box, using: key, authenticating: FrameCipher.aad(attachID, direction, c))
      counter = c
      return plain
    } catch {
      isClosed = true
      throw error
    }
  }
}

/// Short codes a person compares to trust a viewer device or a daemon.
public enum Fingerprint {
  public static func viewer(deviceID: String, publicKey: Data) -> String {
    make("bossanova viewer device v1\u{0}", Data(deviceID.utf8), publicKey)
  }

  public static func daemon(identity: Data) -> String {
    make("bossanova daemon identity v1\u{0}", identity, Data())
  }

  static func make(_ domain: String, _ first: Data, _ second: Data) -> String {
    var h = SHA256()
    h.update(data: Data(domain.utf8))
    h.update(data: first)
    h.update(data: second)
    let encoded = base32(Data(h.finalize()).prefix(10))
    let c = Array(encoded)
    return [0, 4, 8, 12].map { String(c[$0..<$0 + 4]) }.joined(separator: "-")
  }

  /// RFC 4648 base32, no padding.
  static func base32(_ data: Data) -> String {
    let alphabet = Array("ABCDEFGHIJKLMNOPQRSTUVWXYZ234567")
    var out = ""
    var buffer = 0
    var bits = 0
    for byte in data {
      buffer = (buffer << 8) | Int(byte)
      bits += 8
      while bits >= 5 {
        out.append(alphabet[(buffer >> (bits - 5)) & 31])
        bits -= 5
      }
    }
    if bits > 0 { out.append(alphabet[(buffer << (5 - bits)) & 31]) }
    return out
  }
}
