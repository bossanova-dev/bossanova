import BossCore
import Foundation
import Testing

@testable import BossClient

/// Views saved on this Mac while signed out move into the account once it is signed in.
@Suite struct LocalSavedViewsTests {
  @Test("Every tab keeps the place it was put in, built-in views too, and the rest follow @web-dashboard.AC560502") func viewsKeepTheOrderTheyWerePutInAndALaterOneFollowsThem() throws {
    let local = LocalSavedViews(defaults: try #require(UserDefaults(suiteName: "local-views-\(UUID().uuidString)")))
    let ids = ["b", "a", "c"].map { local.add(name: $0, description: "", filter: FacetFilter()).id }
    let builtins = BuiltinView.allCases.map(\.target)
    let tab = { "view:\(ids[$0])" }
    #expect(local.ordered.tabTargets == builtins + [tab(1), tab(0), tab(2)], "by name until one is moved")
    local.reorder([tab(2), "builtin:needs", tab(0), "builtin:all", tab(1)])
    let later = local.add(name: "0 later", description: "", filter: FacetFilter())
    #expect(local.ordered.tabTargets == [tab(2), "builtin:needs", tab(0), "builtin:all", tab(1), "builtin:working", later.target])
  }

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
