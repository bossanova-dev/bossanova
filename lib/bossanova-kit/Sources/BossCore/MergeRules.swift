import Foundation

// A repository's rules for merging without asking, and the one the person's own merges suggest. The
// words are the web's (repos/lib/mergeRules.ts, RepoMergeRulesSection.tsx and RuleCard.tsx).

public struct MergeRules: Sendable, Equatable, Codable {
  public struct Rule: Sendable, Equatable, Codable, Identifiable {
    public var id: String
    public var name: String
    /// "high", "moderate" or "low"; empty for any.
    public var level: String
    public var area: String
    /// Globs that hold every file of what it merges; empty for any file.
    public var paths: [String]
    /// The first day it counts from, as in "2026-12-02".
    public var sinceDate: String
    /// nil for a rule without paths.
    public var mergedCount: Int?
    /// Set once a change under its paths was reverted.
    public var pausedAt: Date?
    public var revertedPR: Int

    public init(
      id: String, name: String = "", level: String = "", area: String = "", paths: [String] = [], sinceDate: String = "", mergedCount: Int? = nil,
      pausedAt: Date? = nil, revertedPR: Int = 0
    ) {
      self.id = id
      self.name = name
      self.level = level
      self.area = area
      self.paths = paths
      self.sinceDate = sinceDate
      self.mergedCount = mergedCount
      self.pausedAt = pausedAt
      self.revertedPR = revertedPR
    }

    /// "Docs changes, high confidence".
    public var title: String {
      let what =
        !name.isEmpty
        ? name : !paths.isEmpty ? "Changes in \(paths.map(MergeRules.shownPath).joined(separator: ", "))" : area.isEmpty ? "" : "\(area) changes"
      let all = [what, level.isEmpty ? "" : "\(level) confidence"].filter { !$0.isEmpty }.joined(separator: ", ")
      return all.prefix(1).uppercased() + all.dropFirst()
    }

    /// What it did since it was made, or why it stopped.
    public func history(now: Date) -> String {
      if let pausedAt {
        return "Paused itself on \(MergeRules.monthDay(pausedAt, now: now)), after \(revertedPR > 0 ? "#\(revertedPR)" : "one of them") was reverted."
      }
      guard let mergedCount else { return paths.isEmpty ? "For any file." : "" }
      let day = DateFormatter()
      day.locale = Locale(identifier: "en_US_POSIX")
      day.dateFormat = "yyyy-MM-dd"
      let since = day.date(from: sinceDate).map { " since \(MergeRules.monthDay($0, now: now))" } ?? ""
      return mergedCount == 0 ? "Nothing merged\(since) yet." : "\(mergedCount) merged\(since). None reverted."
    }
  }

  public struct MergedPR: Sendable, Equatable, Codable, Identifiable {
    public var number: Int
    public var title: String
    public var url: String
    public var mergedAt: Date?
    public var id: Int { number }
    public init(number: Int, title: String, url: String = "", mergedAt: Date? = nil) {
      (self.number, self.title, self.url, self.mergedAt) = (number, title, url, mergedAt)
    }
  }

  public struct Suggestion: Sendable, Equatable, Codable {
    public var id: String
    /// As in "Docs changes".
    public var name: String
    public var paths: [String]
    /// The person's merges it rests on, the newest first.
    public var mergedPRs: [MergedPR]
    public init(id: String, name: String, paths: [String], mergedPRs: [MergedPR]) {
      (self.id, self.name, self.paths, self.mergedPRs) = (id, name, paths, mergedPRs)
    }
  }

  public var rules: [Rule]
  /// Globs of the files a person always reviews, whatever the rules say.
  public var alwaysAskPaths: [String]
  public var suggestion: Suggestion?
  /// The session whose pull request changes the rules, until it is merged.
  public var changeSessionID: String

