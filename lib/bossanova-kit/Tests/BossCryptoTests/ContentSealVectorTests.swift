#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Testing

@testable import BossCrypto

@Suite struct ContentSealVectorTests {
  struct Vectors: Decodable {
    struct KeyRefVector: Decodable {
      var name: String
      var ref: KeyRef
      var encoded: String
    }

    struct WrapVector: Decodable {
      var name: String
      var ref: KeyRef
      var recipientDeviceID: String
      var recipientPrivateKey: String
      var recipientPublicKey: String
      var signerDeviceID: String
      var signerSeed: String
      var signerPublicKey: String
      var contentKey: String
      var info: String
      var statement: String
      var enc: String
      var ciphertext: String
      var box: String
      var signature: String
    }

    struct WrapNegativeVector: Decodable {
      var name: String
      var wrapIndex: Int
      var authorizeAllowed: Bool
      var recipientDeviceID: String
      var ref: KeyRef
      var reason: String
    }

    struct SealVector: Decodable {
      var name: String
      var key: String
      var ref: KeyRef
      var messageFullName: String
      var headerBytes: String
      var aad: String
      var bodyAad: String
      var salt: String
      var derivedKey: String
      var nonce: String
      var plaintext: String
      var ciphertext: String
    }

    struct SealNegativeVector: Decodable {
      var name: String
      var sealIndex: Int
      var ref: KeyRef
      var header: String
      var salt: String
      var ciphertext: String
      var reason: String
    }

    struct KeyedHashVector: Decodable {
      var name: String
      var key: String
      var purpose: String
      var value: String
      var subkey: String
      var hash: String
    }

    var version: Int
    var keyRefs: [KeyRefVector]
    var wraps: [WrapVector]
    var wrapNegatives: [WrapNegativeVector]
    var seals: [SealVector]
    var sealNegatives: [SealNegativeVector]
    var keyedHashes: [KeyedHashVector]
  }

  private struct UnauthorizedSignerError: Error {}

  static func hex(_ s: String) -> Data {
    var d = Data()
    d.reserveCapacity(s.count / 2)
    var i = s.startIndex
    while i < s.endIndex {
      let j = s.index(i, offsetBy: 2)
      d.append(UInt8(s[i..<j], radix: 16)!)
      i = j
    }
    return d
  }

  static func loadVectors() throws -> Vectors {
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("lib/bossalib/contract/cloud/contentkey/testdata/vectors.json")
    return try JSONDecoder().decode(Vectors.self, from: Data(contentsOf: url))
  }

  @Test func vectorCountsMatchContract() throws {
    let v = try Self.loadVectors()
    #expect(v.version == 1)
    #expect(v.keyRefs.count == 2)
    #expect(v.wraps.count == 2)
    #expect(v.wrapNegatives.count == 3)
    #expect(v.seals.count == 2)
    #expect(v.sealNegatives.count == 3)
    #expect(v.keyedHashes.count == 3)
  }

