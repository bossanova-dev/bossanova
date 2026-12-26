import BossProto
import Connect
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import SwiftProtobuf
import Testing

@testable import BossClient

/// A Mac enrolled with fresh device keys, whose requests a recorder keeps, for checking which
/// commands leave signed and for which machine. bosso answers `ProxyGetSession` with `session`,
/// `ListDaemons` with `daemons`, any procedure in `failures` with that error, and any in
/// `responses` with that body. `admitsEverything`
/// lifts the enrolled gate's refusals (`CloudBackend.fullMachineContentProcedures`) while keeping
/// its keys, for the procedures an enrolled Mac does not send yet.
struct SignedMac {
  var backend: CloudBackend
  var keys: DeviceKeys
  var recorder: RecordingHTTPClient

  init(
    session: Bossanova_V1_Session = SignedMac.session(),
    daemons: [Bossanova_V1_DaemonInfo] = [],
    responses: [String: Data] = [:],
    failures: [String: ConnectError] = [:],
    contentKeys: FakeContentKeys? = nil,
    admitsEverything: Bool = false
  ) throws {
    var sessionResponse = Bossanova_V1_ProxyGetSessionResponse()
    sessionResponse.session = session
    var daemonsResponse = Bossanova_V1_ListDaemonsResponse()
    daemonsResponse.daemons = daemons
    var bodies = [
      "ProxyGetSession": try sessionResponse.serializedData(),
      "ListDaemons": try daemonsResponse.serializedData(),
    ]
    bodies.merge(responses) { _, new in new }
    let scripted = bodies
    let recorder = RecordingHTTPClient { request in
      if let error = failures[request.url.lastPathComponent] {
        return HTTPResponse(code: error.code, headers: [:], message: nil, trailers: [:], error: error, tracingInfo: nil)
      }
      return RecordingHTTPClient.ok(scripted[request.url.lastPathComponent] ?? Data())
    }
    let env = CloudEnvironment.production
    let payload = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString()
    let tokens = CloudTokens(accessToken: "h.\(payload).s", refreshToken: "r", email: "", environment: env)
    let keys = try MemoryDeviceKeyStore().loadOrCreate()
    let enrolment = DeviceEnrolment(deviceID: keys.deviceID, registryID: "11111111-2222-3333-4444-555555555555")
    backend = CloudBackend(
      environment: env,
      auth: CloudAuth(store: MemoryTokenStore(tokens)),
      contentGate: admitsEverything ? .admittingAll(keys: keys) : .enrolled(enrolment, keys: keys),
      httpClient: recorder,
      contentKeys: contentKeys)
    self.keys = keys
    self.recorder = recorder
  }

  static func session(id: String = "sess_1", daemonID: String = "dmn_test", organizationID: String = "") -> Bossanova_V1_Session {
    var session = Bossanova_V1_Session()
    session.id = id
    session.daemonID = daemonID
    session.organizationID = organizationID
    return session
  }

  static func daemon(_ id: String, organizationID: String = "") -> Bossanova_V1_DaemonInfo {
    var daemon = Bossanova_V1_DaemonInfo()
    daemon.daemonID = id
    daemon.organizationID = organizationID
    return daemon
  }

  /// The procedures sent, in order.
  var procedures: [String] { recorder.paths.map { ($0 as NSString).lastPathComponent } }

  func request(_ procedure: String) throws -> HTTPRequest<Data?> {
    try #require(recorder.requests.first { $0.url.lastPathComponent == procedure }, "\(procedure) was never sent")
  }

  func requests(_ procedure: String) -> [HTTPRequest<Data?>] {
    recorder.requests.filter { $0.url.lastPathComponent == procedure }
  }

  /// The one statement the request's `Bossanova-Viewer-Command` header signs, once its signature
  /// verifies under this Mac's keys.
  func statement(of request: HTTPRequest<Data?>) throws -> Bossanova_V1_ViewerCommandStatement {
    let statements = try statements(of: request)
    #expect(statements.count == 1, "\(request.url.lastPathComponent) carried \(statements.count) signatures")
    return try #require(statements.first)
  }

  /// Every statement the request's header signs, one per machine bosso fans out to, each verified
  /// under this Mac's keys (`viewerSignatureContext` in
  /// `services/bosso/api/orchestrator/viewer_signature_interceptor.go` splits them on commas).
  func statements(of request: HTTPRequest<Data?>) throws -> [Bossanova_V1_ViewerCommandStatement] {
    let header = request.headers.first { $0.key.lowercased() == ViewerCommand.headerName.lowercased() }
    let value = try #require(header?.value.first, "\(request.url.lastPathComponent) was sent unsigned")
    let publicKey = try Curve25519.Signing.PublicKey(rawRepresentation: keys.signingPublicKey)
    return try value.split(separator: ",").map { token in
      let envelope = try Bossanova_V1_ViewerCommandSignature(serializedBytes: try Self.base64URLDecode(String(token)))
      #expect(publicKey.isValidSignature(envelope.signature, for: ViewerCommand.signingInput(envelope.statement)))
      return try Bossanova_V1_ViewerCommandStatement(serializedBytes: envelope.statement)
    }
  }

  /// The request's body as `type`, which is what bosso builds the relayed arm from.
  func sent<M: SwiftProtobuf.Message>(_ type: M.Type, _ request: HTTPRequest<Data?>) throws -> M {
    try M(serializedBytes: try #require(request.message))
  }

  static func base64URLDecode(_ value: String) throws -> Data {
    var base64 = value.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
    let remainder = base64.count % 4
    if remainder != 0 { base64 += String(repeating: "=", count: 4 - remainder) }
    return try #require(Data(base64Encoded: base64))
  }
}