  public init(rules: [Rule] = [], alwaysAskPaths: [String] = [], suggestion: Suggestion? = nil, changeSessionID: String = "") {
    self.rules = rules
    self.alwaysAskPaths = alwaysAskPaths
    self.suggestion = suggestion
    self.changeSessionID = changeSessionID
  }

  public static let sectionNote =
    "A rule pauses itself after one revert. Changing a rule opens a pull request, because rules are read from your main branch."
  public static let changeSaid = "A session is opening the pull request for it."

  public var alwaysAskWords: String {
    alwaysAskPaths.isEmpty
      ? "No files or folders yet." : "\(alwaysAskPaths.map(Self.shownPath).formatted(.list(type: .and).locale(Locale(identifier: "en_US")))), whatever the rules say."
  }
  /// One on each line, as a person edits them.
  public var alwaysAskText: String { alwaysAskPaths.map(Self.shownPath).joined(separator: "\n") }
  public static func paths(in text: String) -> [String] {
    text.split(whereSeparator: \.isNewline).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }.map { $0.hasSuffix("/") ? "\($0)**" : $0 }
  }

  /// "docs/" for the glob "docs/**"; anything else as it is.
  public static func shownPath(_ glob: String) -> String { glob.hasSuffix("/**") ? String(glob.dropLast(2)) : glob }

  /// "Jun 10", or "Jun 10, 2025" outside the current year.
  public static func monthDay(_ at: Date, now: Date) -> String {
    let isThisYear = Calendar.current.component(.year, from: at) == Calendar.current.component(.year, from: now)
    return PlanLeft.clock(at, isThisYear ? "MMM d" : "MMM d, yyyy")
  }
}

extension RepoSettings {
  /// Takes the rules read after a change of them, and the version they came with, so a later save of
  /// the rest is not refused.
  public mutating func adoptMergeRules(of fresh: RepoSettings) {
    mergeRules = fresh.mergeRules
    updatedAt = fresh.updatedAt
  }
}

public enum MergeRuleChange: Sendable, Equatable {
  case accept(String), dismiss(String), remove(String), resume(String)
  case alwaysAsk([String])
}

/// A suggested rule, which comes as the last card of a pass through what needs the person.
public struct RuleOffer: Sendable, Equatable, Identifiable {
  public var repository: Repository
  /// The computer that suggests it, and the person's others with the repository.
  public var machineID: String
  public var others: [String]
  public var suggestion: MergeRules.Suggestion

  public var id: String { "\(CatchUp.rulePrefix)\(repository.machineRepoIDs[machineID] ?? repository.id)" }
  var count: Int { suggestion.mergedPRs.count }
  public var title: String { "Merge \(suggestion.name.prefix(1).lowercased() + suggestion.name.dropFirst()) without asking?" }
  public var reason: String { "You merged the last \(count) and sent none back." }
  public var evidence: [(what: String, much: String)] {
    [
      ("Only files in \(suggestion.paths.map(MergeRules.shownPath).joined(separator: ", "))", "\(count) of \(count)"),
      ("High confidence", "\(count) of \(count)"), ("Reverted later", "none"),
    ]
  }
  public static let acceptWords = "Merge these from now on"
  public static let dismissWords = "Don’t suggest this"
  public func toggleWords(isOpen: Bool) -> String { "\(isOpen ? "Hide" : "Show") the \(count)" }

  public init(repository: Repository, machineID: String, others: [String], suggestion: MergeRules.Suggestion) {
    (self.repository, self.machineID, self.others, self.suggestion) = (repository, machineID, others, suggestion)
  }

  /// Where a suggestion is, and which of the person's other computers must not make it again.
  public static func place(_ repositories: [Repository], on machines: [Machine]) -> (repository: Repository, machineID: String, others: [String])? {
    for repo in repositories {
      let own = machines.map(\.id).filter { repo.machineRepoIDs[$0] != nil }
      if let from = own.first(where: repo.suggestingMachineIDs.contains) { return (repo, from, own.filter { $0 != from }) }
    }
    return nil
  }
}
