#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation

public enum ContentSealError: Error, Equatable, Sendable {
  case invalidKeyRef
  case invalidInput
  case recipientOrSignerMismatch
  case malformedWrappedKey
  case invalidSignature
  case invalidUnwrappedKey
  case truncatedCiphertext
}

/// Identifies whether a content key belongs to a user or an organization.
public enum ContentKeyScopeKind: UInt8, Equatable, Hashable, Sendable, Codable {
  case unspecified = 0
  case user = 1
  case organization = 2
}

/// Names one version of a user or organization content key.
public struct KeyRef: Equatable, Hashable, Sendable, Codable {
  public var scopeKind: ContentKeyScopeKind
  public var scopeID: String
  public var version: UInt32

  public init(scopeKind: ContentKeyScopeKind, scopeID: String, version: UInt32) {
    self.scopeKind = scopeKind
    self.scopeID = scopeID
    self.version = version
  }

  /// Reports whether this reference has a supported scope kind, non-empty scope ID, and version >= 1.
  public var isValid: Bool {
    (scopeKind == .user || scopeKind == .organization) && !scopeID.isEmpty && version >= 1
  }

  /// Canonically serializes the key reference as:
  /// `scopeKind (1 byte) || uint32_be(len(scopeID)) || scopeID || uint32_be(version)`.
  public func encode() throws -> Data {
    let scopeIDBytes = Data(scopeID.utf8)
    guard isValid, fitsUInt32(scopeIDBytes.count) else {
      throw ContentSealError.invalidKeyRef
    }
    var out = Data()
    out.reserveCapacity(1 + 4 + scopeIDBytes.count + 4)
    out.append(scopeKind.rawValue)
    out.appendField(scopeIDBytes)
    var v = version.bigEndian
    Swift.withUnsafeBytes(of: &v) { out.append(contentsOf: $0) }
    return out
  }
}

/// Carries an HPKE-wrapped content key and the wrapping device's Ed25519 signature.
public struct ContentKeyWrap: Equatable, Sendable {
  public var ref: KeyRef
  public var recipientDeviceID: String
  public var signerDeviceID: String
  /// `32-byte HPKE enc || HPKE ciphertext`.
  public var box: Data
  /// 64-byte Ed25519 signature over the wrap statement.
  public var signature: Data

  private static let hpkeEncSize = 32
  private static let gcmTagSize = 16
  private static let ed25519SignatureSize = 64

  private static let domainWrapInfo = "bossanova content key v1\u{0}"
  private static let domainWrapStatement = "bossanova content key wrap v1\u{0}"

  public init(
    ref: KeyRef,
    recipientDeviceID: String,
    signerDeviceID: String,
    box: Data,
    signature: Data
  ) {
    self.ref = ref
    self.recipientDeviceID = recipientDeviceID
    self.signerDeviceID = signerDeviceID
    self.box = box
    self.signature = signature
  }

  /// Builds the canonical HPKE info bytes for wrapping `ref` to `recipientDeviceID`.
  public static func info(ref: KeyRef, recipientDeviceID: String) throws -> Data {
    let recipientBytes = Data(recipientDeviceID.utf8)
    guard !recipientBytes.isEmpty, fitsUInt32(recipientBytes.count) else {
      throw ContentSealError.invalidInput
    }
    let refBytes = try ref.encode()
    return buildInfo(refBytes: refBytes, recipientBytes: recipientBytes)
  }

  /// Builds the canonical Ed25519 signing statement for a wrap.
  public static func statement(
    ref: KeyRef,
    recipientDeviceID: String,
    signerDeviceID: String,
    box: Data
  ) throws -> Data {
    let recipientBytes = Data(recipientDeviceID.utf8)
    let signerBytes = Data(signerDeviceID.utf8)
    guard
      !recipientBytes.isEmpty,
      !signerBytes.isEmpty,
      fitsUInt32(recipientBytes.count),
      fitsUInt32(signerBytes.count),
      fitsUInt32(box.count)
    else {
      throw ContentSealError.invalidInput
    }
    let refBytes = try ref.encode()
    return buildStatement(
      refBytes: refBytes,
      recipientBytes: recipientBytes,
      signerBytes: signerBytes,
      box: box
    )
  }

