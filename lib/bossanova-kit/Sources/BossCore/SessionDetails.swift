import Foundation

/// The session page's Details panel as rows (the web's features/sessions/lib/sessionDetails.ts).
/// Every link is the session's own https address for the thing, never one built from a guessed
/// owner or tracker format; a field the session does not carry is no row at all.
public struct SessionDetails: Sendable, Equatable {
  public enum Key: String, Sendable, CaseIterable {
    case repository, pr, author, target, tracker, branch, head, size, confidence, checks, agent, model, status, running, started,
      updated
  }

  public enum Icon: Sendable, Equatable { case pr, branch }

  public enum Value: Sendable, Equatable {
    /// Words, with the full value a person copies when `text` shortens it.
    case text(String, copy: String? = nil)
    case link(String, url: URL, icon: Icon? = nil, copy: String? = nil)
    case size(added: Int, deleted: Int, files: Int)
    /// The session's status pill.
    case status
    /// A moment, shown relative to now.
    case time(Date)
  }

  public struct Row: Sendable, Equatable {
    public let key: Key
    public let label: String
    public let value: Value
  }

  public struct Group: Sendable, Equatable {
    public let title: String
    public let rows: [Row]
  }

  public let groups: [Group]
  /// "Why it's here": what the session waits on and why, one line each.
  public let why: [String]

  /// Which group each row sits in, and in what order; a group with no rows is left out.
  static let layout: [(title: String, keys: [Key])] = [
    ("Status", [.status, .confidence, .checks, .running]),
    ("Pull request", [.pr, .author, .size, .tracker]),
    ("Git", [.repository, .branch, .target, .head]),
    ("Agent", [.agent, .model]),
    ("Activity", [.started, .updated]),
  ]

  /// The panel for a session with `running` chats working, and the last line its running chat showed.
  public init(_ s: Session, running: Int, activity: String = "") {
    let rows = Self.rows(s, running: running)
    groups = Self.layout.compactMap { group in
      let inGroup = group.keys.flatMap { key in rows.filter { $0.key == key } }
      return inGroup.isEmpty ? nil : Group(title: group.title, rows: inGroup)
    }
    why = Self.why(s, activity: activity)
  }

  static func rows(_ s: Session, running: Int) -> [Row] {
    let repo = repoWebURL(s.repoOriginURL)
    var rows = [Row(key: .repository, label: "Repository", value: linkOrText(s.repoDisplayName, repo))]
    if let pr = s.prNumber {
      rows.append(Row(key: .pr, label: "Pull request", value: linkOrText("#\(pr)", s.prLink, icon: .pr)))
      if !s.prAuthorLogin.isEmpty { rows.append(Row(key: .author, label: "Author", value: .text(s.prAuthorLogin))) }
      if !s.prTargetBranch.isEmpty {
        rows.append(
          Row(key: .target, label: "Target branch", value: linkOrText(s.prTargetBranch, tree(repo, s.prTargetBranch), icon: .branch, copy: s.prTargetBranch)))
      }
    }
    if let id = s.trackerID, !id.isEmpty {
      let name = LinkProvider.of(s.trackerLink, in: LinkProvider.trackers)?.name ?? "Issue"
      rows.append(Row(key: .tracker, label: name, value: linkOrText(id, s.trackerLink)))
    }
    if !s.branchName.isEmpty {
      rows.append(Row(key: .branch, label: "Branch", value: linkOrText(s.branchName, tree(repo, s.branchName), icon: .branch, copy: s.branchName)))
    }
    if !s.prHeadSHA.isEmpty {
      let value = linkOrText(String(s.prHeadSHA.prefix(7)), commitURL(s.prHeadSHA, prURL: s.prURL, repo: repo), copy: s.prHeadSHA)
      rows.append(Row(key: .head, label: "Head", value: value))
    }
    if s.prNumber != nil {
      rows.append(Row(key: .size, label: "Size", value: .size(added: s.prAddedLines, deleted: s.prDeletedLines, files: s.prChangedFiles)))
    }
    return rows + judgementRows(s, running: running) + timeRows(s)
  }

