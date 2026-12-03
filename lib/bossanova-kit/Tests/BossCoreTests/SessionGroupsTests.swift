import Foundation
import Testing

@testable import BossCore

/// Checks the shared fixture the web's parity test also reads.
@Suite struct SessionGroupsTests {
  struct Fixture: Decodable {
    struct Row: Decodable {
      var id: String
      var kind: String
      var active: Bool
      var snoozed: Bool?
      var orchestrator: Bool?
      var pr: Int?
      var added: Int?
      var deleted: Int?
      var confidence: String?
      var merged: String?
      var created: Double
      var updated: Double
    }
    var sessions: [Row]
    var groups: [String: [String]]
    var needsYouCount: Int
    var needsYouView: [String]
    var orderings: [String: [String]]
    var needsGroups: [String: [String]]
  }

  func load() throws -> (Fixture, [Session]) {
    let url = try #require(Bundle.module.url(forResource: "session-groups", withExtension: "json", subdirectory: "Fixtures"))
    let f = try JSONDecoder().decode(Fixture.self, from: Data(contentsOf: url))
    let sessions = try f.sessions.map { r in
      var s = Session(
        id: r.id, title: r.id, prNumber: r.pr, prAddedLines: r.added ?? 0, prDeletedLines: r.deleted ?? 0,
        mergedConfidence: Confidence(rawValue: r.merged ?? "unspecified") ?? .unspecified,
        hasActiveChat: r.active,
        attention: Attention(
          kind: try #require(AttentionKind(rawValue: r.kind)),
          confidence: Confidence(rawValue: r.confidence ?? "unspecified") ?? .unspecified),
        snoozedUntilChange: r.snoozed ?? false,
        createdAt: Date(timeIntervalSince1970: r.created), updatedAt: Date(timeIntervalSince1970: r.updated))
      s.isOrchestrator = r.orchestrator ?? false
      return s
    }
    return (f, sessions)
  }

  @Test func groupsMatchTheWeb() throws {
    let (f, sessions) = try load()
    let groups = SessionGrouping.groups(sessions)
    #expect(groups.map(\.group.rawValue) == ["orchestrator", "needs", "working", "idle"])
    for g in groups { #expect(g.sessions.map(\.id) == f.groups[g.group.rawValue]) }
    #expect(SessionGrouping.needsYouCount(sessions) == f.needsYouCount)
  }

  @Test func needsYouViewListsWhatTheNeedsYouCountCounts() throws {
    let (f, sessions) = try load()
    let listed = SessionGrouping.listed(sessions)
    let viaFilter = listed.filter(BuiltinView.needs.filter.matches)
    #expect(viaFilter.map(\.id).sorted() == f.needsYouView.sorted())
    #expect(listed.filter(BuiltinView.needs.matches).map(\.id).sorted() == f.needsYouView.sorted())
    #expect(viaFilter.count == SessionGrouping.needsYouCount(sessions))
  }

  @Test func orderingsMatchTheWeb() throws {
    let (f, sessions) = try load()
    let listed = SessionGrouping.listed(sessions)
    for (name, expected) in f.orderings {
      let o = try #require(SessionOrdering(rawValue: name))
      #expect(SessionGrouping.sorted(listed, by: o).map(\.id) == expected, "\(name)")
    }
  }

  @Test func needsGroupingMatchesTheWeb() throws {
    let (f, sessions) = try load()
    let groups = SessionGrouping.listGroups(sessions, grouping: .needs)
    #expect(groups.map(\.id) == ["answer", "unblock", "merge", "review", "none"])
    for g in groups { #expect(g.sessions.map(\.id) == f.needsGroups[g.id], "\(g.id)") }
  }

  @Test func statusListGroupsAgreeWithTheTypedGroups() throws {
    let (_, sessions) = try load()
    #expect(SessionGrouping.listGroups(sessions, grouping: .status).map { $0.sessions.map(\.id) }
      == SessionGrouping.groups(sessions).map { $0.sessions.map(\.id) })
  }

  @Test func hidingIdleDropsTheGroup() throws {
    let (_, sessions) = try load()
    #expect(SessionGrouping.groups(sessions, showIdle: false).map(\.group) == [.orchestrator, .needs, .working])
  }
}

@Suite struct GroupingBudgetTests {
  /// The list regroups on every poll; with 1,000 sessions it must stay far inside a frame. The
  /// budget is enforced with BOSS_ENFORCE_BUDGETS=1.
  @Test func groupsAThousandSessionsWithinBudget() {
    let kinds: [AttentionKind] = [.question, .fix, .merge, .review, .inProgress, .unspecified, .done]
    let sessions: [Session] = (0..<1000).map { (i: Int) -> Session in
      Session(
        id: "s\(i)", title: "Session \(i)", repoOriginURL: "https://github.com/acme/r\(i % 7)",
        prNumber: i, prAddedLines: i * 3, hasActiveChat: i % 3 == 0,
        attention: Attention(kind: kinds[i % kinds.count]),
        updatedAt: Date(timeIntervalSince1970: Double(i * 37 % 1000)))
    }
    let clock = ContinuousClock()
    let elapsed = clock.measure {
      for ordering in SessionOrdering.allCases { _ = SessionGrouping.groups(sessions, ordering: ordering) }
    }
    print("grouping: seven orderings of 1,000 sessions took \(elapsed)")
    if ProcessInfo.processInfo.environment["BOSS_ENFORCE_BUDGETS"] != nil {
      #expect(elapsed < .milliseconds(250), "seven groupings of 1,000 sessions took \(elapsed)")
    }
  }
}
