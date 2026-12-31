import Foundation

/// What the Lock Screen card and the Dynamic Island show: how many sessions need the person, how
/// many are working, and the first few. The server sends the same thing while the app is closed
/// (services/bosso/internal/pushnotify/live.go), so both must count and order alike.
public struct LiveCard: Sendable, Hashable, Codable {
  public struct Row: Sendable, Hashable, Codable, Identifiable {
    public let id: String
    /// A `SessionNeed`, or empty for a session that is working.
    public let need: String

    public init(id: String, need: SessionNeed?) {
      self.id = id
      self.need = need?.rawValue ?? ""
    }

    public var sessionNeed: SessionNeed? { SessionNeed(rawValue: need) }
    public var label: String { sessionNeed?.label ?? SessionGroup.working.label }
  }

  public static let rowLimit = 3

  public var needs: Int
  public var working: Int
  public var rows: [Row]

  public init(needs: Int, working: Int, rows: [Row]) {
    (self.needs, self.working, self.rows) = (needs, working, rows)
  }

  /// `sessions` are the person's own: the server cannot tell them about a teammate's.
  public init(sessions: [Session]) {
    let newestFirst = SessionGrouping.sorted(SessionGrouping.listed(sessions), by: .createdNewest)
    // An orchestrator's question counts too, as it does on the app's Needs you.
    let needing = SessionGrouping.sorted(newestFirst.filter { $0.need != nil }, by: .quickest)
    // A running chat only, as the server counts them when it updates the card.
    let working = newestFirst.filter { $0.group == .working && $0.hasActiveChat }
    self.init(
      needs: needing.count, working: working.count,
      rows: (needing + working).prefix(Self.rowLimit).map { Row(id: $0.id, need: $0.need) })
  }

  /// Nothing needs the person and nothing is working, so there is no card.
  public var isEmpty: Bool { needs == 0 && working == 0 }

  public var needsWords: String { needs == 0 ? "Nothing needs you" : needs == 1 ? "1 needs you" : "\(needs) need you" }
  public var workingWords: String { "\(working) working" }

  /// The link a row opens the app with, and the session such a link names.
  public static func link(to sessionID: String) -> URL? {
    var parts = URLComponents()
    (parts.scheme, parts.host, parts.path) = ("bossanova", "session", "/" + sessionID)
    return parts.url
  }

  public static func sessionID(in link: URL) -> String? {
    guard link.scheme == "bossanova", link.host() == "session" else { return nil }
    let id = String(link.path().dropFirst())
    return id.isEmpty || id.contains("/") ? nil : id
  }
}
