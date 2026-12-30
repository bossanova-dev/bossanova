import BossCore
import Foundation

extension FakeBackend.World {
  /// The chat of `stackSessions`' stacked session.
  public static let stackedChatID = "c-tax-report"

  /// Puts a stack of three in the list, two of them ready to merge, with a session that changes the
  /// same function as another, one that is moving to another computer, and one more to merge.
  public mutating func stackSessions(now: Date) {
    guard let repo = repositories.first(where: { $0.displayName == "web" }) ?? repositories.first, let here = machines.first else { return }
    let repoID = repo.machineRepoIDs[here.id] ?? repo.id
    func session(
      _ id: String, _ title: String, pr: Int, on target: String = "main", kind: AttentionKind, phrase: String, added: Int, deleted: Int,
      minutes: Double
    ) -> Session {
      var s = Session(
        id: id, title: title, repoID: repoID, repoDisplayName: "web", repoOriginURL: repo.originURL, organizationID: repo.organizationID,
        daemonID: here.id, branchName: "acm/\(id)", baseBranch: "main", prNumber: pr, prURL: "https://github.com/acme/web/pull/\(pr)",
        prAuthorLogin: "ana", prTargetBranch: target, prHeadSHA: "4f9c2a1e8b7d", prAddedLines: added, prDeletedLines: deleted, prChangedFiles: 6,
        checks: .passed, agentName: "claude", hasActiveChat: kind == .inProgress, chatCount: 1, workingChatCount: kind == .inProgress ? 1 : 0,
        attention: Attention(
          kind: kind, sentence: kind == .merge ? "Checks pass and the proof is verified." : "", since: now, confidence: .high, statusPhrase: phrase),
        createdAt: now.addingTimeInterval(-7200), updatedAt: now.addingTimeInterval(-60 * minutes))
      s.isPROpen = true
      if kind == .merge { (s.attention.proofURL, s.prProofURL) = ("https://proof.bossanova.dev/acme/\(id)", "https://proof.bossanova.dev/acme/\(id)") }
      return s
    }
    var report = session(
      "tax-report", "Send the tax report each month", pr: 660, on: "acm/tax-invoice", kind: .inProgress, phrase: "implementing", added: 96, deleted: 4,
      minutes: 1)
    report.stackedOn = [StackedOnPR(number: 659, title: "Show tax on the invoice", isBaseBranch: true)]
    var basket = session("basket", "Round totals in the basket", pr: 664, kind: .inProgress, phrase: "implementing", added: 41, deleted: 12, minutes: 3)
    basket.sameCode = SameCode(
      otherSessionID: "tax-invoice", otherTitle: "Show tax on the invoice", prNumber: 659, functionName: "cartTotal", file: "src/cart/total.ts",
      state: .found)
    var search = session("search", "Search orders by customer", pr: 668, kind: .inProgress, phrase: "implementing", added: 210, deleted: 35, minutes: 4)
    search.move = SessionMove(state: .moving, computerName: machines.dropFirst().first?.hostname ?? "laptop", changedAt: now)
    let rate = session("tax-rate", "Store the tax rate on each order", pr: 658, kind: .merge, phrase: "✓ merge", added: 128, deleted: 9, minutes: 40)
    let invoice = session(
      "tax-invoice", "Show tax on the invoice", pr: 659, on: "acm/tax-rate", kind: .merge, phrase: "✓ merge", added: 74, deleted: 21, minutes: 30)
    let export = session("export", "Export orders as CSV", pr: 670, kind: .merge, phrase: "✓ merge", added: 188, deleted: 2, minutes: 55)
    sessions = [report, basket, search, invoice, rate, export]
    chats[report.id] = [
      Chat(id: Self.stackedChatID, sessionID: report.id, title: "Send the tax report", agentName: "claude", status: .working, createdAt: now.addingTimeInterval(-600))
    ]
    transcripts[Self.stackedChatID] = Transcript(messages: [
      ChatMessage(id: 0, role: .user, text: "Send finance the tax report on the first of each month."),
      ChatMessage(id: 1, role: .assistant, text: "The report needs the tax totals from #659, so I start from its branch. First I add the monthly job."),
    ])
    func item(_ s: Session, needs: Int = 0, after: [Int] = []) -> MergeOrder.Item {
      MergeOrder.Item(sessionID: s.id, prNumber: s.prNumber ?? 0, headSHA: s.prHeadSHA, needsPR: needs, rebaseAfter: after)
    }
    var leftOut = MergeOrder.Item(sessionID: basket.id, prNumber: 664, state: .skipped(.failed))
    leftOut.headSHA = basket.prHeadSHA
    mergeOrders[MergePlace(of: rate).id] = MergeOrderReading(
      order: MergeOrder(groups: [
        .init(kind: .independent, items: [item(export)]), .init(kind: .stack, items: [item(rate), item(invoice, needs: 658)]),
      ]),
      lastRun: MergeOrder(groups: [
        .init(kind: .independent, items: [.init(sessionID: "", prNumber: 655, state: .merged), leftOut])
      ]))
  }
}

