#if canImport(Security)
import Testing

@testable import BossClient

@Suite struct KeychainScopeTests {
  /// An item another build saved makes macOS ask for the login password, so the two never share one.
  @Test("the downloaded app keeps its items apart from other builds @onboarding-auth.AC541201")
  func theDownloadedAppKeepsItsItemsApartFromOtherBuilds() {
    #expect(KeychainScope.service("dev.bossanova.app.cloud", isDownloadedApp: true) == "dev.bossanova.app.cloud.release")
    #expect(KeychainScope.service("dev.bossanova.app.cloud", isDownloadedApp: false) == "dev.bossanova.app.cloud")
  }
}
#endif
