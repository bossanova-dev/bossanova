import BossCore
import BossProto
import Connect
import Foundation
import SwiftProtobuf
import Testing

@testable import BossClient

@Suite struct FreePlanBillingTests {
  func backend(_ change: (inout Bossanova_V1_CloudAccessStatus) -> Void) throws -> CloudBackend {
    var access = Bossanova_V1_GetCloudAccessStatusResponse()
    change(&access.status)
    let status: Data = try access.serializedBytes()
    let http = RecordingHTTPClient(responder: { request in
      request.url.lastPathComponent == "GetCloudAccessStatus" ? RecordingHTTPClient.ok(status) : RecordingHTTPClient.ok()
    })
    let claims = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString().replacingOccurrences(of: "=", with: "")
    let tokens = CloudTokens(
      accessToken: "h.\(claims).s", refreshToken: "r", email: "user@example.com",
      environment: .production)
    return CloudBackend(environment: .production, auth: CloudAuth(store: MemoryTokenStore(tokens)), httpClient: http)
  }

  @Test func theCloudReadsWhatTheFreePlanCovers() async throws {
    let plan = try await backend {
      $0.isFreeTier = true
      $0.maxDaemonCount = 1
      $0.maxClientCount = 1
      $0.isClientOverLimit = true
      $0.daemons = [.with { $0.daemonID = "a"; $0.hostname = "studio-mac"; $0.isIncluded = true }, .with { $0.daemonID = "b" }]
      $0.clients = [.with { $0.deviceID = "p"; $0.label = "iPhone"; $0.kind = .iphone; $0.isIncluded = true }]
    }.billing(organizationID: "o").freePlan
    #expect(plan?.covers == "One computer, and one phone or browser")
    #expect(plan?.computers.map(\.name) == ["studio-mac", "b"])
    #expect(plan?.leftOut.map(\.id) == ["b"])
    #expect(plan?.devices.first?.isIPhone == true)
    #expect(plan?.isThisDeviceLeftOut == true)
    // A subscriber, and a server without the free tier, which sends neither field.
    #expect(try await backend { _ in }.freePlan() == nil)
  }

  @Test("A phone without a place is told apart from any other refusal @billing.AC564301") func aRefusalForAPlaceIsToldApart() throws {
    let detail = try Bossanova_V1_ClientLimitExceeded.with { $0.maxClientCount = 1 }.serializedData()
    let refused = ConnectError(
      code: .resourceExhausted, message: "the free plan covers one phone or browser",
      details: [.init(type: "bossanova.v1.ClientLimitExceeded", payload: detail)])
    #expect(CloudBackend.map(refused) == .deviceNeedsPlace)
    #expect(CloudBackend.map(ConnectError(code: .resourceExhausted, message: "slow down")) != .deviceNeedsPlace)
  }
}
