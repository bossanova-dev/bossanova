import Foundation
import Testing

@testable import BossCore

/// After services/web/src/features/sessions/lib/sessionDetails.test.ts.
@Suite struct SessionDetailsTests {
  static let sha = "a3f9c40" + String(repeating: "0", count: 33)

  func session(_ change: (inout Session) -> Void = { _ in }) -> Session {
    var s = Session(id: "s", title: "", repoDisplayName: "web", repoOriginURL: "git@github.com:acme/web.git", agentName: "claude")
    change(&s)
    return s
  }

  var pr: Session {
    session {
      $0.prNumber = 12
      $0.prURL = "https://github.com/acme/web/pull/12"
      $0.prHeadSHA = Self.sha
      $0.prAddedLines = 80
      $0.prDeletedLines = 1
      $0.prChangedFiles = 8
      $0.branchName = "fre-1/due-date"
      $0.trackerID = "FRE-1"
      $0.trackerURL = "https://linear.app/acme/issue/FRE-1/due-date"
      $0.checks = .passed
      $0.attention = Attention(confidence: .moderate)
    }
  }

  func rows(_ s: Session, running: Int = 0) -> [SessionDetails.Row] { SessionDetails(s, running: running).groups.flatMap(\.rows) }
  func value(_ s: Session, _ key: SessionDetails.Key, running: Int = 0) -> SessionDetails.Value? {
    rows(s, running: running).first { $0.key == key }?.value
  }
  func url(_ s: String) -> URL { URL(string: s)! }

