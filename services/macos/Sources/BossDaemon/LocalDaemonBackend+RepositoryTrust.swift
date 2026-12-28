import BossClient
import BossCore
import BossProto
import Foundation

extension LocalDaemonBackend: RepositoryTrust {
  public func isTrusted(repositoryID: String) async throws -> Bool? { try await ownRepo(repositoryID)?.isTrusted }

  public func setTrusted(repositoryID: String, _ isTrusted: Bool) async throws {
    guard let repo = try await ownRepo(repositoryID) else { throw BackendError(.notFound, "This Mac doesn’t have that repository") }
    var req = Bossanova_V1_UpdateRepoRequest()
    req.id = repo.id
    req.isTrusted = isTrusted
    _ = try call(await client.updateRepo(request: req, headers: [:]))
  }

  public func agentsWantingTrust(repoID: String) async throws -> Set<String> {
    let repos = try call(await client.listRepos(request: .init(), headers: [:])).repos
    guard let repo = repos.first(where: { $0.id == repoID }), !repo.isTrusted else { return [] }
    return ClaudeTrust.covers(repo.localPath) ? AgentTrust.wanting.subtracting(["claude"]) : AgentTrust.wanting
  }

  func ownRepo(_ repositoryID: String) async throws -> Bossanova_V1_Repo? {
    try call(await client.listRepos(request: .init(), headers: [:])).repos.first { Repository($0, machineID: Self.machineID).id == repositoryID }
  }
}

/// The folders the person has told Claude Code, in its own terminal, that they trust.
enum ClaudeTrust {
  /// Whether Claude starts in `path` without asking. A trusted folder covers those inside it.
  static func covers(_ path: String, home: URL = FileManager.default.homeDirectoryForCurrentUser) -> Bool {
    guard let data = try? Data(contentsOf: home.appending(path: ".claude.json")),
      let projects = (try? JSONSerialization.jsonObject(with: data) as? [String: Any])?["projects"] as? [String: Any]
    else { return false }
    var folder = URL(fileURLWithPath: path).standardizedFileURL
    while folder.path.count > 1 {
      if (projects[folder.path] as? [String: Any])?["hasTrustDialogAccepted"] as? Bool == true { return true }
      folder.deleteLastPathComponent()
    }
    return false
  }
}
