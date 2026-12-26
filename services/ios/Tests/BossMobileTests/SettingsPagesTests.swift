import BossClient
import BossCore
import Testing

@testable import BossMobile

/// Billing and webhooks answer to owners only, so a member is never sent to a page that refuses.
@Test @MainActor func membersSeeNeitherWebhooksNorBilling() throws {
  let world = FakeBackend.design.world
  let org = try #require(world.organizations.first)
  var member = org
  member.isOwner = false
  var owner = org
  owner.isOwner = true
  #expect(SettingsPages.organization(member).map(\.label).contains("Billing") == false)
  #expect(SettingsPages.organization(member).map(\.label).contains("Webhooks") == false)
  #expect(SettingsPages.organization(owner).map(\.label).suffix(1) == ["Billing"])
}