  @Test func keyRefsMatchVectorsAndRejectInvalid() throws {
    let v = try Self.loadVectors()
    for kv in v.keyRefs {
      #expect(kv.ref.isValid, "keyRef \(kv.name)")
      #expect(try kv.ref.encode() == Self.hex(kv.encoded), "keyRef \(kv.name)")
    }

    let invalid: [KeyRef] = [
      KeyRef(scopeKind: .unspecified, scopeID: "usr_1", version: 1),
      KeyRef(scopeKind: .user, scopeID: "", version: 1),
      KeyRef(scopeKind: .organization, scopeID: "org_1", version: 0),
    ]
    for ref in invalid {
      #expect(!ref.isValid)
      #expect(throws: (any Error).self) {
        _ = try ref.encode()
      }
    }
  }

  @Test func wrapsMatchVectorsAndRoundTrip() throws {
    let v = try Self.loadVectors()
    let h = Self.hex

    for wv in v.wraps {
      let recipientPriv = try Curve25519.KeyAgreement.PrivateKey(rawRepresentation: h(wv.recipientPrivateKey))
      #expect(recipientPriv.publicKey.rawRepresentation == h(wv.recipientPublicKey), "wrap \(wv.name) recipient pub")

      let signerPriv = try Curve25519.Signing.PrivateKey(rawRepresentation: h(wv.signerSeed))
      let signerPub = signerPriv.publicKey
      #expect(signerPub.rawRepresentation == h(wv.signerPublicKey), "wrap \(wv.name) signer pub")

      let box = h(wv.box)
      let enc = h(wv.enc)
      let ct = h(wv.ciphertext)
      #expect(enc.count == 32, "wrap \(wv.name) enc len")
      #expect(box == enc + ct, "wrap \(wv.name) box split")

      #expect(
        try ContentKeyWrap.info(ref: wv.ref, recipientDeviceID: wv.recipientDeviceID) == h(wv.info),
        "wrap \(wv.name) info"
      )
      #expect(
        try ContentKeyWrap.statement(
          ref: wv.ref,
          recipientDeviceID: wv.recipientDeviceID,
          signerDeviceID: wv.signerDeviceID,
          box: box
        ) == h(wv.statement),
        "wrap \(wv.name) statement"
      )

      let wrapped = ContentKeyWrap(
        ref: wv.ref,
        recipientDeviceID: wv.recipientDeviceID,
        signerDeviceID: wv.signerDeviceID,
        box: box,
        signature: h(wv.signature)
      )
      let unwrapped = try wrapped.unwrap(
        recipientDeviceID: wv.recipientDeviceID,
        recipientPrivateKey: recipientPriv
      ) { signerID, ref in
        #expect(signerID == wv.signerDeviceID)
        #expect(ref == wv.ref)
        return signerPub
      }
      #expect(unwrapped == h(wv.contentKey), "wrap \(wv.name) unwrap")

      let fresh = try ContentKeyWrap.wrap(
        key: h(wv.contentKey),
        ref: wv.ref,
        recipientDeviceID: wv.recipientDeviceID,
        recipientPublicKey: recipientPriv.publicKey,
        signerDeviceID: wv.signerDeviceID,
        signerPrivateKey: signerPriv
      )
      let freshUnwrapped = try fresh.unwrap(
        recipientDeviceID: wv.recipientDeviceID,
        recipientPrivateKey: recipientPriv
      ) { signerID, ref in
        #expect(signerID == wv.signerDeviceID)
        #expect(ref == wv.ref)
        return signerPub
      }
      #expect(freshUnwrapped == h(wv.contentKey), "wrap \(wv.name) round-trip")
    }
  }

  @Test func wrapNegativesAllThrow() throws {
    let v = try Self.loadVectors()
    let h = Self.hex

    for neg in v.wrapNegatives {
      let base = v.wraps[neg.wrapIndex]
      let recipientPriv = try Curve25519.KeyAgreement.PrivateKey(rawRepresentation: h(base.recipientPrivateKey))
      let signerPub = try Curve25519.Signing.PublicKey(rawRepresentation: h(base.signerPublicKey))
      let wrapped = ContentKeyWrap(
        ref: neg.ref,
        recipientDeviceID: base.recipientDeviceID,
        signerDeviceID: base.signerDeviceID,
        box: h(base.box),
        signature: h(base.signature)
      )
      #expect(throws: (any Error).self, "wrapNegative \(neg.name): \(neg.reason)") {
        _ = try wrapped.unwrap(
          recipientDeviceID: neg.recipientDeviceID,
          recipientPrivateKey: recipientPriv
        ) { _, _ in
          if !neg.authorizeAllowed {
            throw UnauthorizedSignerError()
          }
          return signerPub
        }
      }
    }

    let base = v.wraps[0]
    let recipientPriv = try Curve25519.KeyAgreement.PrivateKey(rawRepresentation: h(base.recipientPrivateKey))
    let signerPriv = try Curve25519.Signing.PrivateKey(rawRepresentation: h(base.signerSeed))
    let signerPub = signerPriv.publicKey
    let validWrap = ContentKeyWrap(
      ref: base.ref,
      recipientDeviceID: base.recipientDeviceID,
      signerDeviceID: base.signerDeviceID,
      box: h(base.box),
      signature: h(base.signature)
    )

    var badSig = validWrap
    badSig.signature[0] ^= 0x01
    #expect(throws: (any Error).self) {
      _ = try badSig.unwrap(recipientDeviceID: base.recipientDeviceID, recipientPrivateKey: recipientPriv) { _, _ in
        signerPub
      }
    }

    var badBox = validWrap
    badBox.box[badBox.box.count - 1] ^= 0x80
    #expect(throws: ContentSealError.invalidSignature) {
      _ = try badBox.unwrap(recipientDeviceID: base.recipientDeviceID, recipientPrivateKey: recipientPriv) { _, _ in
        signerPub
      }
    }

    var shortBox = validWrap
    shortBox.box = Data(validWrap.box.prefix(47))
    #expect(throws: (any Error).self) {
      _ = try shortBox.unwrap(recipientDeviceID: base.recipientDeviceID, recipientPrivateKey: recipientPriv) { _, _ in
        signerPub
      }
    }

    var shortSig = validWrap
    shortSig.signature = Data(validWrap.signature.prefix(63))
    #expect(throws: (any Error).self) {
      _ = try shortSig.unwrap(recipientDeviceID: base.recipientDeviceID, recipientPrivateKey: recipientPriv) { _, _ in
        signerPub
      }
    }

    #expect(throws: (any Error).self) {
      _ = try ContentKeyWrap.wrap(
        key: Data(repeating: 0x11, count: 16),
        ref: base.ref,
        recipientDeviceID: base.recipientDeviceID,
        recipientPublicKey: recipientPriv.publicKey,
        signerDeviceID: base.signerDeviceID,
        signerPrivateKey: signerPriv
      )
    }
    #expect(throws: (any Error).self) {
      _ = try ContentKeyWrap.wrap(
        key: h(base.contentKey),
        ref: base.ref,
        recipientDeviceID: "",
        recipientPublicKey: recipientPriv.publicKey,
        signerDeviceID: base.signerDeviceID,
        signerPrivateKey: signerPriv
      )
    }
    #expect(throws: (any Error).self) {
      _ = try ContentKeyWrap.wrap(
        key: h(base.contentKey),
        ref: base.ref,
        recipientDeviceID: base.recipientDeviceID,
        recipientPublicKey: recipientPriv.publicKey,
        signerDeviceID: "",
        signerPrivateKey: signerPriv
      )
    }
  }

  @Test func sealsMatchVectorsAndRoundTrip() throws {
    let v = try Self.loadVectors()
    let h = Self.hex

    for sv in v.seals {
      let key = h(sv.key)
      let headerBytes = h(sv.headerBytes)
      let aad = try ContentSeal.aad(messageFullName: sv.messageFullName, header: headerBytes, ref: sv.ref)
      #expect(aad == h(sv.aad), "seal \(sv.name) aad")

      let refBytes = try sv.ref.encode()
      #expect(ContentSeal.bodyAAD(refBytes: refBytes, header: aad) == h(sv.bodyAad), "seal \(sv.name) bodyAad")

      let salt = h(sv.salt)
      let derived = ContentSeal.bodyKey(key: key, salt: salt).withUnsafeBytes { Data($0) }
      #expect(derived == h(sv.derivedKey), "seal \(sv.name) derivedKey")

      let plaintext = h(sv.plaintext)
      let sealed = try ContentSeal.seal(key: key, ref: sv.ref, header: aad, plaintext: plaintext, salt: salt)
      #expect(sealed.ref == sv.ref)
      #expect(sealed.salt == salt)
      #expect(sealed.ciphertext == h(sv.ciphertext), "seal \(sv.name) ciphertext")

      let opened = try ContentSeal.open(key: key, sealed: sealed, header: aad)
      #expect(opened == plaintext, "seal \(sv.name) open")

      let random1 = try ContentSeal.seal(key: key, ref: sv.ref, header: aad, plaintext: plaintext)
      let random2 = try ContentSeal.seal(key: key, ref: sv.ref, header: aad, plaintext: plaintext)
      #expect(random1.salt.count == ContentSeal.saltSize)
      #expect(random1.salt != random2.salt)
      #expect(try ContentSeal.open(key: key, sealed: random1, header: aad) == plaintext)
      #expect(try ContentSeal.open(key: key, sealed: random2, header: aad) == plaintext)
    }
  }

  @Test func sealNegativesAllThrow() throws {
    let v = try Self.loadVectors()
    let h = Self.hex

    for neg in v.sealNegatives {
      let base = v.seals[neg.sealIndex]
      let key = h(base.key)
      let sealed = SealedContent(ref: neg.ref, salt: h(neg.salt), ciphertext: h(neg.ciphertext))
      #expect(throws: (any Error).self, "sealNegative \(neg.name): \(neg.reason)") {
        _ = try ContentSeal.open(key: key, sealed: sealed, header: h(neg.header))
      }
    }

    let base = v.seals[0]
    let key = h(base.key)
    let aad = h(base.aad)
    let valid = SealedContent(ref: base.ref, salt: h(base.salt), ciphertext: h(base.ciphertext))

    #expect(throws: (any Error).self) {
      _ = try ContentSeal.open(key: Data(key.prefix(16)), sealed: valid, header: aad)
    }
    var shortSalt = valid
    shortSalt.salt = Data(valid.salt.prefix(31))
    #expect(throws: (any Error).self) {
      _ = try ContentSeal.open(key: key, sealed: shortSalt, header: aad)
    }
    var wrongKey = key
    wrongKey[0] ^= 0x01
    #expect(throws: (any Error).self) {
      _ = try ContentSeal.open(key: wrongKey, sealed: valid, header: aad)
    }
    #expect(throws: (any Error).self) {
      _ = try ContentSeal.aad(messageFullName: "", header: Data("h".utf8), ref: base.ref)
    }
  }

  @Test func keyedHashesMatchVectors() throws {
    let v = try Self.loadVectors()
    let h = Self.hex

    for kh in v.keyedHashes {
      let key = h(kh.key)
      let subkey = ContentSeal.keyedHashSubkey(key: key, purpose: kh.purpose).withUnsafeBytes { Data($0) }
      #expect(subkey == h(kh.subkey), "keyedHash \(kh.name) subkey")

      let digest = try ContentSeal.keyedHash(key: key, purpose: kh.purpose, value: kh.value)
      #expect(digest == kh.hash, "keyedHash \(kh.name) hash")
    }

    let validKey = Data(repeating: 0x91, count: ContentSeal.keySize)
    #expect(throws: (any Error).self) {
      _ = try ContentSeal.keyedHash(key: Data(validKey.prefix(16)), purpose: "issue-lease v1", value: "BOS-2868")
    }
    #expect(throws: (any Error).self) {
      _ = try ContentSeal.keyedHash(key: validKey, purpose: "", value: "BOS-2868")
    }
  }

  @Test func deterministicSealProperties() throws {
    let key = Data(repeating: 0x77, count: ContentSeal.keySize)
    let ref = KeyRef(scopeKind: .organization, scopeID: "org_abc", version: 2)
    let header = Data("header-aad".utf8)
    let plaintext = Data("idempotent note body".utf8)

    let first = try ContentSeal.sealDeterministic(
      key: key, ref: ref, header: header, plaintext: plaintext, idempotencyKey: "idem-1"
    )
    let second = try ContentSeal.sealDeterministic(
      key: key, ref: ref, header: header, plaintext: plaintext, idempotencyKey: "idem-1"
    )
    #expect(first == second)
    #expect(try ContentSeal.open(key: key, sealed: first, header: header) == plaintext)

    let diffIdempotency = try ContentSeal.sealDeterministic(
      key: key, ref: ref, header: header, plaintext: plaintext, idempotencyKey: "idem-2"
    )
    #expect(first.salt != diffIdempotency.salt)
    #expect(first.ciphertext != diffIdempotency.ciphertext)

    let diffPlaintext = try ContentSeal.sealDeterministic(
      key: key, ref: ref, header: header, plaintext: Data("different body".utf8), idempotencyKey: "idem-1"
    )
    #expect(first.salt != diffPlaintext.salt)
    #expect(first.ciphertext != diffPlaintext.ciphertext)

    let diffHeader = try ContentSeal.sealDeterministic(
      key: key, ref: ref, header: Data("other-aad".utf8), plaintext: plaintext, idempotencyKey: "idem-1"
    )
    #expect(first.salt != diffHeader.salt)
    #expect(first.ciphertext != diffHeader.ciphertext)

    let diffRef = try ContentSeal.sealDeterministic(
      key: key,
      ref: KeyRef(scopeKind: .organization, scopeID: "org_abc", version: 3),
      header: header,
      plaintext: plaintext,
      idempotencyKey: "idem-1"
    )
    #expect(first.salt != diffRef.salt)

    #expect(throws: (any Error).self) {
      _ = try ContentSeal.sealDeterministic(
        key: key, ref: ref, header: header, plaintext: plaintext, idempotencyKey: ""
      )
    }
    #expect(throws: (any Error).self) {
      _ = try ContentSeal.sealDeterministic(
        key: Data(key.prefix(16)), ref: ref, header: header, plaintext: plaintext, idempotencyKey: "idem-1"
      )
    }
  }

  @Test func newKeyProducesDistinct32ByteKeys() {
    let k1 = ContentSeal.newKey()
    let k2 = ContentSeal.newKey()
    #expect(k1.count == ContentSeal.keySize)
    #expect(k2.count == ContentSeal.keySize)
    #expect(k1 != k2)
  }
}
