import BossCore
import BossProto
import Connect
import Foundation
import SwiftProtobuf
import Testing

@testable import BossClient

@Suite struct OfflineMachinesTests {
  @Test func theRegisteredMachinesThatAreNotConnectedAreOffline() async throws {
    var live = Bossanova_V1_DaemonInfo()
    live.daemonID = "d-live"
    var connected = Bossanova_V1_ListDaemonsResponse()
    connected.daemons = [live]
    var access = Bossanova_V1_GetCloudAccessStatusResponse()
    access.status.daemons = ["d-live", "d-attic"].map { id in
      var d = Bossanova_V1_OrganizationDaemon()
      d.daemonID = id
      d.hostname = id == "d-attic" ? "attic" : "desk"
      return d
    }
    let status: Data = try access.serializedBytes()
    let listed: Data = try connected.serializedBytes()
    let http = RecordingHTTPClient(responder: { request in
      switch request.url.lastPathComponent {
      case "GetCloudAccessStatus": RecordingHTTPClient.ok(status)
      case "ListDaemons": RecordingHTTPClient.ok(listed)
      default: RecordingHTTPClient.ok()
      }
    })
    let claims = Data(#"{"exp":4102444800}"#.utf8).base64EncodedString().replacingOccurrences(of: "=", with: "")
    let tokens = CloudTokens(
      accessToken: "h.\(claims).s", refreshToken: "r", email: "user@example.com",
      environment: .production)
    let backend = CloudBackend(environment: .production, auth: CloudAuth(store: MemoryTokenStore(tokens)), httpClient: http)

    let offline = try await backend.offlineMachines()
    #expect(offline.map(\.id) == ["d-attic"])
    #expect(offline.first?.hostname == "attic")
    #expect(offline.first?.isOnline == false)
    #expect(offline.first?.lastConnectedAt == nil)
  }
}
