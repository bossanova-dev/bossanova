import Foundation
import Testing

@testable import BossCore

@Suite struct OutcomeTests {
  @Test func onlyCredentialFreeHTTPSLinksOpen() {
    #expect(httpsURL("https://linear.app/acme/issue/ACME-1")?.host == "linear.app")
    for unsafe in [
      "http://github.com/acme/web/pull/1", "file:///Applications/Calculator.app", "smb://host/share",
      "x-other-app://open?thing", "https://user:pass@github.com/acme", "https://user@github.com/acme", "https:///x",
      "not a url", "",
    ] {
      #expect(httpsURL(unsafe) == nil, "\(unsafe) opened")
    }
    #expect(httpsURL(nil) == nil)
  }

  @Test func agentProseLinksOpenOnlyAsTheWebAllows() {
    for safe in ["https://github.com/acme/web/pull/1", "http://localhost:3000/", "mailto:dev@acme.dev"] {
      #expect(isSafeProseLink(URL(string: safe)!), "\(safe) refused")
    }
    for unsafe in ["file:///Applications/Calculator.app", "smb://host/share", "x-man-page://ls", "https://u:p@github.com", "javascript:alert(1)"] {
      #expect(!isSafeProseLink(URL(string: unsafe)!), "\(unsafe) opened")
    }
  }

  @Test func sessionLinksAreFiltered() {
    var s = Session(id: "s", title: "", prURL: "javascript:alert(1)", trackerURL: "https://linear.app/t/1")
    s.serviceLinks = [
      ServiceLink(label: "web", url: "https://s.example.dev"), ServiceLink(label: " ", url: "https://x.dev"),
      ServiceLink(label: "local", url: "http://localhost:3000"),
    ]
    #expect(s.prLink == nil)
    #expect(s.trackerLink?.absoluteString == "https://linear.app/t/1")
    #expect(s.safeServiceLinks.map { $0.label } == ["web"])
  }

  @Test func sendOutcomesReadLikeTheWeb() {
    #expect(SendOutcome(delivered: true, deliveryState: 1, noticeText: "") == .delivered)
    #expect(SendOutcome(delivered: false, deliveryState: 3, noticeText: "ignored").notice == SendOutcome.unconfirmedText)
    #expect(SendOutcome(delivered: false, deliveryState: 0, noticeText: "Switched to work") == .handled("Switched to work"))
    #expect(SendOutcome(delivered: false, deliveryState: 0, noticeText: "").notice == "The agent did not take the message.")
    #expect(SendOutcome.delivered.notice == nil)
  }

  @Test func mergeOutcomesNameTheRefusalOrTheTicket() {
    #expect(MergeOutcome(pr: 12, isMerged: true, trackerWrites: "ok").text == "Merged PR #12")
    #expect(
      MergeOutcome(pr: 12, isMerged: true, trackerWrites: "permanent", trackerTicket: "BOS-1").text
        == "Merged PR #12, but its ticket BOS-1 could not be moved")
    #expect(MergeOutcome(pr: 12, isMerged: true, trackerWrites: "failed").text == "Merged PR #12; its ticket was not updated")
    #expect(
      MergeOutcome(pr: 12, isMerged: false, refusal: "head-moved").text
        == "PR #12 changed since you opened it, so nothing was merged")
    #expect(
      MergeOutcome(pr: 12, isMerged: false, refusal: "pr-unreadable", refusalDetail: "gh: HTTP 401").text
        == "Couldn't merge PR #12: the PR could not be read (gh: HTTP 401)")
    #expect(MergeOutcome(pr: nil, isMerged: false, refusal: "new-code").text == "Couldn't merge the PR: nothing was merged")
  }

  @Test func aReviewParkApprovesAndWaivesWhateverAChatIsDoing() {
    var s = Session(id: "s", title: "", prNumber: 7, prHeadSHA: "abc")
    s.attention = Attention(kind: .question)
    s.verifyParkKind = .review
    s.verifyParkCodes = ["migration"]
    #expect(MergeRequest(s) == MergeRequest(sessionID: "s", pr: 7, expectedHeadSHA: "abc", shouldApprove: true, waives: ["migration"]))
    // A server that predates verify_park carries the park in the attention.
    var old = Session(id: "o", title: "", prHeadSHA: "def")
    old.attention = Attention(kind: .review)
    #expect(MergeRequest(old).shouldApprove)
  }
}

@Suite struct ProofHostingTests {
  @Test func aDaemonsOwnBucketWinsElseItFollowsTheOrganization() {
    let on = ProofHosting(isEnabled: true, isLinkSharingEnabled: false)
    let off = ProofHosting(isEnabled: false, isLinkSharingEnabled: false)
    #expect(ProofHosting.publishing(ownBucket: true, hosting: off, isOnline: true) == "Publishing to its own bucket")
    #expect(ProofHosting.publishing(ownBucket: false, hosting: on, isOnline: true) == "Publishing to Bossanova hosting")
    #expect(ProofHosting.publishing(ownBucket: false, hosting: off, isOnline: true) == "Not publishing")
    // Until both reads answer, the row says only whether the daemon is up.
    #expect(ProofHosting.publishing(ownBucket: nil, hosting: on, isOnline: false) == "Offline")
    #expect(ProofHosting.publishing(ownBucket: false, hosting: nil, isOnline: true) == "Online")
  }
}

@Suite struct ProofLinkTests {
  func session(_ proofURL: String) -> Session {
    var s = Session(id: "s", title: "t", repoOriginURL: "git@github.com:Acme/Web.git", prNumber: 42)
    s.prProofURL = proofURL
    return s
  }

  @Test func onlyTheSessionsOwnReviewAddressIsMinted() {
    #expect(ProofLink.isHostedReview("https://app.bossanova.dev/review/acme/web/42#k=x", of: session("")))
    #expect(!ProofLink.isHostedReview("https://app.bossanova.dev/review/acme/web/43", of: session("")))
    #expect(!ProofLink.isHostedReview("https://app.bossanova.dev/review/other/web/42", of: session("")))
    #expect(!ProofLink.isHostedReview("https://proofs.acme.dev/web/42/index.html", of: session("")))
  }

  @Test func thePageIsThePRsProofElseTheAttentions() {
    var s = session("")
    #expect(ProofLink.href(s) == nil)
    s.attention.proofURL = "https://a.dev/p"
    #expect(ProofLink.href(s) == "https://a.dev/p")
    s.prProofURL = "https://b.dev/p"
    #expect(ProofLink.href(s) == "https://b.dev/p")
  }

  @Test func thePageKeyCarriesOverOnlyWhenWellFormed() {
    let key = "#k=" + String(repeating: "A", count: 43)
    #expect(ProofLink.keyFragment("https://x.dev/review/a/b/1" + key) == key)
    #expect(ProofLink.keyFragment("https://x.dev/r#k=short") == "")
    #expect(ProofLink.with(fragment: key, URL(string: "https://p.dev/v?t=1#old")!).absoluteString == "https://p.dev/v?t=1" + key)
  }

  @Test func onlyTheSessionsOwnReviewAddressWithoutAWellFormedKeyIsMissingIt() {
    let review = "https://app.bossanova.dev/review/acme/web/42"
    #expect(ProofLink.isMissingKey(session(review)))
    #expect(ProofLink.isMissingKey(session(review + "#k=short")))
    #expect(!ProofLink.isMissingKey(session(review + "#k=" + String(repeating: "A", count: 43))))
    #expect(!ProofLink.isMissingKey(session("https://proofs.acme.dev/web/42/index.html")))
    #expect(!ProofLink.isMissingKey(session("")))
  }
}
