#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Testing

@testable import BossCrypto

/// bossd's own vectors (services/bossd/internal/streamseal/testdata/vectors.json), read in place
/// so the Go, TypeScript and Swift code all check the same bytes.
@Suite struct VectorTests {
  struct Vectors: Decodable {
    struct Attach: Decodable {
      struct Ctx: Decodable {
        var DaemonID: String
        var ViewerDeviceID: String
        var AttachID: String
        var ChatID: String
      }
      var context: Ctx
      var viewerPrivateKey: String
      var viewerPublicKey: String
      var daemonIdentityPublicKey: String
      var attachKey: String
      var info: String
      var statement: String
      var box: String
      var signature: String
    }
    struct Frame: Decodable {
      var direction: UInt8
      var counter: UInt64
      var plaintext: String
      var key: String
      var nonce: String
      var aad: String
      var ciphertext: String
      var isValid: Bool
    }
    struct Sequence: Decodable {
      var direction: UInt8
      var counters: [UInt64]
      var isValid: [Bool]
    }
    struct Fingerprints: Decodable {
      var viewerDeviceID: String
      var publicKey: String
      var viewer: String
      var daemon: String
    }
    var attach: Attach
    var frames: [Frame]
    var sequences: [Sequence]
    var fingerprints: Fingerprints
  }

  static func hex(_ s: String) -> Data {
    var d = Data()
    var i = s.startIndex
    while i < s.endIndex {
      let j = s.index(i, offsetBy: 2)
      d.append(UInt8(s[i..<j], radix: 16)!)
      i = j
    }
    return d
  }

  func load() throws -> Vectors {
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("services/bossd/internal/streamseal/testdata/vectors.json")
    return try JSONDecoder().decode(Vectors.self, from: Data(contentsOf: url))
  }

  func context(_ v: Vectors) -> AttachContext {
    let c = v.attach.context
    return AttachContext(daemonID: c.DaemonID, viewerDeviceID: c.ViewerDeviceID, attachID: c.AttachID, chatID: c.ChatID)
  }

  @Test func opensTheDaemonsSealedKey() throws {
    let v = try load()
    let ctx = context(v)
    let h = Self.hex
    #expect(ctx.info == h(v.attach.info))
    #expect(ctx.statement(viewerPublicKey: h(v.attach.viewerPublicKey), box: h(v.attach.box)) == h(v.attach.statement))
    let viewer = try Curve25519.KeyAgreement.PrivateKey(rawRepresentation: h(v.attach.viewerPrivateKey))
    #expect(viewer.publicKey.rawRepresentation == h(v.attach.viewerPublicKey))
    let daemon = try Curve25519.Signing.PublicKey(rawRepresentation: h(v.attach.daemonIdentityPublicKey))
    let key = try AttachKey.open(box: h(v.attach.box), signature: h(v.attach.signature), viewer: viewer, daemonIdentity: daemon, context: ctx)
    #expect(key.withUnsafeBytes { Data($0) } == h(v.attach.attachKey))
  }

  @Test func refusesATamperedSignatureOrContext() throws {
    let v = try load()
    let h = Self.hex
    let viewer = try Curve25519.KeyAgreement.PrivateKey(rawRepresentation: h(v.attach.viewerPrivateKey))
    let daemon = try Curve25519.Signing.PublicKey(rawRepresentation: h(v.attach.daemonIdentityPublicKey))
    var sig = h(v.attach.signature)
    sig[0] ^= 1
    #expect(throws: StreamSealError.badSignature) {
      try AttachKey.open(box: h(v.attach.box), signature: sig, viewer: viewer, daemonIdentity: daemon, context: context(v))
    }
    var other = context(v)
    other.chatID = "another-chat"
    #expect(throws: StreamSealError.badSignature) {
      try AttachKey.open(box: h(v.attach.box), signature: h(v.attach.signature), viewer: viewer, daemonIdentity: daemon, context: other)
    }
  }

  @Test func framesMatchByteForByte() throws {
    let v = try load()
    let h = Self.hex
    let attachKey = SymmetricKey(data: h(v.attach.attachKey))
    let attachID = v.attach.context.AttachID
    for f in v.frames {
      let dir = try #require(FrameDirection(rawValue: f.direction))
      #expect(FrameCipher.key(attachKey, dir).withUnsafeBytes { Data($0) } == h(f.key))
      #expect(try FrameCipher.nonce(f.counter).withUnsafeBytes { Data($0) } == h(f.nonce))
      #expect(FrameCipher.aad(attachID, dir, f.counter) == h(f.aad))
      var opener = try FrameOpener(attachKey: attachKey, direction: dir, attachID: attachID, after: f.counter - 1)
      let plain = try? opener.open(counter: f.counter, ciphertext: h(f.ciphertext))
      #expect((plain != nil) == f.isValid, "direction \(f.direction) counter \(f.counter)")
      if f.isValid { #expect(plain == h(f.plaintext)) }
    }
  }

  @Test func sealingReproducesTheVectorCiphertexts() throws {
    let v = try load()
    let h = Self.hex
    let attachKey = SymmetricKey(data: h(v.attach.attachKey))
    for dir in [FrameDirection.daemonToViewer, .viewerToDaemon, .viewerUploadToDaemon] {
      var sealer = try FrameSealer(attachKey: attachKey, direction: dir, attachID: v.attach.context.AttachID)
      for f in v.frames.filter({ $0.direction == dir.rawValue && $0.isValid }).sorted(by: { $0.counter < $1.counter }) {
        let out = try sealer.seal(h(f.plaintext))
        #expect(out.counter == f.counter)
        #expect(out.ciphertext == h(f.ciphertext))
      }
    }
  }

  @Test func receivePolicyMatchesTheSequences() throws {
    let v = try load()
    let h = Self.hex
    let attachKey = SymmetricKey(data: h(v.attach.attachKey))
    for s in v.sequences {
      let dir = try #require(FrameDirection(rawValue: s.direction))
      var opener = try FrameOpener(attachKey: attachKey, direction: dir, attachID: v.attach.context.AttachID)
      for (counter, valid) in zip(s.counters, s.isValid) {
        let ct = try #require(v.frames.first { $0.isValid && $0.direction == s.direction && $0.counter == counter })
        let ok = (try? opener.open(counter: counter, ciphertext: h(ct.ciphertext))) != nil
        #expect(ok == valid, "sequence \(s.counters) at \(counter)")
      }
    }
  }

  @Test func fingerprintsMatch() throws {
    let v = try load()
    let pub = Self.hex(v.fingerprints.publicKey)
    #expect(Fingerprint.viewer(deviceID: v.fingerprints.viewerDeviceID, publicKey: pub) == v.fingerprints.viewer)
    #expect(Fingerprint.daemon(identity: pub) == v.fingerprints.daemon)
  }

  @Test func sealAndOpenRoundTrip() throws {
    let viewer = Curve25519.KeyAgreement.PrivateKey()
    let identity = Curve25519.Signing.PrivateKey()
    let ctx = AttachContext(daemonID: "d", viewerDeviceID: "v", attachID: "a", chatID: "c")
    let key = SymmetricKey(size: .bits256)
    let sealed = try AttachKey.seal(key: key, viewer: viewer.publicKey, identity: identity, context: ctx)
    let opened = try AttachKey.open(box: sealed.box, signature: sealed.signature, viewer: viewer, daemonIdentity: identity.publicKey, context: ctx)
    #expect(opened == key)
  }
}
