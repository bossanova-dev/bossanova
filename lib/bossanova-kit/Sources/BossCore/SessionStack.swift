import Foundation

// Which open pull requests build on each other, read off the sessions the app already has: a pull
// request aimed at another one's branch is stacked on it. A port of the web's
// features/sessions/lib/stack.ts.

/// A pull request another one is stacked on, as its daemon names it.
public struct StackedOnPR: Sendable, Equatable, Codable {
  public var number: Int
  public var title: String
  /// It is the one right under: its branch is the other's base.
  public var isBaseBranch: Bool

  public init(number: Int, title: String, isBaseBranch: Bool) {
    (self.number, self.title, self.isBaseBranch) = (number, title, isBaseBranch)
  }
}

/// The open pull request right under a session's own.
public struct StackParent: Sendable, Equatable {
  public var prNumber: Int
  public var title: String
  /// Its session, when it is one of the viewer's.
  public var session: Session?
}

public struct StackPart: Sendable, Equatable, Identifiable {
  public var session: Session
  /// 1 at the bottom, for the parts that can merge now; nil for the rest.
  public var place: Int?
  public var parent: StackParent?

  public var id: String { session.id }
}

extension Session {
  /// The branch its pull request goes to.
  var stackTarget: String { prTargetBranch.isEmpty ? prBaseBranch : prTargetBranch }

  /// The open pull request this session's own is stacked on, or nil on the base branch.
  public func stackParent(in sessions: [Session]) -> StackParent? {
    guard isPROpen, !stackTarget.isEmpty else { return nil }
    let under = sessions.first {
      $0.id != id && $0.isPROpen && $0.repoOriginURL == repoOriginURL && $0.branchName == stackTarget
    }
    if let under, let number = under.prNumber {
      return StackParent(prNumber: number, title: under.displayTitle, session: under)
    }
    return stackedOn.first(where: \.isBaseBranch).map { StackParent(prNumber: $0.number, title: $0.title, session: nil) }
  }

  /// The open parts one chat split its work into, the one it writes now first, or none when it
  /// wrote only one. Their places count from the lowest that is open.
  public func ownParts(in sessions: [Session]) -> [StackPart] {
    var parts: [StackPart] = []
    var seen = Set<String>()
    var at: Session? = self
    while let part = at, seen.insert(part.id).inserted {
      let parent = part.stackParent(in: sessions)
      parts.append(StackPart(session: part, parent: parent))
      at = parent?.session.flatMap { $0.splitFromSessionID == id ? $0 : nil }
    }
    guard parts.count > 1 else { return [] }
    for i in parts.indices { parts[i].place = parts.count - i }
    return parts
  }
}

public struct SessionStack: Sendable, Equatable {
  /// Verified and waiting for a merge, with everything under them: bottom first.
  public private(set) var ready: [StackPart] = []
  /// The others, each after the one it needs.
  public private(set) var waiting: [StackPart] = []
  /// What the bottom part is aimed at: a branch, or a pull request with no session here.
  public let base: String
  /// The branch a part goes to when it leaves the stack.
  public let ground: String

  /// The stack `session`'s pull request is part of, or nil when it stands alone.
  public init?(of session: Session, in listed: [Session]) {
    let sessions = listed.contains { $0.id == session.id } ? listed : listed + [session]
    var climbed = Set<String>()
    var root = session
    var parent = root.stackParent(in: sessions)
    while let under = parent?.session, climbed.insert(root.id).inserted {
      root = under
      parent = root.stackParent(in: sessions)
    }
    let parts = Self.parts(from: root, in: sessions)
    guard parts.count > 1 || parent != nil else { return nil }
    var readyIDs = Set<String>()
    for var part in parts {
      let isGrounded = part.parent.map { $0.session.map { readyIDs.contains($0.id) } ?? false } ?? true
      if isGrounded, part.session.attention.kind == .merge {
        readyIDs.insert(part.id)
        part.place = ready.count + 1
        ready.append(part)
      } else {
        waiting.append(part)
      }
    }
    let defaultBranch = root.repoDefaultBranch.isEmpty ? "main" : root.repoDefaultBranch
    ground = parent == nil && !root.stackTarget.isEmpty ? root.stackTarget : defaultBranch
    base = parent.map { "#\($0.prNumber)" } ?? ground
  }

  /// Everything standing on `root`, each part right after the one it needs.
  private static func parts(from root: Session, in sessions: [Session]) -> [StackPart] {
    var above: [String: [StackPart]] = [:]
    for session in sessions {
      if let parent = session.stackParent(in: sessions), let under = parent.session {
        above[under.id, default: []].append(StackPart(session: session, parent: parent))
      }
    }
    var seen = Set<String>()
    func walk(_ part: StackPart) -> [StackPart] {
      guard seen.insert(part.id).inserted else { return [] }
      let next = (above[part.id] ?? []).sorted { ($0.session.prNumber ?? 0) < ($1.session.prNumber ?? 0) }
      return [part] + next.flatMap(walk)
    }
    return walk(StackPart(session: root, parent: root.stackParent(in: sessions)))
  }

