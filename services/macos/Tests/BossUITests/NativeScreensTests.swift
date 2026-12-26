import Foundation
import Testing

@testable import BossApp
@testable import BossUI

/// The parity guard (scripts/guards/feature-surfaces.mjs) resolves feature files' `macos:` names
/// against native-screens.json, so the manifest must list exactly the screens the app draws.
@Suite struct NativeScreensTests {
  @Test func manifestMatchesTheScreens() throws {
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("native-screens.json")
    let committed = try String(contentsOf: url, encoding: .utf8)
    #expect(committed == NativeScreen.manifest, "run `make macos-screens` to regenerate native-screens.json")
  }

  @Test func idsAreUniqueSlugs() {
    let ids = NativeScreen.allCases.map(\.rawValue)
    #expect(Set(ids).count == ids.count)
    #expect(ids.allSatisfy { $0.range(of: "^[a-z][a-z0-9-]*$", options: .regularExpression) != nil })
  }
}