  /// Encrypts a 32-byte content key to `recipientPublicKey` with HPKE base mode
  /// (DHKEM-X25519, HKDF-SHA256, AES-256-GCM, empty AAD) and signs the wrap statement.
  public static func wrap(
    key: Data,
    ref: KeyRef,
    recipientDeviceID: String,
    recipientPublicKey: Curve25519.KeyAgreement.PublicKey,
    signerDeviceID: String,
    signerPrivateKey: Curve25519.Signing.PrivateKey
  ) throws -> ContentKeyWrap {
    let recipientBytes = Data(recipientDeviceID.utf8)
    let signerBytes = Data(signerDeviceID.utf8)
    guard
      key.count == ContentSeal.keySize,
      !recipientBytes.isEmpty,
      !signerBytes.isEmpty,
      fitsUInt32(recipientBytes.count),
      fitsUInt32(signerBytes.count)
    else {
      throw ContentSealError.invalidInput
    }
    let refBytes = try ref.encode()
    let info = buildInfo(refBytes: refBytes, recipientBytes: recipientBytes)
    var sender = try HPKE.Sender(
      recipientKey: recipientPublicKey,
      ciphersuite: AttachKey.suite,
      info: info
    )
    let ciphertext = try sender.seal(key)
    let box = sender.encapsulatedKey + ciphertext
    guard fitsUInt32(box.count) else {
      throw ContentSealError.invalidInput
    }
    let statement = buildStatement(
      refBytes: refBytes,
      recipientBytes: recipientBytes,
      signerBytes: signerBytes,
      box: box
    )
    let signature = try signerPrivateKey.signature(for: statement)
    return ContentKeyWrap(
      ref: ref,
      recipientDeviceID: recipientDeviceID,
      signerDeviceID: signerDeviceID,
      box: box,
      signature: signature
    )
  }

  /// Authorizes the signer and verifies the Ed25519 wrap statement before opening
  /// the HPKE box for `recipientDeviceID`. Returns the 32-byte content key.
  public func unwrap(
    recipientDeviceID: String,
    recipientPrivateKey: Curve25519.KeyAgreement.PrivateKey,
    authorize: (String, KeyRef) throws -> Curve25519.Signing.PublicKey
  ) throws -> Data {
    guard
      !recipientDeviceID.isEmpty,
      self.recipientDeviceID == recipientDeviceID,
      !signerDeviceID.isEmpty
    else {
      throw ContentSealError.recipientOrSignerMismatch
    }
    guard
      box.count >= Self.hpkeEncSize + Self.gcmTagSize,
      signature.count == Self.ed25519SignatureSize
    else {
      throw ContentSealError.malformedWrappedKey
    }
    let recipientBytes = Data(self.recipientDeviceID.utf8)
    let signerBytes = Data(signerDeviceID.utf8)
    guard
      fitsUInt32(recipientBytes.count),
      fitsUInt32(signerBytes.count),
      fitsUInt32(box.count)
    else {
      throw ContentSealError.malformedWrappedKey
    }
    let refBytes = try ref.encode()
    let signerPublicKey = try authorize(signerDeviceID, ref)
    let statement = Self.buildStatement(
      refBytes: refBytes,
      recipientBytes: recipientBytes,
      signerBytes: signerBytes,
      box: box
    )
    guard signerPublicKey.isValidSignature(signature, for: statement) else {
      throw ContentSealError.invalidSignature
    }
    let enc = Data(box.prefix(Self.hpkeEncSize))
    let ciphertext = Data(box.dropFirst(Self.hpkeEncSize))
    let info = Self.buildInfo(refBytes: refBytes, recipientBytes: recipientBytes)
    var recipient = try HPKE.Recipient(
      privateKey: recipientPrivateKey,
      ciphersuite: AttachKey.suite,
      info: info,
      encapsulatedKey: enc
    )
    let key = try recipient.open(ciphertext)
    guard key.count == ContentSeal.keySize else {
      throw ContentSealError.invalidUnwrappedKey
    }
    return key
  }

  private static func buildInfo(refBytes: Data, recipientBytes: Data) -> Data {
    var data = Data(domainWrapInfo.utf8)
    data.appendField(refBytes)
    data.appendField(recipientBytes)
    return data
  }

