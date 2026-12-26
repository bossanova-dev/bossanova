import Foundation
import Testing

@testable import BossCore

/// The vectors the CLI (lib/bossalib/repomark) and the web (repoMark.ts) are held to as well.
struct RepoMarkTests {
  private struct Vectors: Decodable {
    struct Case: Decodable {
      var originUrl: String
      var displayName: String
      var key: String
      var color: String
      var icon: String
    }
    struct Override: Decodable {
      var color: String
      var icon: String
      var expectColor: String
      var expectIcon: String
    }
    var colors: [String]
    var icons: [String]
    var cases: [Case]
    var overrideRepository: Repo
    var overrides: [Override]
    struct Repo: Decodable {
      var originUrl: String
      var displayName: String
    }
  }

  private static let vectors: Vectors = {
    let url = URL(fileURLWithPath: #filePath)
      .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
      .deletingLastPathComponent().deletingLastPathComponent()
      .appendingPathComponent("lib/bossalib/repomark/testdata/vectors.json")
    let data = try! Data(contentsOf: url)
    return try! JSONDecoder().decode(Vectors.self, from: data)
  }()

  @Test func thePaletteAndTheIconsAreTheSharedOnes() {
    #expect(RepoMark.Tint.allCases.map(\.rawValue) == Self.vectors.colors)
    #expect(RepoMark.Icon.allCases.map(\.rawValue) == Self.vectors.icons)
  }

  @Test func theDefaultMarkMatchesEveryVector() {
    #expect(!Self.vectors.cases.isEmpty)
    for c in Self.vectors.cases {
      #expect(RepoMark.key(originURL: c.originUrl, displayName: c.displayName) == c.key, "\(c.originUrl)")
      let mark = RepoMark(originURL: c.originUrl, displayName: c.displayName)
      #expect(mark.color.rawValue == c.color, "\(c.originUrl) \(c.displayName)")
      #expect(mark.icon.rawValue == c.icon, "\(c.originUrl) \(c.displayName)")
    }
  }

  @Test func aChosenHalfReplacesTheDefaultAndAnUnknownNameDoesNot() {
    let repo = Self.vectors.overrideRepository
    #expect(!Self.vectors.overrides.isEmpty)
    for o in Self.vectors.overrides {
      let mark = RepoMark(
        originURL: repo.originUrl, displayName: repo.displayName,
        choice: RepoMarkChoice(color: o.color, icon: o.icon))
      #expect(mark.color.rawValue == o.expectColor, "\(o.color) \(o.icon)")
      #expect(mark.icon.rawValue == o.expectIcon, "\(o.color) \(o.icon)")
    }
  }

  /// A repository named without a session takes its choice from whatever carries one; a setting
  /// saved here wins, and every spelling of one origin is one repository.
  @Test("A chosen color and icon reach every place that names the repository @sessions.AC306315")
  func aChoiceReachesEveryPlaceThatNamesTheRepository() {
    let origin = "git@github.com:acme/web.git"
    var session = Session(id: "s", title: "t", repoDisplayName: "web", repoOriginURL: origin)
    session.repoMarkChoice = RepoMarkChoice(color: "pink")
    let listed = Repository(id: "github.com/acme/web", displayName: "web", originURL: "https://github.com/acme/web")

    #expect(RepoMarks(sessions: [session]).mark(listed).color == .pink)
    #expect(RepoMarks.mark(for: session)?.color == .pink)

    let key = RepoMark.key(originURL: origin, displayName: "web")
    let saved = [key: RepoMarkChoice(color: "plum", icon: "key")]
    #expect(RepoMarks(sessions: [session], saved: saved).mark(listed) == RepoMark(color: .plum, icon: .key))
    #expect(RepoMarks.mark(for: session, saved: saved) == RepoMark(color: .plum, icon: .key))

    session.repoDisplayName = ""
    #expect(RepoMarks.mark(for: session) == nil)
  }
}
