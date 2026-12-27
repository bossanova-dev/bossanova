import BossClient
import BossCore
import BossProto

extension LocalDaemonBackend: RepositoryTrust {
  public func isTrusted(repositoryID: String) async throws -> Bool? { try await ownRepo(repositoryID)?.isTrusted }

  public func setTrusted(repositoryID: String, _ isTrusted: Bool) async throws {
    guard let repo = try await ownRepo(repositoryID) else { throw BackendError(.notFound, "This Mac doesn’t have that repository") }
    var req = Bossanova_V1_UpdateRepoRequest()
    req.id = repo.id
    req.isTrusted = isTrusted
    _ = try call(await client.updateRepo(request: req, headers: [:]))
  }

  func ownRepo(_ repositoryID: String) async throws -> Bossanova_V1_Repo? {
    try call(await client.listRepos(request: .init(), headers: [:])).repos.first { Repository($0, machineID: Self.machineID).id == repositoryID }
  }
}
