import Foundation
import Testing

@testable import BossCore

/// Runs the shared cases the web's and Go's parity tests also run.
@Suite struct AskKindsTests {
  struct Table: Decodable {
    struct Kind: Decodable, Equatable {
      var label: String
      var token: String
      var shape: String
    }
    struct Case: Decodable, Sendable {
      var name: String
      var facts: AskFacts
      var primary: AskAction
      var secondary: [AskAction]
    }
    var kinds: [String: Kind]
    var actionLabels: [String: String]
    var cases: [Case]
  }

  static func table() throws -> Table {
    var url = URL(fileURLWithPath: #filePath)
    // AskKindsTests.swift -> BossCoreTests -> Tests -> bossanova-kit -> lib
    for _ in 0..<4 { url.deleteLastPathComponent() }
    url.append(path: "bossalib/attention/testdata/ask_table.json")
    return try JSONDecoder().decode(Table.self, from: Data(contentsOf: url))
  }

  @Test func kindsMatchTheSharedTable() throws {
    let want = try Self.table().kinds
    let got = Dictionary(
      uniqueKeysWithValues: AskKind.allCases.map {
        ($0.rawValue, Table.Kind(label: $0.label, token: $0.token, shape: $0.shape))
      })
    #expect(got == want)
  }

  @Test func actionLabelsMatchTheSharedTable() throws {
    let got = Dictionary(uniqueKeysWithValues: AskAction.allCases.map { ($0.rawValue, $0.label) })
    #expect(try got == Self.table().actionLabels)
  }

  @Test("every case plans as the shared table says @sessions.AC568002") func everyCasePlansAsTheSharedTableSays() throws {
    let cases = try Self.table().cases
    #expect(!cases.isEmpty)
    for c in cases {
      let plan = AskPlan(c.facts)
      #expect(plan.primary == c.primary, "\(c.name)")
      #expect(plan.secondary == c.secondary, "\(c.name)")
    }
  }
}
