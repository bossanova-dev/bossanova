import BossCore
import Foundation
import Testing

@testable import BossMobile

@Suite struct ServicesSheetTests {
  @Test("two services on one computer are told apart by port and path @sessions.AC552301") func addresses() throws {
    let shown = try ["https://studio.ts.net:5173/", "https://studio.ts.net:8082/api", "HTTPS://studio.ts.net"].map { try #require(URL(string: $0)).shortAddress }
    #expect(shown == ["studio.ts.net:5173", "studio.ts.net:8082/api", "studio.ts.net"])
  }

  @Test("the Services button is marked while they are anything but stopped @sessions.AC552301") func marks() {
    #expect(ServeStatus.stopped.dot == nil)
    for s in [ServeStatus.starting, .running, .stopping, .failed] { #expect(s.dot != nil) }
  }
}
