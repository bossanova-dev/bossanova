import BossCore
import Testing

@testable import BossDaemon

@Suite struct ProofLinkMintTests {
  var session: Session {
    var s = Session(id: "s", title: "t", repoOriginURL: "https://github.com/acme/web", prNumber: 12)
    s.prProofHeadSHA = "newer"
    return s
  }

  /// A hosted upload is recorded as the web app's review route; it is minted, for that page's head.
  @Test func theSessionsOwnReviewRouteIsMintedForThePagesHead() throws {
    let page = "https://app.bossanova.dev/review/acme/web/12?head=recorded#k=\(String(repeating: "A", count: 43))"
    let req = try #require(LocalDaemonBackend.mintRequest(page: page, head: "recorded", session))
    #expect(req.headSha == "recorded")
    #expect(req.repoOriginURL == "https://github.com/acme/web")
  }

  /// A page the daemon published to its own bucket opens as it is.
  @Test func aPageInTheDaemonsBucketIsNotMinted() {
    #expect(LocalDaemonBackend.mintRequest(page: "https://proof.acme.dev/acme/web/12/abc/index.html", head: "abc", session) == nil)
  }
}