  /// What a part needs, where the row under it doesn't say so: "needs 2" for a numbered part, else
  /// "needs #660".
  public func note(_ part: StackPart) -> String {
    guard let parent = part.parent else { return "" }
    if let place = part.place, place < 2 || ready[place - 2].session.prNumber == parent.prNumber { return "" }
    let below = ready.first { $0.session.prNumber == parent.prNumber }?.place
    return "needs \(below.map(String.init) ?? "#\(parent.prNumber)")"
  }

  /// "Merge 1", "Merge 1 and 2" or "Merge 1 to 4".
  public var mergeLabel: String {
    switch ready.count {
    case ...1: "Merge 1"
    case 2: "Merge 1 and 2"
    default: "Merge 1 to \(ready.count)"
    }
  }

  /// "Merge #660 and #661?"
  public var mergeQuestion: String { "Merge \(Self.list(ready.compactMap(\.session.prNumber)))?" }

  public var mergeDetail: String {
    ready.count > 1
      ? "They merge together, from the bottom up. What stands on them moves by itself." : "What stands on it moves by itself."
  }

  public var picks: [MergePick] { ready.map { MergePick(sessionID: $0.id, headSHA: $0.session.prHeadSHA) } }

  /// "#660", "#660 and #661" or "#660, #661 and #662".
  public static func list(_ numbers: [Int]) -> String {
    let names = numbers.map { "#\($0)" }
    guard let last = names.last, names.count > 1 else { return names.first ?? "" }
    return "\(names.dropLast().joined(separator: ", ")) and \(last)"
  }
}

/// A pull request to merge at the commit the person was shown.
public struct MergePick: Sendable, Equatable {
  public var sessionID: String
  public var headSHA: String

  public init(sessionID: String, headSHA: String) {
    (self.sessionID, self.headSHA) = (sessionID, headSHA)
  }
}

/// What a person can do with a session's place in a stack.
public enum StackChange: Sendable, Equatable {
  /// Off its stack, onto the branch the stack stands on.
  case unstack
  /// One pull request again of the parts its chat split it into.
  case fold
  /// Onto the older session that changes the same function, or left beside it for good.
  case sameCode(otherSessionID: String, shouldIgnore: Bool)
}

/// An older session changes the function this one changes too.
public struct SameCode: Sendable, Equatable, Codable {
  public enum State: String, Sendable, Codable {
    /// Nobody decided yet.
    case found
    /// It moves onto the older one as soon as its agent lets it.
    case stacking
    case stacked
  }

  public var otherSessionID: String
  public var otherTitle: String
  /// The older session's pull request.
  public var prNumber: Int
  public var functionName: String
  public var file: String
  public var state: State
  /// This session's agent, and the older one's, were told.
  public var isTold: Bool
  public var isOtherTold: Bool
  /// It would have moved by itself, had its pull request not been reviewed.
  public var isReviewed: Bool

  public init(
    otherSessionID: String, otherTitle: String, prNumber: Int, functionName: String, file: String, state: State,
    isTold: Bool = false, isOtherTold: Bool = false, isReviewed: Bool = false
  ) {
    self.otherSessionID = otherSessionID
    self.otherTitle = otherTitle
    self.prNumber = prNumber
    self.functionName = functionName
    self.file = file
    self.state = state
    self.isTold = isTold
    self.isOtherTold = isOtherTold
    self.isReviewed = isReviewed
  }

  public var fileName: String { file.split(separator: "/").last.map(String.init) ?? file }

  /// Why it waits for a person, after where the other change is.
  public static let reviewedNote = "It was reviewed, so it stays here unless you stack it."

  /// The head of the card of a session that was stacked on one that changes the same function.
  public var stackedHead: String { isTold && isOtherTold ? "Bossanova told both agents" : "This builds on #\(prNumber)" }
}

/// A session on its way to another computer, or come from one.
public struct SessionMove: Sendable, Equatable, Codable {
  public enum State: String, Sendable, Codable { case moving, failed, arrived }

  public var state: State
  /// The other computer.
  public var computerName: String
  public var changedAt: Date?
  /// Why it could not be moved, for a person.
  public var error: String

  public init(state: State, computerName: String, changedAt: Date? = nil, error: String = "") {
    (self.state, self.computerName, self.changedAt, self.error) = (state, computerName, changedAt, error)
  }

  /// How long a session says that it could not be moved.
  static let failureShown: TimeInterval = 60 * 60

  /// What the session says while it moves, and for a while after it could not.
  public func notice(now: Date) -> (title: String, detail: String)? {
    switch state {
    case .moving: return ("Moving to \(computerName)", "Its agents are stopped, and go on there by themselves.")
    case .failed:
      guard let changedAt, now.timeIntervalSince(changedAt) < Self.failureShown else { return nil }
      return ("Could not move to \(computerName)", error)
    case .arrived: return nil
    }
  }
}

extension Session {
  /// Whether it has something to say under its row, on its card and over its reply box.
  public func hasNotice(now: @autoclosure () -> Date) -> Bool {
    move?.notice(now: now()) != nil || (sameCode.map { $0.state != .stacked } ?? false)
  }
}
