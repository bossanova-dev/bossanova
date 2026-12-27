import BossCore

extension FakeBackend {
  public func accountDeletion() async throws -> AccountDeletion { try read(\.accountDeletion) }

  public func deleteAccount(email: String) async throws {
    record("deleteAccount \(email)")
    if let error = try read(\.accountDeletionError) { throw error }
  }
}

extension AccountDeletion {
  static let preview = AccountDeletion(
    email: "dave@example.com", leaving: [Team(id: "org-acme", name: "Acme")], deleting: [Team(id: "org-solo", name: "Side projects")], hasPlan: true)
}
