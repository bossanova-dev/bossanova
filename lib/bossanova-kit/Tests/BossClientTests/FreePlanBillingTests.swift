import BossCore
import BossProto
import Connect
import Foundation
import SwiftProtobuf
import Testing

@testable import BossClient

@Suite struct FreePlanBillingTests {
  func billing(freeTier: Bool, machines: Int32) async throws -> OrgBilling {
    var access = Bossanova_V1_GetCloudAccessStatusResponse()
    access.status.isFreeTier = freeTier
    access.status.maxDaemonCount = machines
    let status: Data = try access.serializedBytes()
    let http = RecordingHTTPClient(responder: { request in
      request.url.lastPathComponent == "GetCloudAccessStatus" ? RecordingHTTPClient.ok(status) : RecordingHTTPClient.ok()
    })
    let claims = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString().replacingOccurrences(of: "=", with: "")
    let tokens = CloudTokens(
      accessToken: "h.\(claims).s", refreshToken: "r", email: "user@example.com",
      environment: .production)
    let backend = CloudBackend(environment: .production, auth: CloudAuth(store: MemoryTokenStore(tokens)), httpClient: http)
    return try await backend.billing(organizationID: "o")
  }

  @Test func theCloudReadsTheFreePlansMachines() async throws {
    #expect(try await billing(freeTier: true, machines: 2).freeMachineCount == 2)
    // A subscriber, and a server without the free tier, which sends neither field.
    #expect(try await billing(freeTier: false, machines: 0).freeMachineCount == nil)
  }
}