extension FakeBackend.World {
  /// The session whose chats open the pull requests of `buildPullRequests`, and the one at work.
  public static let supervisorID = "supervisor"
  public static let buildingChatID = "c-basket"

  /// `stackSessions` with pull requests that the chats of one session opened: two finished, one not.
  public mutating func buildPullRequests(now: Date) {
    stackSessions(now: now)
    guard let first = sessions.first else { return }
    func builder(_ chat: String, _ title: String, minutes: Double? = nil) -> PRBuilder {
      PRBuilder(
        sessionID: Self.supervisorID, chatID: chat, sessionTitle: "Shop supervisor", chatTitle: title,
        finishedAt: minutes.map { now.addingTimeInterval(-60 * $0) })
    }
    sessions = sessions.filter { ["basket", "export", "tax-rate"].contains($0.id) }.map {
      var s = $0
      (s.isOpenedOutside, s.sameCode, s.chatCount, s.workingChatCount) = (true, nil, 0, 0)
      switch s.id {
      case "basket":
        s.prBuilder = builder(Self.buildingChatID, "basket")
        (s.attention.statusPhrase, s.attention.progressLabel) = ("checking 1/2", "checking 1/2")
      case "export": s.prBuilder = builder("c-export", "exports", minutes: 12)
      default: s.prBuilder = builder("c-rate", "tax", minutes: 20)
      }
      if s.attention.kind == .merge { s.attention.sentence = "1 check passed" }
      return s
    }
    if let basket = sessions.first(where: { $0.id == "basket" }) {
      // Older ones of the same chat, already merged.
      sessions += [(601, "Show the basket on a phone"), (612, "Keep the basket for a week")].map { number, title in
        var s = basket
        (s.id, s.prNumber, s.title, s.attention.kind) = ("merged-\(number)", number, title, .done)
        (s.displayLabel, s.isPROpen, s.hasActiveChat) = ("✓ merged", false, false)
        return s
      }
    }
    var supervisor = Session(
      id: Self.supervisorID, title: "Shop supervisor", repoID: first.repoID, repoDisplayName: first.repoDisplayName,
      repoOriginURL: first.repoOriginURL, organizationID: first.organizationID, daemonID: first.daemonID, branchName: "acm/supervisor",
      baseBranch: "main", agentName: "claude", hasActiveChat: true, chatCount: 3, workingChatCount: 1,
      attention: Attention(kind: .inProgress, since: now, statusPhrase: "working"), createdAt: now.addingTimeInterval(-9000),
      updatedAt: now.addingTimeInterval(-60))
    supervisor.isPROpen = false
    sessions.append(supervisor)
    chats[supervisor.id] = [("c-export", "exports"), ("c-rate", "tax"), (Self.buildingChatID, "basket")].enumerated().map { at, chat in
      Chat(
        id: chat.0, sessionID: supervisor.id, title: chat.1, agentName: "claude", status: chat.0 == Self.buildingChatID ? .working : .idle,
        createdAt: now.addingTimeInterval(-900 + Double(at) * 60))
    }
    transcripts[Self.buildingChatID] = Transcript(messages: [
      ChatMessage(id: 0, role: .user, text: "Round the totals in the basket."),
      ChatMessage(id: 1, role: .assistant, text: "The pull request is up. I watch its checks."),
    ])
    if let place = sessions.first.map(MergePlace.init(of:)) {
      mergeOrders[place.id] = MergeOrderReading(
        order: MergeOrder(groups: [
          .init(
            kind: .independent,
            items: sessions.filter { $0.attention.kind == .merge }.map {
              MergeOrder.Item(sessionID: $0.id, prNumber: $0.prNumber ?? 0, headSHA: $0.prHeadSHA)
            })
        ]))
    }
  }
}