  private static func buildStatement(
    refBytes: Data,
    recipientBytes: Data,
    signerBytes: Data,
    box: Data
  ) -> Data {
    var data = Data(domainWrapStatement.utf8)
    data.appendField(refBytes)
    data.appendField(recipientBytes)
    data.appendField(signerBytes)
    data.appendField(box)
    return data
  }
}

/// Carries an encrypted message body alongside its key reference and per-message salt.
public struct SealedContent: Equatable, Sendable {
  public var ref: KeyRef
  public var salt: Data
  public var ciphertext: Data

  public init(ref: KeyRef, salt: Data, ciphertext: Data) {
    self.ref = ref
    self.salt = salt
    self.ciphertext = ciphertext
  }
}

/// Per-message authenticated body sealing, opening, AAD construction, and purpose-bound keyed hashes.
public enum ContentSeal {
  public static let keySize = 32
  public static let saltSize = 32
  public static let nonceSize = 12

  private static let gcmTagSize = 16

  private static let domainAAD = "bossanova content aad v1\u{0}"
  private static let domainBody = "bossanova content body v1\u{0}"
  private static let domainKeyedHash = "bossanova keyed hash v1\u{0}"
  private static let domainDeterministicSalt = "bossanova deterministic salt v1\u{0}"

  /// Generates a fresh random 32-byte content key.
  public static func newKey() -> Data {
    randomBytes32()
  }

  /// Builds the canonical additional authenticated data binding a protobuf message full name,
  /// key reference, and identity header bytes.
  public static func aad(messageFullName: String, header: Data, ref: KeyRef) throws -> Data {
    let nameBytes = Data(messageFullName.utf8)
    guard !nameBytes.isEmpty, fitsUInt32(nameBytes.count), fitsUInt32(header.count) else {
      throw ContentSealError.invalidInput
    }
    let refBytes = try ref.encode()
    var data = Data(domainAAD.utf8)
    data.appendField(nameBytes)
    data.appendField(refBytes)
    data.appendField(header)
    return data
  }

  /// Encrypts `plaintext` under a one-time AES-256-GCM key derived via HKDF-SHA256 from `key`
  /// and an explicit 32-byte `salt`, authenticating `ref` and `header`.
  public static func seal(
    key: Data,
    ref: KeyRef,
    header: Data,
    plaintext: Data,
    salt: Data
  ) throws -> SealedContent {
    guard key.count == keySize, salt.count == saltSize, fitsUInt32(header.count) else {
      throw ContentSealError.invalidInput
    }
    let refBytes = try ref.encode()
    let derived = bodyKey(key: key, salt: salt)
    let nonce = try AES.GCM.Nonce(data: Data(count: nonceSize))
    let box = try AES.GCM.seal(
      plaintext,
      using: derived,
      nonce: nonce,
      authenticating: bodyAAD(refBytes: refBytes, header: header)
    )
    return SealedContent(ref: ref, salt: Data(salt), ciphertext: box.ciphertext + box.tag)
  }

  /// Encrypts `plaintext` under a one-time AES-256-GCM key derived via HKDF-SHA256 from `key`
  /// and a fresh 32-byte random salt, authenticating `ref` and `header`.
  ///
  /// AES-256-GCM with a zero 12-byte nonce is safe only because every derived key is one-time
  /// (fresh 32-byte salt per call).
  public static func seal(
    key: Data,
    ref: KeyRef,
    header: Data,
    plaintext: Data
  ) throws -> SealedContent {
    try seal(key: key, ref: ref, header: header, plaintext: plaintext, salt: randomBytes32())
  }

