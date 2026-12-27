#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Testing

@testable import BossCrypto

/// bossd's vector (services/bossd/internal/streamseal/testdata/proof_page_key_vectors.json).
@Suite struct ProofPageKeyVectorTests {
  struct Vector: Decodable {
    struct Context: Decodable {
      var daemonId, viewerDeviceId, sessionId, headSha, requestNonce: String
      var prNumber: Int
    }
    var context: Context
    var viewerPrivateKey, daemonIdentityPublicKey, fragment, info, statement, box, signature: String
  }

  @Test func opensTheKeyTheDaemonSealed() throws {
    let h = VectorTests.hex
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("services/bossd/internal/streamseal/testdata/proof_page_key_vectors.json")
    let v = try JSONDecoder().decode(Vector.self, from: Data(contentsOf: url))
    var context = ProofPageKeyContext(
      daemonID: v.context.daemonId, viewerDeviceID: v.context.viewerDeviceId, sessionID: v.context.sessionId,
      prNumber: v.context.prNumber, headSHA: v.context.headSha, requestNonce: h(v.context.requestNonce))
    let viewer = try Curve25519.KeyAgreement.PrivateKey(rawRepresentation: h(v.viewerPrivateKey))
    let daemon = try Curve25519.Signing.PublicKey(rawRepresentation: h(v.daemonIdentityPublicKey))
    #expect(context.info == h(v.info))
    #expect(context.statement(viewerPublicKey: viewer.publicKey.rawRepresentation, box: h(v.box)) == h(v.statement))
    #expect(
      try ProofPageKey.open(box: h(v.box), signature: h(v.signature), viewer: viewer, daemonIdentity: daemon, context: context)
        == v.fragment)
    // An answer to another request is refused.
    context.requestNonce = Data(repeating: 9, count: 16)
    #expect(throws: StreamSealError.badSignature) {
      try ProofPageKey.open(box: h(v.box), signature: h(v.signature), viewer: viewer, daemonIdentity: daemon, context: context)
    }
  }
}
