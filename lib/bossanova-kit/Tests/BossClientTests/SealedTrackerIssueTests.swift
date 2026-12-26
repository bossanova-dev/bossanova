import BossCore
import BossCrypto
import BossProto
import Foundation
import Testing

@testable import BossClient

/// A tracker issue's title, branches, link and state reach the apps sealed by the computer that
/// listed it. The fixtures are Go's: one sealed as a computer seals today, and one as an older
/// computer did, with those fields still on the header.
@Suite struct SealedTrackerIssueTests {
  private struct Fixture: Decodable {
    var Key: String
    var Response: String?
    var Wire: String?
    var Title: String
    var Description: String
    var BranchName: String
    var URL: String
    var State: String
    var ExistingBranch: String

    var key: Data { Data(base64Encoded: Key)! }
    var wire: Data { Data(base64Encoded: (Response ?? Wire)!)! }
  }

  private static func fixture(_ name: String) throws -> Fixture {
    let url = Foundation.URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("lib/bossalib/kit/envelope/testdata/\(name)")
    return try JSONDecoder().decode(Fixture.self, from: Data(contentsOf: url))
  }

  private static func open(_ wire: Data, key: Data?) throws -> Bossanova_V1_TrackerIssue {
    let opened = SealedEnvelope.open(type: "bossanova.v1.ProxyListTrackerIssuesResponse", message: wire) { _ in key }
    return try #require(try Bossanova_V1_ProxyListTrackerIssuesResponse(serializedBytes: opened).issues.first)
  }

  private static func content(_ issue: Bossanova_V1_TrackerIssue) -> [String] {
    [issue.title, issue.description_p, issue.branchName, issue.url, issue.state, issue.existingBranch]
  }

  @Test("opens a sealed issue's title, branches, link and state @terminal-encryption.AC308411")
  func opensTheSealedFields() throws {
    let fixture = try Self.fixture("sealed-tracker-issue.json")
    #expect(try Self.content(Bossanova_V1_ProxyListTrackerIssuesResponse(serializedBytes: fixture.wire).issues[0]) == Array(repeating: "", count: 6))

    let opened = try Self.open(fixture.wire, key: fixture.key)
    #expect(
      Self.content(opened) == [
        fixture.Title, fixture.Description, fixture.BranchName, fixture.URL, fixture.State, fixture.ExistingBranch,
      ])
    #expect(!opened.hasSealedBody)
  }

  @Test("shows an issue it cannot open and does not let it be chosen @terminal-encryption.AC308412")
  func showsAPlaceholderItCannotChoose() throws {
    let fixture = try Self.fixture("sealed-tracker-issue.json")
    let locked = try Self.open(fixture.wire, key: nil)
    #expect(Self.content(locked) == [SealedEnvelope.encryptedIssueTitle, "", "", "", "", ""])

    let option = IssueOption(locked)
    #expect(option.isUnreadable)
    let row = PickRow(issue: option)
    #expect(row.label == "ENG-42")
    #expect(row.detail == "Encrypted issue. This device cannot open it.")
    #expect(!row.isEnabled)
  }

  @Test("keeps the fields an older computer sends on the header @terminal-encryption.AC308405")
  func keepsAnOlderComputersHeaderFields() throws {
    let fixture = try Self.fixture("legacy-tracker-issue.json")
    let header = [fixture.Title, "", fixture.BranchName, fixture.URL, fixture.State, fixture.ExistingBranch]

    let opened = try Self.open(fixture.wire, key: fixture.key)
    #expect(
      Self.content(opened) == [
        fixture.Title, fixture.Description, fixture.BranchName, fixture.URL, fixture.State, fixture.ExistingBranch,
      ])

    let locked = try Self.open(fixture.wire, key: nil)
    #expect(Self.content(locked) == header)
    // Its title is real, so it stays choosable, as it was before the fields were sealed.
    #expect(PickRow(issue: IssueOption(locked)).isEnabled)
  }

  @Test("says when the computer sent no title @terminal-encryption.AC308412")
  func saysWhenTheComputerSentNoTitle() {
    var issue = Bossanova_V1_TrackerIssue()
    issue.externalID = "ENG-9"
    let row = PickRow(issue: IssueOption(issue))
    #expect(row.detail == "Title not sent by your computer")
    #expect(row.isEnabled)
  }

  /// The enrolled gate still refuses `ProxyListTrackerIssues`, so no cloud list arrives yet. This
  /// opens a response the way the backend's interceptor does, and maps it the way `issues` does.
  @Test("opens a relayed list into readable choices @terminal-encryption.AC308411")
  func aRelayedListOpensIntoReadableChoices() async throws {
    let fixture = try Self.fixture("sealed-tracker-issue.json")
    var issue = Bossanova_V1_TrackerIssue()
    issue.externalID = "ENG-7"
    issue.title = "Cloud title"
    issue.url = "https://tracker.example/ENG-7"
    issue.existingBranch = "eng-7-cloud"
    var response = Bossanova_V1_ProxyListTrackerIssuesResponse()
    response.issues = [
      try issue.sealed(key: FakeContentKeys.organizationKey, ref: FakeContentKeys.organizationRef),
      // Sealed under a key this device holds no copy of.
      try #require(try Bossanova_V1_ProxyListTrackerIssuesResponse(serializedBytes: fixture.wire).issues.first),
    ]

    let opened = await SealedBodySealer(keys: FakeContentKeys()) { _ in nil }.open(response)
    let options = opened.issues.map(IssueOption.init)

    #expect(options.map(\.title) == ["Cloud title", SealedEnvelope.encryptedIssueTitle])
    #expect(options.map(\.url) == ["https://tracker.example/ENG-7", ""])
    #expect(options.map(\.branch) == ["eng-7-cloud", ""])
    #expect(options.map(\.isUnreadable) == [false, true])
  }
}