  static func judgementRows(_ s: Session, running: Int) -> [Row] {
    var rows: [Row] = []
    if let word = confidenceWord(s.confidence) { rows.append(Row(key: .confidence, label: "Confidence", value: .text(word))) }
    if s.prNumber != nil, let checks = checksWord(s.checks) { rows.append(Row(key: .checks, label: "Checks", value: .text(checks))) }
    if !s.agentName.isEmpty { rows.append(Row(key: .agent, label: "Agent", value: .text(AgentChoice.agentLabel(s.agentName)))) }
    // bossd records no model for a session on the agent's default, which the agent never names.
    rows.append(Row(key: .model, label: "Model", value: .text(s.model.isEmpty ? PickGroups.defaultLabel : s.model)))
    rows.append(Row(key: .status, label: "Status", value: .status))
    if running > 0 { rows.append(Row(key: .running, label: "Running", value: .text(running == 1 ? "1 chat" : "\(running) chats"))) }
    return rows
  }

  static func timeRows(_ s: Session) -> [Row] {
    [s.createdAt.map { Row(key: .started, label: "Started", value: .time($0)) }, s.updatedAt.map { Row(key: .updated, label: "Updated", value: .time($0)) }]
      .compactMap { $0 }
  }

  /// What the session waits on: verify's reasons for lowering its confidence, else its attention's
  /// sentence, else its first ask, else what its running chat last said it was doing.
  static func why(_ s: Session, activity: String) -> [String] {
    let reasons = s.attention.loweredBy.map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    var why = reasons
    let line = [s.attention.sentence, s.attention.asks.first ?? "", activity]
      .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
      .first { !$0.isEmpty }
    if why.isEmpty { why = line.map { [$0] } ?? [] }
    if s.isRepairPaused && s.attention.alertKey != "repair-paused" {
      why.append("Automatic repair is paused for this session.")
    }
    if let hold = s.autoArchiveHold { why.append(hold.note) }
    return why
  }

  static func confidenceWord(_ c: Confidence) -> String? {
    switch c {
    case .high: "High"
    case .moderate: "Moderate"
    case .low: "Low"
    case .blocked: "Blocked"
    case .cannotAssess: "Cannot assess"
    case .unspecified: nil
    }
  }

  static func checksWord(_ c: ChecksState) -> String? {
    switch c {
    case .pending: "Running"
    case .passed: "Passing"
    case .failed: "Failing"
    case .unknown: nil
    }
  }

  static func linkOrText(_ text: String, _ url: URL?, icon: Icon? = nil, copy: String? = nil) -> Value {
    url.map { .link(text, url: $0, icon: icon, copy: copy) } ?? .text(text, copy: copy)
  }

  static func tree(_ repo: URL?, _ branch: String) -> URL? {
    guard let repo, !branch.isEmpty,
      let escaped = branch.addingPercentEncoding(withAllowedCharacters: .alphanumerics.union(CharacterSet(charactersIn: "-._~")))
    else { return nil }
    return URL(string: "\(repo.absoluteString)/tree/\(escaped)")
  }

  /// The repository's https page for an origin URL (commitUrl.ts repoWebUrl): `git@host:owner/repo`,
  /// `scheme://host/owner/repo` or `host/owner/repo`, with or without `.git`.
  public static func repoWebURL(_ origin: String) -> URL? {
    let o = origin.trimmingCharacters(in: .whitespaces)
    let scp = /^[^@\s]+@([^:\s]+):([^\/\s]+\/[^\/\s]+?)(?:\.git)?\/?$/
    let url = /^(?:[a-zA-Z][a-zA-Z0-9+.\-]*:\/\/)?(?:[^@\/\s]+@)?([^\/:\s]+)(?::\d+)?\/([^\/\s]+\/[^\/\s]+?)(?:\.git)?\/?$/
    if let m = try? scp.wholeMatch(in: o) { return URL(string: "https://\(m.1)/\(m.2)") }
    if let m = try? url.wholeMatch(in: o) { return URL(string: "https://\(m.1)/\(m.2)") }
    return nil
  }

  /// The commit's page (commitUrl.ts): under the PR when the session has one, else the repository.
  static func commitURL(_ sha: String, prURL: String?, repo: URL?) -> URL? {
    guard (try? /^[0-9a-fA-F]{7,40}$/.wholeMatch(in: sha)) != nil else { return nil }
    var pr = (prURL ?? "").trimmingCharacters(in: .whitespaces)
    while pr.hasSuffix("/") { pr.removeLast() }
    if (try? /^https:\/\/[^\/\s]+\/[^\/\s]+\/[^\/\s]+\/pull\/\d+$/.ignoresCase().wholeMatch(in: pr)) != nil {
      return URL(string: "\(pr)/commits/\(sha)")
    }
    return repo.flatMap { URL(string: "\($0.absoluteString)/commit/\(sha)") }
  }
}
