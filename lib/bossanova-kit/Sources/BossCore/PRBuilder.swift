import Foundation

// The chat of another session that opened a pull request, and whether it has finished with it. A
// port of the web's features/sessions/lib/prBuilder.ts.

public struct PRBuilder: Sendable, Equatable, Codable {
  public var sessionID: String
  public var chatID: String
  public var sessionTitle: String
  public var chatTitle: String
  /// When the chat last did something; nil while it has not finished.
  public var finishedAt: Date?

  public init(sessionID: String, chatID: String, sessionTitle: String, chatTitle: String, finishedAt: Date? = nil) {
    (self.sessionID, self.chatID, self.sessionTitle, self.chatTitle) = (sessionID, chatID, sessionTitle, chatTitle)
    self.finishedAt = finishedAt
  }

  /// "SO Supervisor › searches", or the session alone when its chat has no name of its own.
  public var name: String {
    [sessionTitle, chatTitle == sessionTitle ? "" : chatTitle].filter { !$0.isEmpty }.joined(separator: " › ")
  }

  /// The chat's own name, for where the session's is not needed.
  public var chatName: String { chatTitle.isEmpty ? sessionTitle : chatTitle }

  /// "answers, finished 12m ago", or the name alone while the chat works.
  public func owner(now: Date) -> String {
    [chatName, finishedAt.map { "finished \(RelativeTime.ago($0, now: now))" } ?? ""].filter { !$0.isEmpty }.joined(separator: ", ")
  }
}

extension Session {
  /// A chat of another session still works on its pull request. One that is merged, or whose own
  /// agent asks something, says that instead.
  public var isBeingBuilt: Bool {
    guard let builder = prBuilder else { return false }
    return builder.finishedAt == nil && attention.kind == .inProgress
  }

  /// "The answers chat finished 12m ago.", or as `short` "answers finished 12m ago."; "" when that
  /// says nothing.
  public func finishedLine(now: @autoclosure () -> Date, short: Bool = false) -> String {
    guard attention.kind == .merge, let builder = prBuilder, let at = builder.finishedAt else { return "" }
    let name = builder.chatName
    let who = name.isEmpty ? "Its chat" : short ? name : "The \(name) chat"
    return "\(who) finished \(RelativeTime.ago(at, now: now()))."
  }

  /// What the row says it needs the person for, and when the chat that wrote it finished.
  public func needLine(now: @autoclosure () -> Date, short: Bool = false) -> String {
    [needLine, finishedLine(now: now(), short: short)].filter { !$0.isEmpty }.joined(separator: ". ")
  }

  /// How its pull request stands while a chat works on it: "Checking 1 of 2".
  public var buildProgress: String {
    let label = computedStatus.text.replacingOccurrences(of: "/", with: " of ")
    return label.prefix(1).uppercased() + label.dropFirst()
  }
}

extension Sequence<Session> {
  /// The sessions whose pull requests the chat opened: the one it was opened for, then the newest,
  /// and last those that are merged or closed.
  public func built(in chatID: String, opened: String? = nil) -> [Session] {
    func rank(_ s: Session) -> Int { s.id == opened ? 0 : s.attention.kind == .done ? 2 : 1 }
    return filter { $0.prBuilder?.chatID == chatID }.sorted {
      (rank($0), -($0.prNumber ?? 0)) < (rank($1), -($1.prNumber ?? 0))
    }
  }

  /// The chat that builds the session's pull request, when its session is one of these.
  public func builder(of s: Session) -> PRBuilder? {
    s.prBuilder.flatMap { builder in contains { $0.id == builder.sessionID } ? builder : nil }
  }
}

extension MergePlace {
  /// Its pull requests that an agent still works on, which no run takes.
  public func stillBuilt(in sessions: [Session]) -> [Session] {
    sessions.filter {
      $0.daemonID == machineID && $0.repoID == repoID && $0.prNumber != nil && $0.attention.kind == .inProgress && $0.hasActiveChat
    }
  }

  /// How many pull requests wait for nothing but a merge, over all the repositories with an order.
  public static func readyCount(in sessions: [Session]) -> Int {
    let places = Set(all(in: sessions).map(\.id))
    return sessions.count { $0.attention.kind == .merge && places.contains(MergePlace(of: $0).id) }
  }
}
