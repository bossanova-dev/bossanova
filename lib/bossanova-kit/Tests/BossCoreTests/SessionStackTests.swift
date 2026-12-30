import BossCore
import Testing

/// The web's `stack.test.ts` and `mergeOrder.test.ts`.
@Suite struct SessionStackTests {
  func part(_ number: Int, on target: String, isReady: Bool = false, isOpen: Bool = true, splitFrom: String = "") -> Session {
    var s = Session(id: "s\(number)", title: "Part \(number)")
    (s.prNumber, s.branchName, s.prTargetBranch, s.repoOriginURL) = (number, "b\(number)", target, "git@github.com:acme/web.git")
    (s.isPROpen, s.splitFromSessionID) = (isOpen, splitFrom)
    if isReady { s.attention.kind = .merge }
    return s
  }

  @Test("The ready parts are numbered from the bottom, and the rest say what they need @sessions.AC559701 @sessions.AC563601") func readyAndWaiting() throws {
    let sessions = [
      part(4, on: "b1"), part(3, on: "b2", isReady: true), part(2, on: "b1", isReady: true), part(1, on: "main", isReady: true),
      part(5, on: "b4", isReady: true), part(9, on: "main", isReady: true),
    ]
    let stack = try #require(SessionStack(of: sessions[0], in: sessions))
    #expect(stack.ready.map(\.session.prNumber) == [1, 2, 3])
    #expect(stack.mergeLabel == "Merge 1 to 3")
    #expect(stack.waiting.map(\.session.prNumber) == [4, 5])
    // The last is ready itself, but what it stands on is not.
    #expect(stack.waiting.map(stack.note) == ["needs 1", "needs #4"])
    #expect(stack.base == "main" && stack.ground == "main")
    #expect(SessionStack(of: sessions[5], in: sessions) == nil)
  }

  @Test("One chat's own open parts are listed, and only those @sessions.AC559804") func ownParts() {
    let chat = part(3, on: "b2")
    let second = part(2, on: "b1", splitFrom: chat.id)
    let all = [chat, part(1, on: "b9", splitFrom: chat.id), second, part(9, on: "main")]
    #expect(chat.ownParts(in: all).map(\.place) == [3, 2, 1])
    #expect(chat.ownParts(in: all).map(\.session.prNumber) == [3, 2, 1])
    #expect(second.ownParts(in: all).isEmpty)
    // Once the lower parts merged there is nothing left to make one of.
    #expect(part(3, on: "main").ownParts(in: all).isEmpty)
  }

  @Test func standsOnAPullRequestWithNoSessionAndOnNoneThatMerged() throws {
    var named = part(2, on: "b1", isReady: true)
    named.stackedOn = [StackedOnPR(number: 1, title: "Theirs", isBaseBranch: true)]
    let stack = try #require(SessionStack(of: named, in: [named]))
    #expect(stack.ready.isEmpty && stack.base == "#1" && stack.ground == "main")
    let on = part(2, on: "b1", isReady: true)
    #expect(on.stackParent(in: [part(1, on: "main", isOpen: false), on]) == nil)
  }
}

@Suite struct MergeOrderTests {
  @Test func isOfferedWhereTwoOrMoreWaitForNothingButAMerge() {
    func session(_ id: String, _ repo: String, _ kind: AttentionKind) -> Session {
      var s = Session(id: id, title: id)
      (s.daemonID, s.repoID, s.repoDisplayName) = ("d", repo, "web")
      s.attention.kind = kind
      return s
    }
    let places = MergePlace.all(in: [
      session("a", "r", .merge), session("b", "r", .merge), session("c", "other", .merge), session("d", "other", .review),
    ])
    #expect(places == [MergePlace(machineID: "d", repoID: "r", name: "web")])
  }

  @Test func saysWhatIsRebasedAfterWhatAndHowARunEnded() {
    let planned = MergeOrder.Group(
      kind: .overlapping, items: [.init(sessionID: "a", prNumber: 1), .init(sessionID: "b", prNumber: 2, rebaseAfter: [1, 7])])
    #expect(planned.items.map(planned.note) == ["First", "Rebased after #1 and #7"])
    let ended = MergeOrder(groups: [
      .init(
        kind: .overlapping,
        items: [
          .init(sessionID: "a", prNumber: 1, state: .merged), .init(sessionID: "b", prNumber: 2, state: .merged),
          .init(sessionID: "c", prNumber: 3, state: .skipped(.needsPerson)),
        ])
    ])
    #expect(ended.groups[0].note(ended.items[2]) == "Left out: it needs you")
    #expect(ended.summary.text == "Merged #1 and #2, left out #3" && !ended.summary.isWhole)
  }
}
