import BossCore
import Foundation

extension FakeBackend.World {
  /// The offers over the sessions: pull requests another tool opened, and a weekly limit that would
  /// lose a part. With them the repository's settings, with rules and a suggested one.
  public mutating func makeOffers(now: Date) {
    guard let machine = machines.first, let at = repositories.firstIndex(where: { $0.machineRepoIDs[machine.id] != nil }) else { return }
    repositories[at].lookAfter = [machine.id: LookAfter(waitingCount: 3)]
    repositories[at].suggestingMachineIDs = [machine.id]
    waitingPullRequests = [
      PullRequestOption(number: 671, title: "Show the delivery date in the basket", branch: "delivery-date"),
      PullRequestOption(number: 673, title: "Fix rounding on refunds", branch: "refund-rounding"),
      PullRequestOption(number: 676, title: "Load product pictures later", branch: "lazy-pictures"),
    ]
    var account = AgentAccountInfo(id: "left", provider: "claude", label: "Claude Max", tier: "max")
    account.planLeft = PlanLeft(
      resetsAt: now.addingTimeInterval(8 * 3600), usedShare: 0.59, keptShare: 0.15,
      tickets: [
        .init(ticketID: "ACM-231", repoID: "web", repoName: "web", title: "Remember the last used address", share: 0.08),
        .init(ticketID: "ACM-228", repoID: "web", repoName: "web", title: "Sort orders by date", share: 0.06),
        .init(ticketID: "ACM-240", repoID: "web", repoName: "web", title: "Move search to its own service", share: 0.31, state: .tooBig),
      ])
    agentAccounts[machine.id, default: []].append(account)
    let day = 86400.0
    let titles = ["Cover refunds", "Test empty baskets", "Speed up the order tests", "Remove a flaky test"]
    var merged: [MergeRules.MergedPR] = []
    for n in 0..<20 {
      let number = 668 - 3 * n
      merged.append(
        .init(number: number, title: titles[n % 4], url: "https://github.com/acme/web/pull/\(number)", mergedAt: now.addingTimeInterval(-Double(n + 1) * day)))
    }
    var settings = RepoSettings(displayName: repositories[at].displayName, mergeStrategy: .squash, canAutoRepair: true, isTrusted: true)
    settings.lookAfter = LookAfter(choice: .all)
    settings.mergeRules = MergeRules(
      rules: [
        .init(id: "docs", name: "Docs changes", level: "high", paths: ["docs/**"], sinceDate: "2026-06-02", mergedCount: 14),
        .init(
          id: "copy", name: "Wording changes", level: "high", paths: ["src/copy/**"], sinceDate: "2026-05-11", mergedCount: 6,
          pausedAt: now.addingTimeInterval(-3 * day), revertedPR: 652),
      ],
      alwaysAskPaths: ["billing/**", "src/auth/**"],
      suggestion: .init(
        id: "s", name: "Test changes", paths: ["test/**"],
        mergedPRs: merged))
    for repo in repositories {
      settings.displayName = repo.displayName
      repoSettings[repo.id] = settings
    }
    var here = machineSettings[machine.id] ?? FakeBackend.defaultMachineSettings(for: machine.id, in: self)
    here.planLeft = PlanLeftSettings()
    machineSettings[machine.id] = here
  }
}
