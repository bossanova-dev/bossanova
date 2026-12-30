import BossClient
import BossCore
import BossProto

/// This Mac's offers over bossd's socket.
extension LocalDaemonBackend {
  public func setLookAfter(_ repo: Repository, machineID: String, _ value: LookAfter) async throws {
    try await updateRepo(repo) { $0.lookAfterPrs = .init(value) }
  }

  public func changeMergeRules(_ repo: Repository, machineID: String, _ change: MergeRuleChange) async throws {
    try await updateRepo(repo) { $0.mergeRuleChange = .init(change) }
  }

  private func id(_ repo: Repository) -> String { repo.machineRepoIDs[Self.machineID] ?? repo.machineRepoIDs.values.first ?? "" }

  private func updateRepo(_ repo: Repository, _ fill: (inout Bossanova_V1_UpdateRepoRequest) -> Void) async throws {
    var req = Bossanova_V1_UpdateRepoRequest()
    req.id = id(repo)
    fill(&req)
    _ = try call(await client.updateRepo(request: req, headers: [:]))
  }

  public func waitingPullRequests(_ repo: Repository, machineID: String) async throws -> [PullRequestOption] {
    var req = Bossanova_V1_ListRepoPRsRequest()
    (req.repoID, req.query.ownerFilter) = (id(repo), .waiting)
    return try call(await client.listRepoPrs(request: req, headers: [:])).pullRequests.map(PullRequestOption.init)
  }

  public func answerPlanLeft(machineID: String, accountID: String, tickets: [PlanLeft.Ticket]) async throws {
    var req = Bossanova_V1_UpdateAgentAccountRequest()
    (req.id, req.planLeftAnswer) = (accountID, .init(tickets))
    _ = try call(await client.updateAgentAccount(request: req, headers: [:]))
  }
}