  @Test func linksTheRepositoryPRTicketBranchAndHeadFromTheSessionsOwnFields() {
    #expect(value(pr, .repository) == .link("web", url: url("https://github.com/acme/web")))
    #expect(value(pr, .pr) == .link("#12", url: url("https://github.com/acme/web/pull/12"), icon: .pr))
    #expect(value(pr, .tracker) == .link("FRE-1", url: url("https://linear.app/acme/issue/FRE-1/due-date")))
    #expect(rows(pr).first { $0.key == .tracker }?.label == "Linear")
    #expect(
      value(pr, .branch)
        == .link("fre-1/due-date", url: url("https://github.com/acme/web/tree/fre-1%2Fdue-date"), icon: .branch, copy: "fre-1/due-date"))
    #expect(value(pr, .head) == .link("a3f9c40", url: url("https://github.com/acme/web/pull/12/commits/\(Self.sha)"), copy: Self.sha))
  }

  @Test func leavesAValueAsTextWhenTheSessionsAddressForItIsNotHttps() {
    let unsafe = session {
      $0.prNumber = 3
      $0.prURL = "javascript:alert(1)"
      $0.trackerID = "X-1"
      $0.trackerURL = "ftp://x"
    }
    #expect(value(unsafe, .pr) == .text("#3"))
    #expect(value(unsafe, .tracker) == .text("X-1"))
  }

  @Test func hasNoPRTicketSizeOrChecksRowsWithoutAPROrTicket() {
    #expect(rows(session { $0.branchName = "work" }).map(\.key) == [.status, .repository, .branch, .agent, .model])
  }

  @Test func readsConfidenceChecksSizeAndTheRunningChats() {
    #expect(value(pr, .confidence) == .text("Moderate"))
    #expect(value(pr, .checks) == .text("Passing"))
    #expect(value(pr, .size) == .size(added: 80, deleted: 1, files: 8))
    #expect(value(pr, .running, running: 2) == .text("2 chats"))
    #expect(value(pr, .running, running: 0) == nil)
  }

  @Test func showsTheModelAfterTheAgent() {
    let pinned = session { $0.model = "opus[1m]" }
    #expect(rows(pinned).map(\.key) == [.status, .repository, .agent, .model])
    #expect(value(pinned, .agent) == .text("Claude"))
    #expect(value(pinned, .model) == .text("opus[1m]"))
  }

  @Test func namesTheAgentsOwnModelDefaultWhenTheSessionRecordsNone() {
    #expect(value(session(), .model) == .text("Default"))
  }

  @Test func saysWhyTheSessionIsHereFromVerifysReasonsElseItsSentenceElseTheRunningChat() {
    let reasons = session { $0.attention = Attention(sentence: "Parked", loweredBy: ["UI changed", " "]) }
    #expect(SessionDetails(reasons, running: 0).why == ["UI changed"])
    let sentence = session { $0.attention = Attention(sentence: "Ready to merge") }
    #expect(SessionDetails(sentence, running: 0).why == ["Ready to merge"])
    #expect(SessionDetails(session(), running: 1, activity: "Running make test").why == ["Running make test"])
    #expect(SessionDetails(session(), running: 0).why.isEmpty)
  }

  @Test func repairPauseAddsAReasonUnlessTheAttentionAlreadyExplainsIt() {
    var s = session { $0.isRepairPaused = true }
    #expect(SessionDetails(s, running: 0).why == ["Automatic repair is paused for this session."])
    s.attention = Attention(sentence: "Checks failed", loweredBy: ["Needs a decision"])
    #expect(SessionDetails(s, running: 0).why == ["Needs a decision", "Automatic repair is paused for this session."])
    s.attention.alertKey = "repair-paused"
    s.attention.loweredBy = []
    s.attention.sentence = "Automatic repair is paused for this session."
    #expect(SessionDetails(s, running: 0).why == ["Automatic repair is paused for this session."])
    s.isRepairPaused = false
    s.attention = Attention()
    #expect(SessionDetails(s, running: 0).why.isEmpty)
  }

  @Test func olderCachedSessionsDecodeWithRepairEnabled() throws {
    let session = session()
    var json = try #require(JSONSerialization.jsonObject(with: JSONEncoder().encode(session)) as? [String: Any])
    json.removeValue(forKey: "isRepairPaused")
    var attention = try #require(json["attention"] as? [String: Any])
    attention.removeValue(forKey: "alertKey")
    json["attention"] = attention
    let decoded = try JSONDecoder().decode(Session.self, from: JSONSerialization.data(withJSONObject: json))
    #expect(decoded == session)
    var paused = session
    paused.isRepairPaused = true
    paused.attention.alertKey = "repair-paused"
    #expect(try JSONDecoder().decode(Session.self, from: JSONEncoder().encode(paused)) == paused)
  }

  @Test func showsThePRAuthorAndTheBranchItTargetsBesideThePR() {
    var opened = pr
    opened.prAuthorLogin = "zoe"
    opened.prTargetBranch = "release/2.0"
    let groups = SessionDetails(opened, running: 0).groups
    let keys = { (title: String) in groups.first { $0.title == title }?.rows.map(\.key) ?? [] }
    #expect(Array(keys("Pull request").prefix(2)) == [.pr, .author])
    #expect(keys("Git").contains(.target))
    #expect(value(opened, .author) == .text("zoe"))
    #expect(
      value(opened, .target)
        == .link("release/2.0", url: url("https://github.com/acme/web/tree/release%2F2.0"), icon: .branch, copy: "release/2.0"))
  }

  @Test func hasNoAuthorOrTargetBranchRowWithoutAPR() {
    let noPR = session {
      $0.branchName = "work"
      $0.prAuthorLogin = "zoe"
      $0.prTargetBranch = "main"
    }
    #expect(value(noPR, .author) == nil)
    #expect(value(noPR, .target) == nil)
  }

  @Test func theGroupsKeepTheWebsOrder() {
    var full = pr
    full.createdAt = .now
    #expect(SessionDetails(full, running: 1).groups.map(\.title) == ["Status", "Pull request", "Git", "Agent", "Activity"])
  }

  @Test(arguments: [
    ("git@github.com:acme/web.git", "https://github.com/acme/web"),
    ("https://github.com/Acme/Web", "https://github.com/Acme/Web"),
    ("ssh://git@gitlab.example.com:2222/acme/web.git", "https://gitlab.example.com/acme/web"),
    ("github.com/acme/web/", "https://github.com/acme/web"),
  ])
  func theRepositorysPageComesFromItsOrigin(origin: String, page: String) {
    #expect(SessionDetails.repoWebURL(origin)?.absoluteString == page)
  }

  @Test func anOriginThatNamesNoRepositoryHasNoPage() {
    #expect(SessionDetails.repoWebURL("") == nil)
    #expect(SessionDetails.repoWebURL("/Users/dave/web") == nil)
  }
}
