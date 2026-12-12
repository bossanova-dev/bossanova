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
import Synchronization
import Testing

@testable import BossClient

@Suite struct RequestSignerTests {
  @Test func enrolledBackendSignsUnaryRequestsWithVerifiableOriginBoundSignature() async throws {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    let recorder = CapturingHTTPClient()
    let backend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: MemoryTokenStore(Self.validTokens())),
      contentGate: .enrolled(enrolment, keys: keys),
      httpClient: recorder
    )

    _ = try await backend.machines()
    _ = try await backend.session(id: "sess_42")

    let requests = recorder.requests
    #expect(requests.count == 2)

    let expectedOrigin = try DeviceSignature.canonicalOrigin(CloudEnvironment.production.orchestratorURL.absoluteString)
    let publicKey = try Curve25519.Signing.PublicKey(rawRepresentation: keys.signingPublicKey)

    for recorded in requests {
      let parsed = try Self.verifyRequestSignature(
        recorded,
        expectedOrigin: expectedOrigin,
        expectedDeviceID: keys.deviceID,
        publicKey: publicKey
      )

      var wrongOrigin = parsed.statement
      wrongOrigin.origin = "https://orchestrator-staging.bossanova.dev"
      #expect(!publicKey.isValidSignature(parsed.signature, for: DeviceSignature.message(wrongOrigin)))
    }

    #expect(!(requests[1].message ?? Data()).isEmpty)
  }

  @Test func twoCallsCarryDifferentNonces() async throws {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    let recorder = CapturingHTTPClient()
    let backend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: MemoryTokenStore(Self.validTokens())),
      contentGate: .enrolled(enrolment, keys: keys),
      httpClient: recorder
    )

    _ = try await backend.machines()
    _ = try await backend.machines()

    let requests = recorder.requests
    #expect(requests.count == 2)

    let nonce1 = try #require(requests[0].headers[DeviceSignature.headerNonce]?.first)
    let nonce2 = try #require(requests[1].headers[DeviceSignature.headerNonce]?.first)
    #expect(nonce1 != nonce2)

    let expectedOrigin = try DeviceSignature.canonicalOrigin(CloudEnvironment.production.orchestratorURL.absoluteString)
    let publicKey = try Curve25519.Signing.PublicKey(rawRepresentation: keys.signingPublicKey)
    for recorded in requests {
      _ = try Self.verifyRequestSignature(
        recorded,
        expectedOrigin: expectedOrigin,
        expectedDeviceID: keys.deviceID,
        publicKey: publicKey
      )
    }
  }

  @Test func keylessBackendSendsNoDeviceSignatureHeaders() async throws {
    let recorder = CapturingHTTPClient()
    let backend = CloudBackend(
      environment: .production,
      auth: CloudAuth(store: MemoryTokenStore(Self.validTokens())),
      contentGate: .keyless,
      httpClient: recorder
    )

    _ = try await backend.machines()
    _ = try await backend.sessions()

    let requests = recorder.requests
    #expect(requests.count == 2)

    let deviceHeaderNames = [
      DeviceSignature.headerDeviceID,
      DeviceSignature.headerSignedAt,
      DeviceSignature.headerNonce,
      DeviceSignature.headerSignature,
    ]
    for recorded in requests {
      for header in deviceHeaderNames {
        #expect(recorded.headers[header] == nil, "unexpected device header \(header) on keyless request")
      }
    }
  }

  @Test func handleStreamStartSignsWithEmptyBodyHashField() throws {
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let fixedDate = Date(timeIntervalSince1970: 1_764_460_800)
    let fixedNonce = Data((1...16).map(UInt8.init))
    let signer = RequestSigner(
      orchestratorURL: URL(string: "https://Orchestrator.Bossanova.Dev:443")!,
      keys: keys,
      now: { fixedDate },
      nonceGenerator: { fixedNonce }
    )

    let streamURL = URL(string: "https://Orchestrator.Bossanova.Dev:443/bossanova.v1.OrchestratorService/ProxyStreamChats?foo=bar%20baz")!
    let request = HTTPRequest<Void>(
      url: streamURL,
      headers: [:],
      message: (),
      method: .post,
      trailers: nil,
      idempotencyLevel: .unknown
    )

    let outcome = Mutex<Result<HTTPRequest<Void>, ConnectError>?>(nil)
    signer.handleStreamStart(request) { result in
      outcome.withLock { $0 = result }
    }

    let signed = try #require(outcome.withLock { $0 }).get()
    #expect(signed.headers[DeviceSignature.headerDeviceID] == [keys.deviceID])
    #expect(signed.headers[DeviceSignature.headerSignedAt] == ["1764460800"])
    #expect(signed.headers[DeviceSignature.headerNonce] == [DeviceSignature.base64URLEncode(fixedNonce)])

    let sigHeader = try #require(signed.headers[DeviceSignature.headerSignature]?.first)
    let signature = try Self.base64URLDecode(sigHeader)
    #expect(signature.count == 64)

    let expectedStatement = DeviceSignature.Request(
      origin: "https://orchestrator.bossanova.dev",
      method: "POST",
      procedure: "/bossanova.v1.OrchestratorService/ProxyStreamChats?foo=bar%20baz",
      bodySHA256: Data(),
      deviceID: keys.deviceID,
      signedAt: 1_764_460_800,
      nonce: fixedNonce
    )
    let publicKey = try Curve25519.Signing.PublicKey(rawRepresentation: keys.signingPublicKey)
    #expect(publicKey.isValidSignature(signature, for: DeviceSignature.message(expectedStatement)))

    var hashedEmpty = expectedStatement
    hashedEmpty.bodySHA256 = Data(SHA256.hash(data: Data()))
    #expect(!publicKey.isValidSignature(signature, for: DeviceSignature.message(hashedEmpty)))
  }

  @Test func signingFailuresReturnConnectErrorWithoutCrashing() throws {
    struct Boom: Error {}
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let url = URL(string: "https://orchestrator.bossanova.dev/bossanova.v1.OrchestratorService/ListDaemons")!
    let unaryReq = HTTPRequest<Data?>(
      url: url, headers: [:], message: Data(), method: .post, trailers: nil, idempotencyLevel: .unknown)

    let failingNonceSigner = RequestSigner(
      orchestratorURL: CloudEnvironment.production.orchestratorURL,
      keys: keys,
      nonceGenerator: { throw Boom() }
    )
    let nonceOutcome = Mutex<Result<HTTPRequest<Data?>, ConnectError>?>(nil)
    failingNonceSigner.handleUnaryRawRequest(unaryReq) { result in
      nonceOutcome.withLock { $0 = result }
    }
    if case .failure(let err) = try #require(nonceOutcome.withLock { $0 }) {
      #expect(err.code == .internalError)
    } else {
      Issue.record("expected ConnectError when nonce generator throws")
    }

    let shortNonceSigner = RequestSigner(
      orchestratorURL: CloudEnvironment.production.orchestratorURL,
      keys: keys,
      nonceGenerator: { Data([1, 2, 3]) }
    )
    let shortOutcome = Mutex<Result<HTTPRequest<Data?>, ConnectError>?>(nil)
    shortNonceSigner.handleUnaryRawRequest(unaryReq) { result in
      shortOutcome.withLock { $0 = result }
    }
    if case .failure(let err) = try #require(shortOutcome.withLock { $0 }) {
      #expect(err.code == .internalError)
    } else {
      Issue.record("expected ConnectError when nonce length is wrong")
    }

    let malformedOriginSigner = RequestSigner(
      orchestratorURL: URL(string: "ftp://orchestrator.bossanova.dev")!,
      keys: keys
    )
    let originOutcome = Mutex<Result<HTTPRequest<Data?>, ConnectError>?>(nil)
    malformedOriginSigner.handleUnaryRawRequest(unaryReq) { result in
      originOutcome.withLock { $0 = result }
    }
    if case .failure(let err) = try #require(originOutcome.withLock { $0 }) {
      #expect(err.code == .internalError)
    } else {
      Issue.record("expected ConnectError when origin is malformed")
    }
  }

  private static func verifyRequestSignature(
    _ request: HTTPRequest<Data?>,
    expectedOrigin: String,
    expectedDeviceID: String,
    publicKey: Curve25519.Signing.PublicKey
  ) throws -> (statement: DeviceSignature.Request, signature: Data) {
    let deviceID = try #require(request.headers[DeviceSignature.headerDeviceID]?.first)
    let signedAtRaw = try #require(request.headers[DeviceSignature.headerSignedAt]?.first)
    let nonceRaw = try #require(request.headers[DeviceSignature.headerNonce]?.first)
    let signatureRaw = try #require(request.headers[DeviceSignature.headerSignature]?.first)

    #expect(deviceID == expectedDeviceID)
    let signedAt = try #require(Int64(signedAtRaw))
    let nonce = try base64URLDecode(nonceRaw)
    let signature = try base64URLDecode(signatureRaw)
    #expect(nonce.count == DeviceSignature.nonceSize)
    #expect(signature.count == 64)

    let components = try #require(URLComponents(url: request.url, resolvingAgainstBaseURL: true))
    var procedure = components.percentEncodedPath
    if let query = components.percentEncodedQuery, !query.isEmpty {
      procedure += "?\(query)"
    }

    let bodySHA256 = Data(SHA256.hash(data: request.message ?? Data()))
    let statement = DeviceSignature.Request(
      origin: expectedOrigin,
      method: request.method.rawValue,
      procedure: procedure,
      bodySHA256: bodySHA256,
      deviceID: deviceID,
      signedAt: signedAt,
      nonce: nonce
    )
    #expect(publicKey.isValidSignature(signature, for: DeviceSignature.message(statement)))
    return (statement, signature)
  }

  private static func base64URLDecode(_ value: String) throws -> Data {
    #expect(!value.contains("+"))
    #expect(!value.contains("/"))
    #expect(!value.contains("="))
    var base64 = value
      .replacingOccurrences(of: "-", with: "+")
      .replacingOccurrences(of: "_", with: "/")
    let remainder = base64.count % 4
    if remainder != 0 {
      base64 += String(repeating: "=", count: 4 - remainder)
    }
    return try #require(Data(base64Encoded: base64))
  }

  private static func validTokens() -> CloudTokens {
    let payload = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString()
    return CloudTokens(accessToken: "h.\(payload).s", refreshToken: "r", email: "", environment: .production)
  }
}

private final class CapturingHTTPClient: HTTPClientInterface, Sendable {
  private let captured = Mutex<[HTTPRequest<Data?>]>([])

  var requests: [HTTPRequest<Data?>] { captured.withLock { $0 } }

  @discardableResult
  func unary(
    request: HTTPRequest<Data?>,
    onMetrics: @escaping @Sendable (HTTPMetrics) -> Void,
    onResponse: @escaping @Sendable (HTTPResponse) -> Void
  ) -> Cancelable {
    captured.withLock { $0.append(request) }
    onResponse(
      HTTPResponse(
        code: .ok, headers: ["content-type": ["application/proto"]], message: Data(), trailers: [:], error: nil,
        tracingInfo: nil))
    return Cancelable {}
  }

  func stream(
    request: HTTPRequest<Data?>,
    responseCallbacks: ResponseCallbacks
  ) -> RequestCallbacks<Data> {
    captured.withLock { $0.append(request) }
    responseCallbacks.receiveClose(.ok, [:], nil)
    return RequestCallbacks(cancel: {}, sendData: { _ in }, sendClose: {})
  }
}
