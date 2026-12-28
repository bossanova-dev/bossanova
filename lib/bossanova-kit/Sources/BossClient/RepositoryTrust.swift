import BossCore

/// Whether this computer trusts a repository's own configuration. Only someone at the computer
/// changes it: the cloud has no call for it, so a signed-in app asks its own bossd.
public protocol RepositoryTrust: Sendable {
  /// Nil when this computer does not have the repository.
  func isTrusted(repositoryID: String) async throws -> Bool?
  func setTrusted(repositoryID: String, _ isTrusted: Bool) async throws
  /// The agents that will not work in this computer's own copy of a repository until it is trusted.
  /// None for a copy on another computer.
  func agentsWantingTrust(repoID: String) async throws -> Set<String>
}

public enum AgentTrust {
  /// Antigravity and Grok refuse to start, and Claude Code stops at a question no chat can answer.
  /// The others start and leave the repository's own settings alone.
  public static let wanting: Set<String> = ["antigravity", "claude", "grok"]
}

extension UnconfiguredBackend: RepositoryTrust {
  public func isTrusted(repositoryID: String) async throws -> Bool? { throw Self.error }
  public func setTrusted(repositoryID: String, _ isTrusted: Bool) async throws { throw Self.error }
  public func agentsWantingTrust(repoID: String) async throws -> Set<String> { throw Self.error }
}

extension FakeBackend: RepositoryTrust {
  public func isTrusted(repositoryID: String) async throws -> Bool? { try read { $0.trustedRepositories.contains(repositoryID) } }
  public func setTrusted(repositoryID: String, _ isTrusted: Bool) async throws {
    try mutate { w in
      if isTrusted { w.trustedRepositories.insert(repositoryID) } else { w.trustedRepositories.remove(repositoryID) }
    }
  }
  public func agentsWantingTrust(repoID: String) async throws -> Set<String> {
    try read { w in
      let repo = w.repositories.first { $0.machineRepoIDs.values.contains(repoID) }
      return repo.map { !w.trustedRepositories.contains($0.id) } == true ? AgentTrust.wanting : []
    }
  }
}
