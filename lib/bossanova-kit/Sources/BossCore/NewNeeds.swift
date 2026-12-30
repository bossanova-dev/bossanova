import Foundation

/// Tells what newly needs the person from what already did, one session list after another. A session
/// that needs them where it did not is new, and so is each new question, whatever else its session
/// needs: one a chat waits on, or a task. Bosso tells phones by the same rules
/// (services/bosso/internal/pushnotify), but never of a merge.
public struct NewNeeds: Sendable {
  private struct Seen: Equatable {
    var needs: Set<String>
    var question: Question?
  }

  private struct Question: Equatable {
    let chatID: String
    let since: Date
  }

  private var seen: [String: Seen]?
  /// When the last question each session was announced for was asked, so one that a fault hid for a
  /// while is not announced twice.
  private var told: [String: Date] = [:]

  public init() {}

  public var hasBaseline: Bool { seen != nil }

  /// Starts again: the next list is what there is, not news.
  public mutating func forget() { (seen, told) = (nil, [:]) }

  /// What `sessions`, those that need the person, need that the list before did not, and the ids of
  /// what no longer is needed. Nothing is new in the first list.
  public mutating func take(_ sessions: [Session]) -> (new: [Need], gone: Set<String>) {
    let before = seen
    var now: [String: Seen] = [:]
    var new: [Need] = []
    for s in sessions {
      let needs = s.needs
      let question = needs.contains { $0.task == nil } ? Self.question(of: s) : nil
      now[s.id] = Seen(needs: Set(needs.map(\.id)), question: question)
      guard let before else { continue }
      let was = before[s.id]
      new += needs.filter { need in
        need.task == nil ? was == nil || isNew(question, after: was?.question, in: s.id) : was?.needs.contains(need.id) != true
      }
      if new.contains(where: { $0.sessionID == s.id && $0.task == nil }), let question { told[s.id] = question.since }
    }
    told = told.filter { now[$0.key] != nil }
    seen = now
    let ids = now.values.reduce(into: Set<String>()) { $0.formUnion($1.needs) }
    return (new, (before ?? [:]).values.reduce(into: Set<String>()) { $0.formUnion($1.needs) }.subtracting(ids))
  }

  /// The list names a session's newest question, so an older one shows again once that is answered.
  private func isNew(_ question: Question?, after was: Question?, in sessionID: String) -> Bool {
    guard let question else { return false }
    if let was, was.chatID == question.chatID || question.since <= was.since { return false }
    return told[sessionID].map { question.since > $0 } ?? true
  }

  private static func question(of s: Session) -> Question? {
    guard s.attention.kind == .question else { return nil }
    return Question(chatID: s.attention.targetChatID, since: s.attention.since ?? .distantPast)
  }
}
