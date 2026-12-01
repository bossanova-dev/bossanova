import Foundation

/// How the session list lays out: one dense line per session, or cards in a column per group.
public enum SessionsLayout: String, Sendable, CaseIterable, Codable {
  case list, board

  public var label: String {
    switch self {
    case .list: "List"
    case .board: "Board"
    }
  }
}

/// A detail a row or card can show beside its title and status. The ids and the default set are
/// the web's (`features/sessions/lib/displayOptions.ts`), since signed-in display options are
/// shared with it.
public enum RowProperty: String, Sendable, CaseIterable, Codable, Identifiable {
  case repository, labels, size, ticket, confidence, chats, updated

  public var id: String { rawValue }

  public var label: String {
    switch self {
    case .repository: "Repository"
    case .labels: "Labels"
    case .size: "Size"
    case .ticket: "Ticket"
    case .confidence: "Confidence"
    case .chats: "Chats"
    case .updated: "Updated"
    }
  }

  public static let defaults: [RowProperty] = [.repository, .labels, .size, .ticket, .chats, .updated]

  /// Stored ids as properties in catalogue order; ids from a newer build are ignored.
  public static func parse(_ ids: [String]) -> [RowProperty] {
    let set = Set(ids)
    return allCases.filter { set.contains($0.rawValue) }
  }

  public static func toggle(_ current: [RowProperty], _ p: RowProperty, on: Bool) -> [RowProperty] {
    var set = Set(current)
    if on { set.insert(p) } else { set.remove(p) }
    return allCases.filter(set.contains)
  }
}

/// The web's confidence glyphs (services/web/src/features/sessions/components/ConfidenceIcon.tsx):
/// Linear's priority bars filled to the level, dashes for none, its urgent square for blocked.
public enum ConfidenceGlyph: String, Sendable {
  case high, medium, low, none, urgent
}

extension Confidence {
  /// The card's confidence glyph and its name, as the web draws them; nil when none is known yet.
  public var mark: (glyph: ConfidenceGlyph, label: String)? {
    switch self {
    case .high: (.high, "High confidence")
    case .moderate: (.medium, "Moderate confidence")
    case .low: (.low, "Low confidence")
    case .blocked: (.urgent, "Confidence blocked")
    case .cannotAssess: (.none, "Confidence can't be assessed")
    case .unspecified: nil
    }
  }
}

extension Session {
  /// "api #4812", or only "#4812" when the repository is not shown.
  public func reference(showingRepository: Bool) -> String {
    showingRepository ? reference : prNumber.map { "#\($0)" } ?? ""
  }
}
