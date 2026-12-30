import BossApp
import BossClient
import BossCore
import Dependencies
import Foundation
import Testing

@testable import BossMobile

@MainActor
private final class LockScreen: LiveStatus.Cards {
  var isAllowed = true
  var startedAt: Date?
  var card: LiveCard?

  func start(_ card: LiveCard, now: Date, token: @escaping @MainActor (Data) -> Void) {
    (self.card, startedAt) = (card, now)
    token(Data([0xAB]))
  }
  func update(_ card: LiveCard) async { self.card = card }
  func end() async { (card, startedAt) = (nil, nil) }
}

@Test @MainActor func theCardComesAndGoesWithTheWork() async throws {
  let backend = FakeBackend.preview()
  try await withDependencies {
    $0.backend = BackendRouter(backend)
  } operation: {
    let screen = LockScreen()
    let live = LiveStatus(model: AppModel(), cards: screen, isSandbox: false)
    let working = LiveCard(needs: 0, working: 1, rows: [.init(id: "a", need: nil)])
    let asking = LiveCard(needs: 1, working: 0, rows: [.init(id: "a", need: .answer)])

    await live.changed(working)
    #expect(screen.card == nil, "started before the person opened the app")
    await live.opened(isOn: true)
    #expect(screen.card == working)
    await live.changed(asking)
    #expect(screen.card == asking)
    while !backend.calls.contains("push on ab live") { try await Task.sleep(for: .milliseconds(5)) }

    // Swiped away: it stays away until the app is next opened.
    screen.startedAt = nil
    screen.card = nil
    await live.changed(working)
    #expect(screen.card == nil)
    await live.opened(isOn: true)
    #expect(screen.card == working)

    await live.changed(LiveCard(needs: 0, working: 0, rows: []))
    #expect(screen.card == nil)
    #expect(backend.calls.contains("push off ab"))
  }
}

@Test func theCardCountsAsTheServerDoes() {
  var sessions = FakeBackend.preview().world.sessions
  // An orchestrator that asks counts, as on the app's Needs you.
  if let asking = sessions.firstIndex(where: { $0.need == .answer }) { sessions[asking].isOrchestrator = true }
  let card = LiveCard(sessions: sessions)
  let listed = SessionGrouping.listed(sessions)
  #expect(card.needs == SessionGrouping.needsYouCount(sessions))
  #expect(card.working == listed.count { $0.group == .working })
  #expect(card.rows.count == 3)
  #expect(card.rows.first?.need == "answer")
  // It comes first, as in the app's list (the server: TestTheCardNamesAnAskingOrchestratorFirst).
  #expect(card.rows.first?.id == sessions.first { $0.isOrchestrator }?.id)
  #expect(LiveCard.link(to: "s-1").flatMap(LiveCard.sessionID) == "s-1")
}
