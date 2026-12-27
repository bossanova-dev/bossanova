import BossCore
import BossCrypto
import BossProto
import Connect
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import Testing

@testable import BossClient

/// The hosted review page on an enrolled device: its address reaches the phone without its key,
/// which the session's machine hands over sealed.
@Suite struct ProofPageKeyTests {
  struct Custody: SealedAttachCustody {
    let keys: DeviceKeys
    let daemon: Curve25519.Signing.PublicKey
    var viewerDeviceID: String { keys.deviceID }
    func viewerKey() throws -> Curve25519.KeyAgreement.PrivateKey { keys.sealingPrivateKey }
    func daemonIdentity(daemonID: String) async throws -> Curve25519.Signing.PublicKey { daemon }
  }

  static let session = {
    var s = Session(id: "s1", title: "Fix", daemonID: "d1", prNumber: 12)
    s.repoOriginURL = "git@github.com:acme/web.git"
    s.prProofURL = "https://app.example/review/acme/web/12"
    s.prProofHeadSHA = "abc123"
    return s
  }()

  func backend(_ answer: @escaping @Sendable (Bossanova_V1_GetProofPageKeyRequest, DeviceKeys, Curve25519.Signing.PrivateKey) throws -> HTTPResponse)
    throws -> CloudBackend
  {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let daemon = Curve25519.Signing.PrivateKey()
    var link = Bossanova_V1_MintProofViewLinkResponse()
    link.viewURL = "https://acme.pages.example/v1.1.sig/token/"
    let minted = try link.serializedData()
    let recorder = RecordingHTTPClient { request in
      guard request.url.lastPathComponent == "GetProofPageKey", let body = request.message ?? nil,
        let asked = try? Bossanova_V1_GetProofPageKeyRequest(serializedBytes: body)
      else { return RecordingHTTPClient.ok(minted) }
      return (try? answer(asked, keys, daemon)) ?? RecordingHTTPClient.ok()
    }
    let env = CloudEnvironment.production
    let payload = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString()
    return CloudBackend(
      environment: env,
      auth: CloudAuth(store: MemoryTokenStore(CloudTokens(accessToken: "h.\(payload).s", refreshToken: "r", email: "", environment: env))),
      contentGate: .enrolled(DeviceEnrolment(deviceID: keys.deviceID, registryID: "reg-1"), keys: keys),
      sealedAttachCustody: Custody(keys: keys, daemon: daemon.publicKey),
      httpClient: recorder)
  }

  @Test func thePageOpensWithTheKeyItsMachineSealedToThisDevice() async throws {
    let backend = try backend { asked, keys, daemon in
      let statement = try Bossanova_V1_ViewerCommandStatement(serializedBytes: asked.viewerSignature.statement)
      let signer = try Curve25519.Signing.PublicKey(rawRepresentation: keys.signingPublicKey)
      #expect(signer.isValidSignature(asked.viewerSignature.signature, for: ViewerCommand.signingInput(asked.viewerSignature.statement)))
      #expect(statement.daemonID == "d1")
      #expect(statement.command.getProofPageKey.sessionID == "s1")
      #expect(statement.command.getProofPageKey.headSha == "abc123")
      let sealed = try ProofPageKey.seal(
        key: Data(repeating: 5, count: 32), viewer: keys.sealingPrivateKey.publicKey, identity: daemon,
        context: ProofPageKeyContext(
          daemonID: "d1", viewerDeviceID: keys.deviceID, sessionID: "s1", prNumber: 12, headSHA: "abc123", requestNonce: statement.nonce))
      var answer = Bossanova_V1_GetProofPageKeyResponse()
      answer.box = sealed.box
      answer.signature = sealed.signature
      return RecordingHTTPClient.ok(try answer.serializedData())
    }
    #expect(
      try await backend.proofViewURL(Self.session)?.absoluteString
        == "https://acme.pages.example/v1.1.sig/token/#k=BQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQU")
  }

  @Test func aMachineThatRefusesTheDeviceLeavesThePageKeyless() async throws {
    let backend = try backend { _, _, _ in
      let error = ConnectError(code: .failedPrecondition, message: "not approved")
      return HTTPResponse(code: error.code, headers: [:], message: nil, trailers: [:], error: error, tracingInfo: nil)
    }
    await #expect(throws: ProofKeyMissing()) { _ = try await backend.proofViewURL(Self.session) }
  }
}
