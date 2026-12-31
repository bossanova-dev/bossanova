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

  var updating: (@MainActor (Data) -> Void)?

  var came: (@MainActor () async -> Void)?

  func follow(
    starting: @escaping @MainActor (Data) -> Void, came: @escaping @MainActor () async -> Void, updating: @escaping @MainActor (Data) -> Void
  ) {
    (self.updating, self.came) = (updating, came)
    starting(Data([0xCD]))
  }
  func start(_ card: LiveCard, now: Date) {
    (self.card, startedAt) = (card, now)
    updating?(Data([0xAB]))
  }
  func update(_ card: LiveCard) async { self.card = card }
  func end() async { (card, startedAt) = (nil, nil) }
}

@Test("The card is there only while something needs the person @settings.AC570401") @MainActor func theCardIsThereOnlyWhileSomethingNeedsThePerson() async throws {
  let backend = FakeBackend.preview()
  try await withDependencies {
    $0.backend = BackendRouter(backend)
  } operation: {
    let screen = LockScreen()
    var isWanted = true
    let live = LiveStatus(model: AppModel(), cards: screen, isSandbox: false, isWanted: { isWanted })
    let nothing = LiveCard(needs: 0, rows: [])
    let asking = LiveCard(needs: 1, rows: [.init(id: "a", need: .answer)])
    let both = LiveCard(needs: 2, rows: [.init(id: "a", need: .answer), .init(id: "b", need: .merge)])

    await live.changed(asking)
    #expect(screen.card == nil, "started before the person opened the app")
    await live.changed(nothing)
    await live.opened(isOn: true)
    #expect(screen.card == nil)
    await live.changed(asking)
    #expect(screen.card == asking)
    await live.changed(both)
    #expect(screen.card == both)
    // The server gets the token to start a card with, and the one to update this card.
    while !backend.calls.contains("push on cd live start") || !backend.calls.contains("push on ab live") {
      try await Task.sleep(for: .milliseconds(5))
    }

    // Swiped away: it stays away until the app is next opened.
    screen.startedAt = nil
    screen.card = nil
    await live.changed(asking)
    #expect(screen.card == nil)
    await live.opened(isOn: true)
    #expect(screen.card == asking)

    // The server's word while the app is closed.
    #expect(PushRegistration.saysNothingNeedsYou(["aps": ["badge": 0, "content-available": 1]]))
    #expect(!PushRegistration.saysNothingNeedsYou(["aps": ["badge": 2]]) && !PushRegistration.saysNothingNeedsYou(["gone": "a"]))
    await live.nothingNeedsYou()
    #expect(screen.card == nil)
    // Asked again before the app is opened, so its list has not changed.
    await live.opened(isOn: true)
    #expect(screen.card == asking)
    await live.changed(nothing)
    #expect(screen.card == nil)
    await live.changed(asking)
    #expect(screen.card == asking, "a new need while the app is open")

    await live.changed(nothing)
    #expect(screen.card == nil)
    #expect(backend.calls.contains("push off ab"))
    #expect(!backend.calls.contains("push off cd"))
    await live.opened(isOn: false)
    #expect(backend.calls.contains("push off cd"))

    // One the server starts all the same, as after signing out with no connection.
    screen.startedAt = Date()
    await screen.came?()
    #expect(screen.startedAt != nil)
    isWanted = false
    await screen.came?()
    #expect(screen.startedAt == nil)
  }
}

@Test func theCardCountsAsTheServerDoes() {
  var sessions = FakeBackend.preview().world.sessions
  // An orchestrator that asks counts, as on the app's Needs you.
  if let asking = sessions.firstIndex(where: { $0.need == .answer }) { sessions[asking].isOrchestrator = true }
  let card = LiveCard(sessions: sessions)
  #expect(card.needs == SessionGrouping.needsYouCount(sessions))
  #expect(card.rows.count == min(card.needs, LiveCard.rowLimit))
  #expect(card.rows.allSatisfy { $0.sessionNeed != nil })
  #expect(card.rows.first?.need == "answer")
  // It comes first, as in the app's list (the server: TestTheCardNamesAnAskingOrchestratorFirst).
  #expect(card.rows.first?.id == sessions.first { $0.isOrchestrator }?.id)
  #expect(LiveCard.link(to: "s-1").flatMap(LiveCard.sessionID) == "s-1")
}
