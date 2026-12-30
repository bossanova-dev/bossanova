import BossClient
import BossCore
import Dependencies
import Foundation
import Sharing
import Testing

@testable import BossApp

@MainActor @Suite struct PRBuilderTests {
  static let now = FakeBackend.previewNow

  static var world: FakeBackend.World {
    var world = FakeBackend.World.preview
    world.buildPullRequests(now: now)
    return world
  }

  func session(_ id: String) throws -> Session { try #require(Self.world.sessions.first { $0.id == id }) }

  @Test("A pull request says which chat builds it, and when that finished @sessions.AC565801")
  func names() throws {
    let done = try session("export")
    #expect(done.prBuilder?.name == "Shop supervisor › exports")
    #expect(done.needLine(now: Self.now) == "1 check passed. The exports chat finished 12m ago.")
    #expect(done.needLine(now: Self.now, short: true) == "1 check passed. exports finished 12m ago.")
    let building = try session("basket")
    #expect(building.isBeingBuilt && building.status.text == "working" && building.buildProgress == "Checking 1 of 2")
    #expect(building.finishedLine(now: Self.now).isEmpty)
    #expect(Self.world.sessions.built(in: FakeBackend.World.buildingChatID).map(\.id) == ["basket", "merged-612", "merged-601"])
  }

  @Test("The chat shows the one it was opened for first, and merged ones last @sessions.AC565803")
  func places() throws {
    var sessions: [Session] = try (1...4).map { number in
      var s = try session("basket")
      (s.id, s.prNumber) = ("pr-\(number)", number)
      return s
    }
    sessions[3].attention.kind = .done
    #expect(!sessions[3].isBeingBuilt)
    let chat = FakeBackend.World.buildingChatID
    #expect(sessions.built(in: chat).map(\.prNumber) == [3, 2, 1, 4])
    #expect(sessions.built(in: chat, opened: "pr-1").map(\.prNumber) == [1, 3, 2, 4])
  }

  @Test("The merge order leaves out what a chat still builds @sessions.AC565802")
  func order() throws {
    let sessions = Self.world.sessions
    let place = try #require(MergePlace.all(in: sessions).first)
    #expect(MergePlace.readyCount(in: sessions) == 2)
    #expect(place.stillBuilt(in: sessions).map(\.id) == ["basket"])
  }

  @Test("Its row opens the chat that builds it @sessions.AC565801")
  func opens() async throws {
    let router = BackendRouter(FakeBackend(Self.world))
    let defaults = try #require(UserDefaults(suiteName: "builder-\(UUID())"))
    try await withDependencies { $0.backend = router } operation: {
      let model = AppModel(preferences: defaults)
      @SharedReader(.sessions) var list
      try await $list.load()
      model.openRow(try session("basket"))
      #expect(model.selectedSessionID == FakeBackend.World.supervisorID && model.selectedChatID == FakeBackend.World.buildingChatID)
      #expect(model.openedPullRequestID == "basket")
      var asking = try session("basket")
      (asking.attention.kind, asking.attention.targetChatID) = (.question, "c-own")
      model.openRow(asking)
      #expect(model.selectedSessionID == "basket")
      model.openRow(try session(FakeBackend.World.supervisorID))
      #expect(model.selectedSessionID == FakeBackend.World.supervisorID)
    }
  }

  @Test("The pull request a chat was opened for stays first until that chat is left @sessions.AC565803")
  func leaves() async throws {
    let router = BackendRouter(FakeBackend(Self.world))
    let defaults = try #require(UserDefaults(suiteName: "builder-\(UUID())"))
    try await withDependencies { $0.backend = router } operation: {
      let model = AppModel(preferences: defaults)
      @SharedReader(.sessions) var list
      try await $list.load()
      let basket = try session("basket")
      let supervisor = try session(FakeBackend.World.supervisorID)
      let chat = FakeBackend.World.buildingChatID
      let departures: [@MainActor () -> Void] = [
        { model.selectedSessionID = nil },
        { model.selectedChatID = nil },
        { model.go(.chat(chat)) },
        { model.detailTab = .terminal },
        { model.open(sessionID: supervisor.id, tab: .chats, chatID: chat) },
        { model.openRow(supervisor) },
        { model.openCoordinator(of: supervisor) },
      ]
      for (index, leave) in departures.enumerated() {
        model.openRow(basket)
        // As the root views do once the selection changes.
        model.sessionSelected(supervisor)
        #expect(model.openedPullRequestID == "basket" && model.selectedChatID == chat, "arriving \(index)")
        leave()
        #expect(model.openedPullRequestID == nil, "departure \(index)")
      }
    }
  }
}
