import Foundation

/// What the Lock Screen card and the Dynamic Island show: how many sessions need the person, and the
/// first few. The server sends the same thing while the app is closed
/// (services/bosso/internal/pushnotify/live.go), so both must count and order alike.
public struct LiveCard: Sendable, Hashable, Codable {
  public struct Row: Sendable, Hashable, Codable, Identifiable {
    public let id: String
    /// A `SessionNeed`.
    public let need: String

    public init(id: String, need: SessionNeed?) {
      self.id = id
      self.need = need?.rawValue ?? ""
    }

    public var sessionNeed: SessionNeed? { SessionNeed(rawValue: need) }
    /// A server newer than the app may name a need the app does not know.
    public var label: String { sessionNeed?.label ?? SessionGroup.needs.label }
  }

  public static let rowLimit = 3

  public var needs: Int
  public var rows: [Row]

  public init(needs: Int, rows: [Row]) { (self.needs, self.rows) = (needs, rows) }

  /// `sessions` are the person's own: the server cannot tell them about a teammate's.
  public init(sessions: [Session]) {
    let newestFirst = SessionGrouping.sorted(SessionGrouping.listed(sessions), by: .createdNewest)
    // An orchestrator's question counts too, as it does on the app's Needs you.
    let needing = SessionGrouping.sorted(newestFirst.filter { $0.need != nil }, by: .quickest)
    self.init(needs: needing.count, rows: needing.prefix(Self.rowLimit).map { Row(id: $0.id, need: $0.need) })
  }

  /// Nothing needs the person, so there is no card.
  public var isEmpty: Bool { needs == 0 }

  public var needsWords: String { needs == 1 ? "1 needs you" : "\(needs) need you" }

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
