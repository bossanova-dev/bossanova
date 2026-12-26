import BossCore
import Foundation
import Testing

@testable import BossApp
@testable import BossUI

/// The page drawn for a hosted review page this app has no key for.
@Suite struct KeylessReviewPageTests {
  let links = KeylessPage.Links(
    inBrowser: URL(string: "https://app.example/sessions/s/proof")!,
    setUp: URL(string: "https://app.example/settings/security")!,
    pullRequest: URL(string: "https://github.com/acme/web/pull/42")!)

  func session(title: String = "Add <b>bold</b> & more") -> Session {
    var s = Session(id: "s", title: title, repoOriginURL: "git@github.com:acme/web.git", prNumber: 42)
    s.prProofHeadSHA = "0123456789abcdef"
    s.prProofDigest = "sha256:feedfacecafebeef0011"
    s.prAddedLines = 1234
    s.prDeletedLines = 5
    s.prChangedFiles = 3
    return s
  }

  @Test func theNoticeLeadsToTheBrowserItsSetupAndThePullRequest() {
    let html = KeylessPage.html(session(), links: links)
    for href in [
      "https://app.example/sessions/s/proof", "https://app.example/settings/security",
      "https://github.com/acme/web/pull/42", "https://github.com/acme/web/pull/42/files",
    ] {
      #expect(html.contains("href=\"\(href)\""), "links to \(href)")
    }
  }

  @Test func theSessionsWordsCannotBecomeMarkup() {
    let html = KeylessPage.html(session(), links: links)
    #expect(html.contains("<h1>Add &lt;b&gt;bold&lt;/b&gt; &amp; more</h1>"))
    #expect(!html.contains("<b>bold</b>"))
  }

  @Test func theHeaderCarriesTheSizeHeadAndProof() {
    let html = KeylessPage.html(session(), links: links)
    #expect(html.contains("+1,234"))
    #expect(html.contains("3 files"))
    #expect(html.contains("<code class=\"sha\">0123456</code>"))
    #expect(html.contains("Head <code>0123456789ab</code>, proof <code>sha256:feedfacecafe</code>"))
  }

  @Test func withoutAPullRequestLinkThePageLinksNoPullRequest() {
    var bare = links
    bare.pullRequest = nil
    let html = KeylessPage.html(session(title: ""), links: bare)
    #expect(!html.contains("github.com"))
    #expect(html.contains("<h1><span>acme/web #42</span></h1>"))
  }

  @Test func theSizeSquaresSplitAsTheHostedPageSplitsThem() {
    #expect(KeylessPage.sizeBlocks(adds: 3, dels: 2) == ["a", "a", "a", "d", "d"])
    #expect(KeylessPage.sizeBlocks(adds: 0, dels: 0) == ["", "", "", "", ""])
    #expect(KeylessPage.sizeBlocks(adds: 1, dels: 9) == ["", "", "", "", ""].enumerated().map { $0.offset < 4 ? "d" : "" })
  }
}
