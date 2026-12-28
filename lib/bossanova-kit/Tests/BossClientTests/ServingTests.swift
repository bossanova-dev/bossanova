import BossClient
import BossCore
import Dependencies
import Foundation
import Testing

@testable import BossApp

@MainActor
@Suite struct ServingTests {
  @Test("a session's services open a menu, start, show their links and stop @sessions.AC552101")
  func servicesStartAndStopFromTheirMenu() async throws {
    let fake = FakeBackend.preview()
    var session = try #require(fake.world.sessions.first { $0.hasServeCommand })
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel(preferences: UserDefaults(suiteName: "serving-\(UUID())")!)
      func now() throws -> Session { try #require(fake.world.sessions.first { $0.id == session.id }) }
      model.perform(.serve, on: session)
      #expect(model.servicesSessionID == session.id)
      #expect(!fake.calls.contains { $0.hasPrefix("serve") }, "opening the menu starts nothing")

      model.setServing(session, true)
      #expect(model.serveStatus(session) == .starting)
      #expect(model.serveBlock(session) != nil)
      for _ in 0..<200 where model.serveBlock(session) != nil { try await Task.sleep(for: .milliseconds(10)) }
      session = try now()
      #expect(model.serveStatus(session) == .running)
      #expect(!session.safeServiceLinks.isEmpty)

      model.setServing(session, false)
      #expect(model.serveStatus(session) == .stopping)
      for _ in 0..<200 where model.serveBlock(session) != nil { try await Task.sleep(for: .milliseconds(10)) }
      session = try now()
      #expect(model.serveStatus(session) == .stopped)

      session.serveError = "the command ended"
      session.hasServeCommand = false
      #expect(model.serveStatus(session) == .failed)
      #expect(model.applies(.serve, to: session), "a failure shows even where there is no command now")
    }
  }
}
