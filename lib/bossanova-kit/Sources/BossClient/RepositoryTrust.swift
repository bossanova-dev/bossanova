import BossCore

/// Whether this computer trusts a repository's own configuration. Only someone at the computer
/// changes it: the cloud has no call for it, so a signed-in app asks its own bossd.
public protocol RepositoryTrust: Sendable {
  /// Nil when this computer does not have the repository.
  func isTrusted(repositoryID: String) async throws -> Bool?
  func setTrusted(repositoryID: String, _ isTrusted: Bool) async throws
}

extension UnconfiguredBackend: RepositoryTrust {
  public func isTrusted(repositoryID: String) async throws -> Bool? { throw Self.error }
  public func setTrusted(repositoryID: String, _ isTrusted: Bool) async throws { throw Self.error }
}

extension FakeBackend: RepositoryTrust {
  public func isTrusted(repositoryID: String) async throws -> Bool? { try read { $0.trustedRepositories.contains(repositoryID) } }
  public func setTrusted(repositoryID: String, _ isTrusted: Bool) async throws {
    try mutate { w in
      if isTrusted { w.trustedRepositories.insert(repositoryID) } else { w.trustedRepositories.remove(repositoryID) }
    }
  }
}
