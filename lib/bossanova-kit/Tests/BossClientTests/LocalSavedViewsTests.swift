import BossCore
import Foundation
import Testing

@testable import BossClient

/// Views saved on this Mac while signed out move into the account once it is signed in.
@Suite struct LocalSavedViewsTests {
  @Test func signingInMovesTheLocalViewsIntoTheAccountOnce() async throws {
    let defaults = try #require(UserDefaults(suiteName: "local-views-\(UUID().uuidString)"))
    let local = LocalSavedViews(defaults: defaults)
    var needs = FacetFilter()
    needs.toggle(.status, "needs")
    _ = local.add(name: "Needs me", description: "", filter: needs)
    _ = local.add(name: "Already there", description: "", filter: FacetFilter())
    let account = FakeBackend(FakeBackend.World())
    _ = try await account.createSavedView(
      name: "Already there", description: "", filter: FacetFilter(), display: ViewDisplayOptions())

    await local.moveAll(to: account)

    let names = try await account.savedViews().map(\.name)
    #expect(names.sorted() == ["Already there", "Needs me"], "the one already there is not saved twice")
    #expect(local.list().isEmpty, "the local copies are gone once the account has them")
  }
}
