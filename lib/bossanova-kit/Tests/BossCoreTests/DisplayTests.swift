import Foundation
import Testing

@testable import BossCore

@Suite struct DisplayTests {
  @Test func propertiesKeepTheCatalogueOrderAndIgnoreUnknownIds() {
    #expect(RowProperty.parse(["updated", "from-a-newer-web", "repository"]) == [.repository, .updated])
    #expect(RowProperty.toggle(RowProperty.defaults, .confidence, on: true).first { $0 == .confidence } != nil)
    #expect(!RowProperty.toggle(RowProperty.defaults, .labels, on: false).contains(.labels))
    // The web's default card shows everything but confidence.
    #expect(RowProperty.defaults == RowProperty.allCases.filter { $0 != .confidence })
  }

  @Test func theReferenceDropsTheRepositoryWhenItIsHidden() {
    let s = Session(id: "s", title: "t", repoDisplayName: "api", prNumber: 12)
    #expect(s.reference(showingRepository: true) == "api #12")
    #expect(s.reference(showingRepository: false) == "#12")
    #expect(Session(id: "s", title: "t", repoDisplayName: "api").reference(showingRepository: false) == "")
  }
}
