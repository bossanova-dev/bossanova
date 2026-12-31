import Foundation

/// One pass through what needs the person, one thing at a time, in their list's order. Each id is a
/// `Need`'s, and they are those of the start, so the bars across the top stay put.
public struct CatchUp: Sendable, Equatable {
  public enum Outcome: Sendable, Equatable, CaseIterable {
    case answered
    /// A task closed without an answer.
    case dismissed
    /// A task handed to another member.
    case assigned
    case merged, sentBack, resumed, skipped
    /// An agent was put on its conflict.
    case resolving
    /// Its draft pull request was marked ready for review.
    case markedReady
    /// Put aside with Not now.
    case later
    /// It stopped needing them while it waited, as when it was answered on another device.
    case settled
  }

  public private(set) var ids: [String]
  /// One session's answer, begun from its row, not a pass through everything.
  public let isAnswer: Bool
  public private(set) var outcomes: [String: Outcome] = [:]
  public private(set) var index = 0

  /// All that the sessions of `groups` need, in the order the list draws them.
  public init(_ groups: [ListGroup]) {
    var seen = Set<String>()
    self.init(ids: groups.flatMap(\.sessions).filter { seen.insert($0.id).inserted }.needIDs)
  }

  public init(ids: [String], isAnswer: Bool = false) {
    self.ids = ids
    self.isAnswer = isAnswer
  }

  /// The only one, with nothing to skip to and no more to put aside than closing does.
  public var isAlone: Bool { isAnswer && ids.count == 1 }

  public var currentID: String? { ids.indices.contains(index) ? ids[index] : nil }
  public var isDone: Bool { currentID == nil }

  /// A suggested merge rule's card, which is about no session.
  static let rulePrefix = "rule:"
  public static func isRule(_ id: String) -> Bool { id.hasPrefix(rulePrefix) }

  /// Adds a card at the end of a pass that is still going.
  public mutating func append(_ id: String) {
    if !isDone, !ids.contains(id) { ids.append(id) }
  }

  /// Records what came of `id`, and moves on when it is the one on screen.
  public mutating func finish(_ id: String, _ outcome: Outcome) {
    guard ids.contains(id) else { return }
    outcomes[id] = outcome
    while let id = currentID, outcomes[id] != nil { index += 1 }
  }

  /// Puts aside all that is left of a session, which goes aside as a whole.
  public mutating func putAside(_ sessionID: String) {
    for id in ids where Need.sessionID(of: id) == sessionID && outcomes[id] == nil { finish(id, .later) }
  }

  /// The nearest one before this that was skipped, the only kind to go back to: any other no longer
  /// needs them.
  private var lastSkipped: Int? { ids[..<index].lastIndex { outcomes[$0] == .skipped } }
  public var canGoBack: Bool { lastSkipped != nil }

  /// Shows the last skipped one again. Finishing or skipping it moves on as before.
  public mutating func goBack() {
    guard let i = lastSkipped else { return }
    outcomes[ids[i]] = nil
    index = i
  }

  /// A send back taken back: it needs them again.
  public mutating func undo(_ id: String) {
    if outcomes[id] != nil { outcomes[id] = .skipped }
  }

  /// A Not now taken back: all of the session that went aside needs them again.
  public mutating func undoPutAside(_ sessionID: String) {
    for (id, outcome) in outcomes where outcome == .later && Need.sessionID(of: id) == sessionID { outcomes[id] = .skipped }
  }

  public func count(_ outcome: Outcome) -> Int { outcomes.values.count { $0 == outcome } }

  /// How one session's answer ended, for the line that stands in for a page that sums it up; nil
  /// where what was done says so itself.
  public var answerNote: String? {
    if outcomes.count > 1 { return summary.split(separator: "\n").first.map(String.init) }
    return switch outcomes.values.first {
    case .answered: "Answer sent"
    case .dismissed: "Dismissed"
    case .settled: "That was already answered or dismissed."
    default: nil
    }
  }

  /// "1 answered, 1 merged, 1 being fixed.", then on its own line "You skipped 1. It still needs you."
  public var summary: String {
    let done: [(Outcome, String)] = [
      (.answered, "answered"), (.dismissed, "dismissed"), (.assigned, "assigned"), (.merged, "merged"), (.sentBack, "being fixed"), (.resolving, "being resolved"), (.markedReady, "marked ready"), (.resumed, "resumed"),
      (.settled, "settled elsewhere"), (.later, "for later"),
    ]
    let parts = done.compactMap { outcome, word in count(outcome) > 0 ? "\(count(outcome)) \(word)" : nil }
    let skipped = count(.skipped)
    var sentences = parts.isEmpty ? [] : [parts.joined(separator: ", ") + "."]
    if skipped > 0 { sentences.append("You skipped \(skipped). \(skipped == 1 ? "It still needs" : "They still need") you.") }
    return sentences.joined(separator: "\n")
  }
}
