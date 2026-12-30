import BossCore
import BossProto
import Connect
import Foundation

/// What a person answers on an offer: pull requests opened elsewhere, what is left of a weekly
/// limit, and a suggested merge rule.
public protocol OfferBackend: Sendable {
  func setLookAfter(_ repo: Repository, machineID: String, _ value: LookAfter) async throws
  /// The person's own open pull requests that no session ever had.
  func waitingPullRequests(_ repo: Repository, machineID: String) async throws -> [PullRequestOption]
  func changeMergeRules(_ repo: Repository, machineID: String, _ change: MergeRuleChange) async throws
  /// Without tickets it means not this week or, after a yes, that no more start.
  func answerPlanLeft(machineID: String, accountID: String, tickets: [PlanLeft.Ticket]) async throws
}

extension OfferBackend {
  public func setLookAfter(_ repo: Repository, machineID: String, _ value: LookAfter) async throws { throw BackendError.unsupported("This") }
  public func waitingPullRequests(_ repo: Repository, machineID: String) async throws -> [PullRequestOption] {
    throw BackendError.unsupported("Reading pull requests")
  }
  public func changeMergeRules(_ repo: Repository, machineID: String, _ change: MergeRuleChange) async throws {
    throw BackendError.unsupported("Changing merge rules")
  }
  public func answerPlanLeft(machineID: String, accountID: String, tickets: [PlanLeft.Ticket]) async throws { throw BackendError.unsupported("This") }
}

extension CloudBackend {
  public func setLookAfter(_ repo: Repository, machineID: String, _ value: LookAfter) async throws {
    try await updateRepo(repo, machineID) { $0.lookAfterPrs = .init(value) }
  }

  public func changeMergeRules(_ repo: Repository, machineID: String, _ change: MergeRuleChange) async throws {
    try await updateRepo(repo, machineID) { $0.mergeRuleChange = .init(change) }
  }

  private func updateRepo(_ repo: Repository, _ machineID: String, _ fill: (inout Bossanova_V1_ProxyUpdateRepoRequest) -> Void) async throws {
    var req = Bossanova_V1_ProxyUpdateRepoRequest()
    (req.daemonID, req.repoID) = (machineID, repo.machineRepoIDs[machineID] ?? "")
    fill(&req)
    let headers = try await signed(ViewerCommand.updateRepo(req), for: .machine(machineID))
    _ = try call(await client.proxyUpdateRepo(request: req, headers: headers))
  }

  public func waitingPullRequests(_ repo: Repository, machineID: String) async throws -> [PullRequestOption] {
    var req = Bossanova_V1_ProxyListRepoPRsRequest()
    (req.daemonID, req.repoID, req.query.ownerFilter) = (machineID, repo.machineRepoIDs[machineID] ?? "", .waiting)
    return try call(await client.proxyListRepoPrs(request: req, headers: [:])).pullRequests.map(PullRequestOption.init)
  }

  public func answerPlanLeft(machineID: String, accountID: String, tickets: [PlanLeft.Ticket]) async throws {
    var req = Bossanova_V1_ProxyUpdateAgentAccountRequest()
    (req.daemonID, req.id, req.planLeftAnswer) = (machineID, accountID, .init(tickets))
    let (sealed, headers) = try await sealedAndSigned(req, for: .machine(machineID), arm: ViewerCommand.updateAccount)
    _ = try call(await client.proxyUpdateAgentAccount(request: sealed, headers: headers))
  }
}

extension FakeBackend {
  public func setLookAfter(_ repo: Repository, machineID: String, _ value: LookAfter) async throws {
    record("look after \(repo.displayName) \(machineID) \(value.choice.rawValue) \(value.chosenNumbers)")
    try mutate { w in
      guard let i = w.repositories.firstIndex(where: { $0.id == repo.id }) else { return }
      w.repositories[i].lookAfter[machineID] = value
    }
  }

  public func waitingPullRequests(_ repo: Repository, machineID: String) async throws -> [PullRequestOption] {
    try read(\.waitingPullRequests)
  }

  public func changeMergeRules(_ repo: Repository, machineID: String, _ change: MergeRuleChange) async throws {
    record("rules \(repo.displayName) \(machineID) \(change)")
    try mutate { w in
      guard let i = w.repositories.firstIndex(where: { $0.id == repo.id }) else { return }
      w.repositories[i].suggestingMachineIDs.remove(machineID)
    }
  }

