import BossCore
import BossProto

extension CloudBackend {
  public func accountDeletion() async throws -> AccountDeletion {
    let r = try call(await client.getUserDeletion(request: .init(), headers: [:]))
    return AccountDeletion(
      email: r.accountEmail,
      needingOwner: r.needingOwner.map(AccountDeletion.Team.init), leaving: r.leaving.map(AccountDeletion.Team.init),
      deleting: r.deleting.map(AccountDeletion.Team.init), hasPlan: r.hasPlan_p, losingPlan: r.losingPlan.map(AccountDeletion.Team.init))
  }

  public func deleteAccount(email: String) async throws {
    var req = Bossanova_V1_DeleteUserRequest()
    req.confirmation = email
    _ = try call(await client.deleteUser(request: req, headers: [:]))
  }
}

extension AccountDeletion.Team {
  init(_ o: Bossanova_V1_UserDeletionOrganization) { self.init(id: o.id, name: o.name) }
}
