import Foundation

/// One pass through the sessions that need the person, one at a time, in their list's order. The
/// sessions are those that needed them at the start, so the bars across the top stay put.
public struct CatchUp: Sendable, Equatable {
  public enum Outcome: Sendable, Equatable, CaseIterable {
    case answered, merged, sentBack, resumed, skipped
    /// Put aside with Not now.
    case later
    /// It stopped needing them while it waited, as when it was answered on another device.
    case settled
  }

  public let sessionIDs: [String]
  public private(set) var outcomes: [String: Outcome] = [:]
  public private(set) var index = 0

  /// The sessions of `groups` that ask something, in the order the list draws them.
  public init(_ groups: [ListGroup]) {
    var seen = Set<String>()
    self.init(sessionIDs: groups.flatMap(\.sessions).filter { $0.ask != nil && seen.insert($0.id).inserted }.map(\.id))
  }

  public init(sessionIDs: [String]) { self.sessionIDs = sessionIDs }

  public var currentID: String? { sessionIDs.indices.contains(index) ? sessionIDs[index] : nil }
  public var isDone: Bool { currentID == nil }

  /// Records what came of `sessionID`, and moves on when it is the one on screen.
  public mutating func finish(_ sessionID: String, _ outcome: Outcome) {
    guard sessionIDs.contains(sessionID) else { return }
    outcomes[sessionID] = outcome
    while let id = currentID, outcomes[id] != nil { index += 1 }
  }

  /// The nearest session before this one that was skipped, the only kind to go back to: any other
  /// no longer needs them.
  private var lastSkipped: Int? { sessionIDs[..<index].lastIndex { outcomes[$0] == .skipped } }
  public var canGoBack: Bool { lastSkipped != nil }

  /// Shows the last skipped session again. Finishing or skipping it moves on as before.
  public mutating func goBack() {
    guard let i = lastSkipped else { return }
    outcomes[sessionIDs[i]] = nil
    index = i
  }

  /// A send back or a Not now taken back: the session needs them again.
  public mutating func undo(_ sessionID: String) {
    if outcomes[sessionID] != nil { outcomes[sessionID] = .skipped }
  }

  public func count(_ outcome: Outcome) -> Int { outcomes.values.count { $0 == outcome } }

  /// "1 answered, 1 merged, 1 sent back.", then on its own line "You skipped 1. It still needs you."
  public var summary: String {
    let done: [(Outcome, String)] = [
      (.answered, "answered"), (.merged, "merged"), (.sentBack, "sent back"), (.resumed, "resumed"),
      (.settled, "settled elsewhere"), (.later, "for later"),
    ]
    let parts = done.compactMap { outcome, word in count(outcome) > 0 ? "\(count(outcome)) \(word)" : nil }
    let skipped = count(.skipped)
    var sentences = parts.isEmpty ? [] : [parts.joined(separator: ", ") + "."]
    if skipped > 0 { sentences.append("You skipped \(skipped). \(skipped == 1 ? "It still needs" : "They still need") you.") }
    return sentences.joined(separator: "\n")
  }
}