  /// Encrypts `plaintext` with a 32-byte synthetic salt derived via HMAC-SHA256 under an
  /// HKDF-SHA256 subkey of `key` over `ref`, `header`, `plaintext` and `idempotencyKey`.
  public static func sealDeterministic(
    key: Data,
    ref: KeyRef,
    header: Data,
    plaintext: Data,
    idempotencyKey: String
  ) throws -> SealedContent {
    let idemBytes = Data(idempotencyKey.utf8)
    guard
      key.count == keySize,
      fitsUInt32(header.count),
      fitsUInt32(plaintext.count),
      !idemBytes.isEmpty,
      fitsUInt32(idemBytes.count)
    else {
      throw ContentSealError.invalidInput
    }
    let refBytes = try ref.encode()
    let subkey = HKDF<SHA256>.deriveKey(
      inputKeyMaterial: SymmetricKey(data: key),
      salt: Data(),
      info: Data(domainDeterministicSalt.utf8),
      outputByteCount: keySize
    )
    var macInput = Data(domainDeterministicSalt.utf8)
    macInput.appendField(refBytes)
    macInput.appendField(header)
    macInput.appendField(plaintext)
    macInput.appendField(idemBytes)
    let salt = Data(HMAC<SHA256>.authenticationCode(for: macInput, using: subkey))
    return try seal(key: key, ref: ref, header: header, plaintext: plaintext, salt: salt)
  }

  /// Authenticates `sealed.ref`, `header`, and `sealed.ciphertext` under `key` and returns
  /// the decrypted plaintext.
  public static func open(key: Data, sealed: SealedContent, header: Data) throws -> Data {
    guard key.count == keySize, sealed.salt.count == saltSize, fitsUInt32(header.count) else {
      throw ContentSealError.invalidInput
    }
    let refBytes = try sealed.ref.encode()
    guard sealed.ciphertext.count >= gcmTagSize else {
      throw ContentSealError.truncatedCiphertext
    }
    let derived = bodyKey(key: key, salt: sealed.salt)
    let nonce = try AES.GCM.Nonce(data: Data(count: nonceSize))
    let box = try AES.GCM.SealedBox(
      nonce: nonce,
      ciphertext: Data(sealed.ciphertext.dropLast(gcmTagSize)),
      tag: Data(sealed.ciphertext.suffix(gcmTagSize))
    )
    return try AES.GCM.open(
      box,
      using: derived,
      authenticating: bodyAAD(refBytes: refBytes, header: header)
    )
  }

  /// Computes a lowercase hex HMAC-SHA256 digest of `value` under an HKDF-SHA256 subkey derived
  /// from `key` (empty salt) and bound to `purpose`.
  public static func keyedHash(key: Data, purpose: String, value: String) throws -> String {
    let purposeBytes = Data(purpose.utf8)
    guard key.count == keySize, !purposeBytes.isEmpty, fitsUInt32(purposeBytes.count) else {
      throw ContentSealError.invalidInput
    }
    let subkey = keyedHashSubkey(key: key, purpose: purpose)
    let digest = HMAC<SHA256>.authenticationCode(for: Data(value.utf8), using: subkey)
    return lowercaseHex(digest)
  }

  static func bodyAAD(refBytes: Data, header: Data) -> Data {
    var data = Data(domainBody.utf8)
    data.appendField(refBytes)
    data.appendField(header)
    return data
  }

  static func bodyKey(key: Data, salt: Data) -> SymmetricKey {
    HKDF<SHA256>.deriveKey(
      inputKeyMaterial: SymmetricKey(data: key),
      salt: salt,
      info: Data(domainBody.utf8),
      outputByteCount: keySize
    )
  }

  static func keyedHashSubkey(key: Data, purpose: String) -> SymmetricKey {
    var info = Data(domainKeyedHash.utf8)
    info.appendField(Data(purpose.utf8))
    return HKDF<SHA256>.deriveKey(
      inputKeyMaterial: SymmetricKey(data: key),
      salt: Data(),
      info: info,
      outputByteCount: keySize
    )
  }

  private static func randomBytes32() -> Data {
    SymmetricKey(size: .bits256).withUnsafeBytes { Data($0) }
  }

  private static func lowercaseHex<S: Sequence>(_ bytes: S) -> String where S.Element == UInt8 {
    let alphabet: [UInt8] = Array("0123456789abcdef".utf8)
    var out: [UInt8] = []
    out.reserveCapacity(64)
    for byte in bytes {
      out.append(alphabet[Int(byte >> 4)])
      out.append(alphabet[Int(byte & 0x0F)])
    }
    return String(decoding: out, as: UTF8.self)
  }
}

private func fitsUInt32(_ count: Int) -> Bool {
  count >= 0 && UInt64(count) <= UInt64(UInt32.max)
}