  public func answerPlanLeft(machineID: String, accountID: String, tickets: [PlanLeft.Ticket]) async throws {
    record("plan left \(machineID) \(accountID) \(tickets.map(\.ticketID))")
    try mutate { w in
      guard let i = w.agentAccounts[machineID]?.firstIndex(where: { $0.id == accountID }) else { return }
      if tickets.isEmpty, w.agentAccounts[machineID]?[i].planLeft?.isAccepted != true {
        w.agentAccounts[machineID]?[i].planLeft = nil
      } else {
        w.agentAccounts[machineID]?[i].planLeft?.isAccepted = true
        w.agentAccounts[machineID]?[i].planLeft?.tickets = tickets.enumerated().map { n, ticket in
          var t = ticket
          t.state = n < 2 ? .building : .waiting
          return t
        }
      }
    }
  }
}

extension LookAfter {
  public init(_ p: Bossanova_V1_LookAfterPRs) {
    let choice: Choice =
      switch p.choice {
      case .all: .all
      case .chosen: .chosen
      case .none: .none
      default: .unanswered
      }
    self.init(
      choice: choice, chosenNumbers: p.chosenPrNumbers.map(Int.init), shouldFix: p.shouldFix, shouldReview: p.shouldReview,
      includesDrafts: p.shouldIncludeDrafts, reviewsTeammates: p.shouldReviewTeammates, waitingCount: Int(p.waitingCount))
  }
}

extension Bossanova_V1_LookAfterPRs {
  public init(_ v: LookAfter) {
    self.init()
    choice =
      switch v.choice {
      case .all: .all
      case .chosen: .chosen
      case .none: .none
      case .unanswered: .unspecified
      }
    chosenPrNumbers = v.chosenNumbers.map(Int32.init(clamping:))
    (shouldFix, shouldReview, shouldIncludeDrafts, shouldReviewTeammates) = (v.shouldFix, v.shouldReview, v.includesDrafts, v.reviewsTeammates)
  }
}

extension MergeRules {
  public init(_ p: Bossanova_V1_MergeRules) {
    self.init(
      rules: p.rules.map { r in
        Rule(
          id: r.id, name: r.name, level: r.level, area: r.area, paths: r.paths, sinceDate: r.sinceDate,
          mergedCount: r.hasMergedCount ? Int(r.mergedCount) : nil, pausedAt: r.hasPausedAt ? r.pausedAt.dateValue : nil,
          revertedPR: Int(r.revertedPrNumber))
      },
      alwaysAskPaths: p.alwaysAskPaths,
      suggestion: p.hasSuggestion
        ? Suggestion(
          id: p.suggestion.id, name: p.suggestion.name, paths: p.suggestion.paths,
          mergedPRs: p.suggestion.mergedPrs.map {
            MergedPR(number: Int($0.number), title: $0.title, url: $0.url, mergedAt: $0.hasMergedAt ? $0.mergedAt.dateValue : nil)
          }) : nil,
      changeSessionID: p.changeSessionID)
  }
}

extension Bossanova_V1_MergeRuleChange {
  public init(_ change: MergeRuleChange) {
    self.init()
    switch change {
    case .accept(let id): (kind, self.id) = (.accept, id)
    case .dismiss(let id): (kind, self.id) = (.dismiss, id)
    case .remove(let id): (kind, self.id) = (.remove, id)
    case .resume(let id): (kind, self.id) = (.resume, id)
    case .alwaysAsk(let paths): (kind, alwaysAskPaths) = (.alwaysAsk, paths)
    }
  }
}

extension PlanLeft {
  public init(_ p: Bossanova_V1_PlanLeft) {
    self.init(
      resetsAt: p.resetsAt.dateValue, usedShare: p.usedShare, keptShare: p.keptShare,
      tickets: p.tickets.map { t in
        let state: Ticket.State =
          switch t.state {
          case .tooBig: .tooBig
          case .building: .building
          case .paused: .paused
          case .built: .built
          case .failed: .failed
          case .waiting: .waiting
          default: .fits
          }
        return Ticket(
          ticketID: t.ticketID, repoID: t.repoID, repoName: t.repoName, title: t.title, share: t.share, state: state, sessionID: t.sessionID)
      }, isAccepted: p.isAccepted)
  }
}

extension Bossanova_V1_PlanLeftAnswer {
  public init(_ chosen: [PlanLeft.Ticket]) {
    self.init()
    tickets = chosen.map { t in
      var ref = Bossanova_V1_PlanLeftTicketRef()
      (ref.ticketID, ref.repoID) = (t.ticketID, t.repoID)
      return ref
    }
  }
}
