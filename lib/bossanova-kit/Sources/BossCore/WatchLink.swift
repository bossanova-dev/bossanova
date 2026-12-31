import Foundation

/// Everything the watch shows. The iPhone sends a new one whenever it changes, and the watch keeps
/// the last, so it opens at once and its widgets have something to draw.
public struct WatchState: Codable, Sendable, Equatable {
  /// What needs the person, quickest first.
  public var needs: [WatchItem]
  public var working: [WatchItem]
  /// How many sessions need the person, as the Lock Screen card counts them. Only the first
  /// `needsLimit` things are sent, and one session can need several.
  public var needsCount: Int
  public var workingCount: Int
  public var isSignedIn: Bool
  /// The iPhone can turn speech from the watch into words.
  public var hears: Bool
  public var asOf: Date

  public static let needsLimit = 12
  public static let workingLimit = 8

  public init(
    needs: [WatchItem] = [], working: [WatchItem] = [], needsCount: Int? = nil, workingCount: Int? = nil, isSignedIn: Bool = true,
    hears: Bool = false, asOf: Date
  ) {
    (self.needs, self.working) = (Array(needs.prefix(Self.needsLimit)), Array(working.prefix(Self.workingLimit)))
    (self.needsCount, self.workingCount) = (needsCount ?? Set(needs.map(\.sessionID)).count, workingCount ?? working.count)
    (self.isSignedIn, self.hears, self.asOf) = (isSignedIn, hears, asOf)
  }

  /// The person's own sessions, as the Lock Screen card counts and orders them.
  public static func sorted(_ sessions: [Session]) -> (needs: [Session], working: [Session]) {
    let newestFirst = SessionGrouping.sorted(SessionGrouping.listed(sessions), by: .createdNewest)
    return (
      SessionGrouping.sorted(newestFirst.filter { $0.group == .needs }, by: .quickest), newestFirst.filter { $0.group == .working && $0.hasActiveChat }
    )
  }

  public func says(sameAs other: WatchState?) -> Bool {
    guard var other else { return false }
    other.asOf = asOf
    return self == other
  }

  /// By its own id, or the first of the session with that id.
  public func item(_ id: String) -> WatchItem? {
    let all = needs + working
    return all.first { $0.id == id } ?? all.first { $0.sessionID == id }
  }

  /// What a notification that says only "Has a question for you" is about: the newest thing its
  /// session needs.
  public func newest(in sessionID: String) -> WatchItem? {
    needs.filter { $0.sessionID == sessionID }.max { ($0.since ?? .distantPast) < ($1.since ?? .distantPast) }
  }

  /// Sessions that need the person and are not among `needs`.
  public var needsLeftOut: Int { max(needsCount - Set(needs.map(\.sessionID)).count, 0) }

  /// An answer the iPhone's list may not show yet.
  public struct Answered: Sendable, Equatable {
    public let item: WatchItem
    public let at: Date

    public init(_ item: WatchItem, at: Date) { (self.item, self.at) = (item, at) }

    /// The same thing still listed, or its session still said to be asking though its question is gone.
    func covers(_ other: WatchItem) -> Bool {
      guard other.sessionID == item.sessionID else { return false }
      return other.mark == item.mark
        || (item.taskID.isEmpty && other.taskID.isEmpty && other.kind == .question && other.questionID.isEmpty && (other.since ?? .distantPast) <= at)
    }
  }

  /// Without what was just answered, which the iPhone may go on listing until its next read.
  public func leaving(_ answered: [Answered]) -> WatchState {
    var left = self
    left.needs = needs.filter { item in !answered.contains { $0.covers(item) } }
    left.needsCount = needsLeftOut + Set(left.needs.map(\.sessionID)).count
    return left
  }

  /// With `item`, from a notification that arrived before the iPhone's own list did.
  public func adding(_ item: WatchItem) -> WatchState {
    let known = needs.filter { $0.sessionID == item.sessionID }
    // A notification without its question says less than the list already does.
    guard item.kind != .working, !known.contains(where: { $0.mark == item.mark || (item.chatID.isEmpty && $0.kind == item.kind) }) else { return self }
    var more = self
    more.needs = Array(([item] + needs.filter { $0.id != item.id }).prefix(Self.needsLimit))
    more.needsCount += known.isEmpty ? 1 : 0
    if working.contains(where: { $0.sessionID == item.sessionID }) {
      more.working.removeAll { $0.sessionID == item.sessionID }
      more.workingCount = max(workingCount - 1, more.working.count)
    }
    return more
  }
}

/// What the person did on the watch.
public enum WatchAnswer: Codable, Sendable, Equatable {
  case choice(Int)
  case choices([Int])
  case words(String)
  case merge
  /// Closes a task without an answer, so its agent does not wait for one.
  case dismiss
}

public struct WatchRequest: Codable, Sendable, Equatable {
  public enum Act: Codable, Sendable, Equatable {
    /// Read everything again.
    case refresh
    case answer(WatchItem, WatchAnswer)
    case hear(VoiceChunk)
  }

  /// One sent twice, because the first went unanswered, is done once.
  public let id: UUID
  public let act: Act

  public init(id: UUID = UUID(), _ act: Act) { (self.id, self.act) = (id, act) }
}

public struct WatchReply: Codable, Sendable, Equatable {
  public enum Result: Codable, Sendable, Equatable {
    case done
    /// The question was answered elsewhere, or changed, so nothing was sent.
    case movedOn
    case failed(String)
  }

  public var result: Result
  public var state: WatchState?
  /// What was heard so far.
  public var words: String?

  public init(_ result: Result = .done, state: WatchState? = nil, words: String? = nil) {
    (self.result, self.state, self.words) = (result, state, words)
  }
}

/// How the watch and the iPhone put a message in one of WatchConnectivity's dictionaries.
public enum WatchWire {
  public static let state = "state"
  public static let request = "request"
  public static let reply = "reply"

  public static func pack(_ value: some Encodable, as key: String) -> [String: Any] {
    guard let data = try? JSONEncoder().encode(value) else { return [:] }
    return [key: data]
  }

  public static func open<T: Decodable>(_ type: T.Type, _ key: String, in message: [String: Any]) -> T? {
    (message[key] as? Data).flatMap { try? JSONDecoder().decode(type, from: $0) }
  }
}

extension WatchItem {
  /// In a notification's `userInfo`, where the watch finds it.
  public static let noticeKey = "watch"

  /// Text, because a notification keeps only plain values.
  public var noticeValue: String { (try? JSONEncoder().encode(self)).map { String(decoding: $0, as: UTF8.self) } ?? "" }

  public init?(notice info: [AnyHashable: Any]) {
    guard let text = info[Self.noticeKey] as? String, let item = try? JSONDecoder().decode(WatchItem.self, from: Data(text.utf8)) else { return nil }
    self = item
  }

  /// The Handoff that opens the session on the watch on the iPhone.
  public static let activity = "dev.bossanova.session"

  /// The link a widget opens the watch app with: this item, ready to answer.
  public var link: URL? { LiveCard.link(to: sessionID) }
}
