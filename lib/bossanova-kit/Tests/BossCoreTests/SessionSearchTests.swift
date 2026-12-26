import Foundation
import Testing

@testable import BossCore

/// ⌘K's session search and the sidebar's orchestrator rows.
@Suite struct SessionSearchTests {
  static func session(
    _ id: String, title: String = "Session", repo: String = "acme/web", branch: String = "", pr: Int? = nil,
    ticket: String? = nil, updated: TimeInterval = 0
  ) -> Session {
    Session(
      id: id, title: title, repoDisplayName: repo, branchName: branch, prNumber: pr, trackerID: ticket,
      updatedAt: Date(timeIntervalSince1970: updated))
  }

  @Test(
    "⌘K finds a session by title, PR number, ticket, repository or branch @sessions.AC306303",
    arguments: ["billing export", "#4801", "4801", "abc-210", "acme/web", "feature/export"])
  func findsByEachField(query: String) {
    let wanted = Self.session(
      "s1", title: "Billing export", branch: "feature/export-csv", pr: 4801, ticket: "ABC-210")
    let other = Self.session("s2", title: "Login page", repo: "acme/api", branch: "fix/login", pr: 7, ticket: "ABC-1")
    #expect(SessionSearch.results(query, in: [other, wanted]).hits.map(\.id) == ["s1"])
  }

  @Test func theSessionAQueryNamesLeads() {
    let exact = Self.session("exact", pr: 12, updated: 1)
    let longer = Self.session("longer", pr: 120, updated: 9)
    #expect(SessionSearch.results("#12", in: [longer, exact]).hits.map(\.id) == ["exact", "longer"])
  }

  @Test func anEmptyBoxFindsNothingAndALongListIsCut() {
    let many = (0..<200).map { Self.session("s\($0)", title: "Task \($0)", updated: TimeInterval($0)) }
    #expect(SessionSearch.results("  ", in: many).hits.isEmpty)
    let found = SessionSearch.results("task", in: many)
    #expect(found.hits.count == SessionSearch.limit)
    #expect(found.more == 200 - SessionSearch.limit)
    #expect(found.hits.first?.id == "s199")
  }

  @Test func orchestratorRowsAreNamedMarkedAndSorted() {
    var asks = Self.session("asks", title: "Zed")
    asks.isOrchestrator = true
    asks.attention = Attention(kind: .question, sentence: "Ship it?")
    asks.hasActiveChat = true
    var works = Self.session("works", title: "Alpha")
    works.isOrchestrator = true
    works.hasActiveChat = true
    var snoozed = asks
    snoozed.id = "snoozed"
    snoozed.title = "Mid"
    snoozed.snoozedUntilChange = true
    snoozed.hasActiveChat = false

    let rows = OrchestratorRow.list([asks, Self.session("plain"), snoozed, works])
    #expect(rows.map(\.id) == ["works", "snoozed", "asks"])
    #expect(rows.map(\.askCount) == [0, 0, 1])
    #expect(rows.map(\.isWorking) == [true, false, true])
  }

  @Test func theCoordinatorChatIsTheNewestOne() {
    func chat(_ id: String, _ role: ChatRole, _ at: TimeInterval) -> Chat {
      Chat(id: id, sessionID: "s", title: id, createdAt: Date(timeIntervalSince1970: at), role: role)
    }
    let list = ChatList(chats: [chat("old", .coordinator, 1), chat("you", .person, 3), chat("new", .coordinator, 2)])
    #expect(list.coordinatorChat?.id == "new")
    #expect(ChatList(chats: [chat("you", .person, 1)]).coordinatorChat == nil)
  }
}
