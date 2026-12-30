import Foundation
import Testing

@testable import BossCore

// The web's sessionBoard.test.ts cases for the board's columns, counts and Hidden columns, and
// useWorkbenchList's count of sessions the filters hide.

private enum Origin {
  static let web = "https://github.com/acme/web"
  static let api = "https://github.com/acme/api"
  static let docs = "https://github.com/acme/docs"
}

private func session(
  _ id: String, kind: AttentionKind? = nil, chatRunning: Bool = false, lines: Int? = nil,
  origin: String = Origin.web, snoozed: Bool = false, idle: Bool = false
) -> Session {
  Session(
    id: id, title: id, repoDisplayName: String(origin.split(separator: "/").last ?? ""), repoOriginURL: origin,
    prNumber: lines.map { _ in 1 }, prAddedLines: lines ?? 0, hasActiveChat: chatRunning,
    attention: Attention(kind: kind ?? .unspecified), snoozedUntilChange: snoozed)
}

private let review = session("review", kind: .review, lines: 400)
private let answer = session("answer", kind: .question)
private let merge = session("merge", kind: .merge, lines: 20)
private let unblock = session("unblock", kind: .fix, lines: 900)
private let working = session("working", chatRunning: true, origin: Origin.api)
private let idle = session("idle", origin: Origin.api)
private let all = [review, answer, merge, unblock, working, idle]

private let repos = [
  Repository(id: "github.com/acme/api", displayName: "api", originURL: Origin.api),
  Repository(id: "github.com/acme/web", displayName: "web", originURL: Origin.web),
]

private func groups(
  visible: [Session] = all, unfiltered: [Session] = all, grouping: ListGrouping = .status,
  layout: SessionsLayout = .board
) -> [ListGroup] {
  SessionGrouping.boardGroups(
    visible: visible, unfiltered: unfiltered, grouping: grouping, ordering: .quickest, layout: layout,
    repositories: repos)
}

private func shape(_ g: [ListGroup]) -> [String: [String]] {
  Dictionary(uniqueKeysWithValues: g.map { ($0.id, $0.sessions.map(\.id)) })
}

@Suite struct SessionBoardTests {
  @Test func splitsByStatusQuickestCallFirst() {
    let g = groups()
    #expect(g.map(\.id) == ["needs", "working", "idle"])
    #expect(shape(g) == ["needs": ["answer", "unblock", "merge", "review"], "working": ["working"], "idle": ["idle"]])
  }

  @Test func anOrchestratorLeadsInItsOwnColumnOnlyWhileOneIsListed() {
    var orchestrator = session("orchestrator", kind: .question)
    orchestrator.isOrchestrator = true
    let withIt = all + [orchestrator]
    let g = groups(visible: withIt, unfiltered: withIt)
    #expect(g.map(\.id) == ["orchestrator", "needs", "working", "idle"])
    #expect(shape(g)["orchestrator"] == ["orchestrator"])
    #expect(orchestrator.need == .answer)
    #expect(groups(visible: all, unfiltered: withIt, layout: .list).map(\.id) == ["needs", "working", "idle"])
  }

  @Test func splitsByRepositoryInTheRepositoriesOrderThenOthers() {
    let docs = session("docs", origin: Origin.docs)
    let g = groups(visible: all + [docs], unfiltered: all + [docs], grouping: .repository)
    #expect(g.map(\.label) == ["api", "web", "docs"])
    #expect(g.map(\.sessions.count) == [2, 4, 1])
  }

  @Test func countsEachGroupWithoutTheFilters() throws {
    let needs = try #require(groups(visible: [merge]).first)
    #expect(needs.sessions.map(\.id) == ["merge"])
    #expect(needs.total == 4)
  }

  @Test func keepsAFilteredEmptyColumnOnTheBoardButDropsItFromTheList() {
    #expect(groups(visible: [merge]).map(\.id) == ["needs", "working", "idle"])
    #expect(groups(visible: [merge], layout: .list).map(\.id) == ["needs"])
  }

  @Test func drawsNoColumnForAGroupNothingBelongsTo() {
    let awake = [answer, working]
    #expect(groups(visible: awake, unfiltered: awake).map(\.id) == ["needs", "working"])
  }

  @Test func readsShownOverTotalOnlyWhileFilteredAndShort() throws {
    let needs = try #require(groups(visible: [merge]).first)
    let full = try #require(groups().first)
    #expect(SessionGrouping.groupCount(needs, filtered: true) == "1 of 4")
    #expect(SessionGrouping.groupCount(needs, filtered: false) == "1")
    #expect(SessionGrouping.groupCount(full, filtered: true) == "4")
  }

  @Test func movesTheColumnsTheFiltersEmptiedToHiddenColumns() {
    let c = SessionGrouping.boardColumns(groups(visible: [merge]), filtered: true, shownAgain: [])
    #expect(c.shown.map(\.id) == ["needs"])
    #expect(c.hidden.map(\.id) == ["working", "idle"])
  }

  @Test func showsAHiddenColumnAgainOnceAsked() {
    let c = SessionGrouping.boardColumns(groups(visible: [merge]), filtered: true, shownAgain: ["idle"])
    #expect(c.shown.map(\.id) == ["needs", "idle"])
    #expect(c.hidden.map(\.id) == ["working"])
  }

  @Test func hidesNothingWhileUnfiltered() {
    #expect(SessionGrouping.boardColumns(groups(), filtered: false, shownAgain: []).hidden.isEmpty)
  }

  @Test func countsWhatTheFiltersHideButNotWhatIsSnoozedOrIdleAndHidden() {
    let snoozed = session("snoozed", kind: .review, snoozed: true)
    let sessions = all + [snoozed]
    #expect(SessionGrouping.hiddenCount(sessions, visible: [merge], showIdle: true) == 5)
    // Display options hides the idle one; Clear filters would not bring it back.
    #expect(SessionGrouping.hiddenCount(sessions, visible: [merge], showIdle: false) == 4)
    #expect(SessionGrouping.hiddenCount(sessions, visible: SessionGrouping.listed(sessions), showIdle: true) == 0)
  }
}

@Suite struct ViewFilterTests {
  @Test func builtInViewsAreAllSessionsFilteredToAStatusOrANeed() {
    #expect(BuiltinView.all.filter.isEmpty)
    #expect(BuiltinView.needs.filter.selection == [.needs: Set(SessionNeed.allCases.map(\.rawValue))])
    #expect(all.filter(BuiltinView.working.filter.matches).map(\.id) == ["working"])
  }

  @Test func quickPicksRoundTripThroughTheFilter() {
    let q = QuickSelection(organization: "org", machine: "studio", repository: "github.com/acme/web")
    #expect(QuickSelection(filter: q.filter) == q)
  }

  @Test func onlyASingleUnnegatedValueIsAPick() {
    var f = FacetFilter()
    f.toggle(.repository, "a")
    f.toggle(.repository, "b")
    f.toggle(.machine, "studio")
    f.setNegated(.machine, true)
    f.toggle(.organization, "org")
    f.toggle(.agent, "claude")
    #expect(QuickSelection(filter: f) == QuickSelection(organization: "org"))
  }
}
