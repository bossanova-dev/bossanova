import BossProto
import Foundation
import Synchronization
import SwiftProtobuf
import Testing

@testable import BossClient

@Suite(.serialized) struct OrganizationOwnerTests {
  static func token(_ organization: String, exp: Int = 4_102_444_800) -> String {
    let claims = Data(#"{"sub":"u","org_id":"\#(organization)","exp":\#(exp)}"#.utf8).base64EncodedString()
    return "h.\(claims.replacingOccurrences(of: "=", with: "")).s"
  }

  func cloud(_ store: MemoryTokenStore) throws -> (CloudBackend, CloudAuth, RecordingHTTPClient) {
    IssuingWorkOS.asked.withLock { $0 = [] }
    let ready = try Bossanova_V1_PrepareOrganizationSwitchResponse.with { $0.workosOrgID = "org_acme" }.serializedBytes() as Data
    let http = RecordingHTTPClient(responder: { request in
      request.url.lastPathComponent == "PrepareOrganizationSwitch" ? RecordingHTTPClient.ok(ready) : RecordingHTTPClient.ok()
    })
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [IssuingWorkOS.self]
    let auth = CloudAuth(store: store, session: URLSession(configuration: config))
    return (CloudBackend(environment: .production, auth: auth, httpClient: http), auth, http)
  }

  @Test("deleting an organization the person is not switched to signs in to it for that call only")
  func anOwnerActsInTheOrganizationNamed() async throws {
    let home = Self.token("org_home")
    let store = MemoryTokenStore(CloudTokens(accessToken: home, refreshToken: "r0", email: "", environment: .production))
    let (backend, auth, http) = try cloud(store)
    try await backend.deleteOrganization(id: "acme")
    try await backend.renameOrganization(id: "acme", name: "Acme")
    #expect(http.authorization(for: "DeleteOrganization") == ["Bearer \(Self.token("org_acme"))"])
    #expect(http.authorization(for: "RenameOrganization") == ["Bearer \(Self.token("org_acme"))"])
    #expect(IssuingWorkOS.asked.withLock { $0 } == ["org_acme"])
    // Everything else stays where the person is signed in, with the refresh token that still works.
    #expect(try await auth.accessToken() == home)
    var kept = try #require(store.load())
    #expect(kept.refreshToken == "r1")

    kept.accessToken = Self.token("org_home", exp: 1)
    try store.save(kept)
    #expect(try await auth.accessToken() == home)
    #expect(IssuingWorkOS.asked.withLock { $0 } == ["org_acme", "org_home"])
  }

  @Test("an organization WorkOS refuses does not sign the person out")
  func aRefusedOrganizationKeepsTheSignIn() async throws {
    let store = MemoryTokenStore(
      CloudTokens(accessToken: Self.token("org_home"), refreshToken: "r0", email: "", environment: .production))
    let (_, auth, _) = try cloud(store)
    let refusals = Mutex(0)
    auth.onRefusal { _ in refusals.withLock { $0 += 1 } }
    await #expect(throws: BackendError.self) { try await auth.accessToken(organization: "org_refused") }
    #expect(refusals.withLock { $0 } == 0)
    #expect(store.load()?.refreshToken == "r0")
  }
}

/// WorkOS issuing a token for the organization a renewal names, and refusing `org_refused`.
final class IssuingWorkOS: URLProtocol, @unchecked Sendable {
  static let asked = Mutex<[String]>([])
  override class func canInit(with request: URLRequest) -> Bool { true }
  override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
  override func startLoading() {
    var body = Data()
    if let stream = request.httpBodyStream {
      stream.open()
      var buffer = [UInt8](repeating: 0, count: 4096)
      while case let n = stream.read(&buffer, maxLength: buffer.count), n > 0 { body.append(contentsOf: buffer[..<n]) }
      stream.close()
    }
    var form = URLComponents()
    form.percentEncodedQuery = String(decoding: body, as: UTF8.self)
    let organization = form.queryItems?.first { $0.name == "organization_id" }?.value ?? ""
    let count = Self.asked.withLock { asked in
      asked.append(organization)
      return asked.count
    }
    let isRefused = organization == "org_refused"
    let answer = isRefused
      ? #"{"error":"invalid_grant"}"#
      : #"{"access_token":"\#(OrganizationOwnerTests.token(organization))","refresh_token":"r\#(count)"}"#
    let response = HTTPURLResponse(url: request.url!, statusCode: isRefused ? 400 : 200, httpVersion: nil, headerFields: nil)!
    client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
    client?.urlProtocol(self, didLoad: Data(answer.utf8))
    client?.urlProtocolDidFinishLoading(self)
  }
  override func stopLoading() {}
}
