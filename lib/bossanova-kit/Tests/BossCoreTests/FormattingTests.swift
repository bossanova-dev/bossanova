import Foundation
import Testing

@testable import BossCore

@Suite struct FormattingTests {
  let now = Date(timeIntervalSince1970: 1_000_000)

  static let ladder: [(Double, String)] = [
    (30, "now"), (59, "now"), (60, "1m"), (3599, "59m"), (3600, "1h"), (86399, "23h"),
    (86400, "1d"), (13 * 86400, "13d"), (14 * 86400, "2w"), (40 * 86400, "5w"),
  ]

  @Test func rowAgeLadder() {
    for (seconds, expected) in Self.ladder {
      #expect(RelativeTime.rowAge(now.addingTimeInterval(-seconds), now: now) == expected, "\(seconds)s")
    }
  }

  @Test func updatedLine() {
    #expect(RelativeTime.updated(now.addingTimeInterval(-10), now: now) == "Updated just now")
    #expect(RelativeTime.updated(now.addingTimeInterval(-7200), now: now) == "Updated 2h ago")
    #expect(RelativeTime.updated(nil, now: now) == "")
  }

  @Test func referenceAndTitle() {
    let s = Session(id: "1", title: "BOS-12: Fix it", repoDisplayName: "web", prNumber: 7, trackerID: "BOS-12")
    #expect(s.reference == "web #7")
    #expect(s.displayTitle == "Fix it")
    #expect(Session(id: "2", title: "Plain", repoDisplayName: "api").reference == "api")
  }

  @Test func pillFallsBackWhenTheServerSendsNoPhrase() {
    var s = Session(id: "1", title: "t", attention: Attention(kind: .question))
    #expect(s.status == SessionStatus(text: "? question", intent: .warning))
    s.attention = Attention(kind: .merge, statusPhrase: "✓ merge now")
    #expect(s.status == SessionStatus(text: "✓ merge now", intent: .success))
    s.attention = Attention(kind: .merge, isUnverified: true)
    #expect(s.status == SessionStatus(text: "✓ ready", intent: .success))
    s.attention = Attention(kind: .merge)
    #expect(s.status == SessionStatus(text: "✓ merge", intent: .success))
  }

  @Test func inProgressReadsItsLabelNotTheServedIntent() {
    let attention = Attention(kind: .inProgress, progressLabel: "building", statusPhrase: "building")
    let s = Session(id: "1", title: "t", displayLabel: "building", displayIntent: .muted, attention: attention)
    #expect(s.status == SessionStatus(text: "building", intent: .success, spinner: true))
    var waiting = s
    waiting.attention.statusPhrase = "queued"
    #expect(waiting.status == SessionStatus(text: "queued", intent: .info, spinner: true))
    waiting.attention.statusPhrase = "draft PR"
    #expect(waiting.status == SessionStatus(text: "draft PR", intent: .warning))
  }

  @Test func mergingAndDoneShowTheDisplayStatus() {
    let s = Session(
      id: "1", title: "t", displayLabel: "merging", displayIntent: .info, displaySpinner: true,
      attention: Attention(kind: .merge, statusPhrase: "✓ merge"))
    #expect(s.status == SessionStatus(text: "merging", intent: .info, spinner: true))
  }

  @Test func aWorkingChatSpinsAnIdlePill() {
    var s = Session(id: "1", title: "t", attention: Attention(kind: .review))
    s.hasActiveChat = true
    #expect(s.status == SessionStatus(text: "waiting for you", intent: .warning, spinner: true))
  }

  @Test func opensOnTheReviewPageWhereItAppliesUnlessAnAnswerIsWaiting() {
    var s = Session(id: "1", title: "t", prNumber: 7)
    #expect(!s.opensOnReviewPage)
    s.prProofURL = "https://proof.example/p/index.html"
    #expect(s.opensOnReviewPage)
    s.attention = Attention(kind: .question)
    #expect(!s.opensOnReviewPage)
    var merge = Session(id: "2", title: "t", prNumber: 8, attention: Attention(kind: .merge))
    #expect(merge.opensOnReviewPage && !merge.hasProofPage)
    merge.prNumber = nil
    #expect(!merge.opensOnReviewPage)
  }
}
