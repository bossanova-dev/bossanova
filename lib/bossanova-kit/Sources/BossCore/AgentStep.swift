import Foundation

/// The last thing an agent did, for its session's row: "Ran make test-bossd", and when.
public struct AgentStep: Sendable, Equatable {
  public var text: String
  public var at: Date?

  public init(text: String, at: Date?) {
    self.text = text
    self.at = at
  }

  /// How long ago it was: "20s", then "6m". One that stops moving is how a stuck agent shows.
  public func age(now: Date) -> String {
    guard let at else { return "" }
    let seconds = max(0, Int(now.timeIntervalSince(at)))
    return seconds < 60 ? "\(seconds)s" : RelativeTime.since(at, now: now)
  }
}

extension Transcript {
  /// How many of a chat's newest messages finding its last step reads. The agent talks between
  /// steps, so the newest message is often not one.
  public static let stepReadLimit = 20

  public var lastStep: AgentStep? {
    guard let step = messages.last(where: { $0.stepVerb != nil }) else { return nil }
    let text = [step.stepVerb ?? "", step.stepObject ?? ""].filter { !$0.isEmpty }.joined(separator: " ")
    return text.isEmpty ? nil : AgentStep(text: text, at: TranscriptFolding.time(step.timestamp))
  }
}

extension ChatList {
  /// The working chat heard from last, whose step stands for the session's.
  public var newestWorking: Chat? {
    chats.filter { $0.status == .working }.max { ($0.lastOutputAt ?? .distantPast) < ($1.lastOutputAt ?? .distantPast) }
  }
}
