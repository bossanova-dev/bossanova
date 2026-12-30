import Foundation

// The order in which a repository's pull requests that wait for nothing but a merge should go in,
// and the run that merges them. The daemon works both out; the words are the web's
// (features/sessions/lib/mergeOrder.ts).

public struct MergeOrder: Sendable, Equatable {
  public struct Item: Sendable, Equatable, Identifiable {
    public enum State: Sendable, Equatable {
      case none, waiting, merging, merged
      case skipped(SkipReason)
    }

    public enum SkipReason: Sendable, Equatable, CaseIterable {
      case unspecified, failed, needsPerson, needsSkipped, closed, timedOut, refused, stopped

      var words: String {
        switch self {
        case .unspecified: "Left out"
        case .failed: "Left out: its checks or its conflicts failed"
        case .needsPerson: "Left out: it needs you"
        case .needsSkipped: "Left out: it needs one that was left out"
        case .closed: "Left out: it was closed"
        case .timedOut: "Left out: it wasn’t ready in time"
        case .refused: "Left out: the merge was refused"
        case .stopped: "Stopped before its turn"
        }
      }
    }

    public var sessionID: String
    public var prNumber: Int
    public var headSHA: String
    /// The pull request in this order it is stacked on, or 0.
    public var needsPR: Int
    /// The ones earlier in the order it conflicts with.
    public var rebaseAfter: [Int]
    public var state: State

    public var id: Int { prNumber }

    public init(sessionID: String, prNumber: Int, headSHA: String = "", needsPR: Int = 0, rebaseAfter: [Int] = [], state: State = .none) {
      self.sessionID = sessionID
      self.prNumber = prNumber
      self.headSHA = headSHA
      self.needsPR = needsPR
      self.rebaseAfter = rebaseAfter
      self.state = state
    }

    public var isSkipped: Bool { if case .skipped = state { true } else { false } }
  }

  /// Nothing in one group affects another.
  public struct Group: Sendable, Equatable, Identifiable {
    public enum Kind: Sendable, Equatable { case unspecified, independent, stack, overlapping }

    public var kind: Kind
    /// In the order they merge.
    public var items: [Item]

    public var id: Int { items.first?.prNumber ?? 0 }

    public init(kind: Kind, items: [Item]) { (self.kind, self.items) = (kind, items) }

    public var title: String {
      switch kind {
      case .unspecified: "Ready"
      case .independent: "No conflicts"
      case .stack: "Stacked"
      case .overlapping: "Change the same code"
      }
    }

    /// How a pull request fits the order, or how a run has got on with it; empty when there is
    /// nothing to say.
    public func note(_ item: Item) -> String {
      switch item.state {
      case .waiting: return "Being rebased or checked"
      case .merging: return "Merging"
      case .merged: return "Merged"
      case .skipped(let reason): return reason.words
      case .none: break
      }
      if !item.rebaseAfter.isEmpty { return "Rebased after \(SessionStack.list(item.rebaseAfter))" }
      if item.needsPR > 0 { return "Together with #\(item.needsPR)" }
      return kind == .overlapping && item == items.first ? "First" : ""
    }
  }

  public var groups: [Group]
  /// A run is merging these now.
  public var isRunning: Bool

  public init(groups: [Group] = [], isRunning: Bool = false) { (self.groups, self.isRunning) = (groups, isRunning) }

  public var items: [Item] { groups.flatMap(\.items) }
  /// The commits the person was shown, for a run to merge exactly those.
  public var picks: [MergePick] { items.map { MergePick(sessionID: $0.sessionID, headSHA: $0.headSHA) } }

  /// How a run ended, in one line, and whether everything went in.
  public var summary: (text: String, isWhole: Bool) {
    let merged = items.filter { $0.state == .merged }.map(\.prNumber)
    let skipped = items.filter(\.isSkipped).map(\.prNumber)
    let done = merged.isEmpty ? "Nothing was merged" : "Merged \(SessionStack.list(merged))"
    return (skipped.isEmpty ? done : "\(done), left out \(SessionStack.list(skipped))", skipped.isEmpty && !merged.isEmpty)
  }
}

/// One repository's order now, or its run in progress, and how its last run ended.
public struct MergeOrderReading: Sendable, Equatable {
  public var order: MergeOrder
  public var lastRun: MergeOrder?

  public init(order: MergeOrder, lastRun: MergeOrder? = nil) { (self.order, self.lastRun) = (order, lastRun) }
}

/// One repository on one computer, which works out and runs its own order.
public struct MergePlace: Sendable, Hashable, Identifiable {
  public var machineID: String
  public var repoID: String
  public var name: String

  public var id: String { "\(machineID)/\(repoID)" }

  public init(machineID: String, repoID: String, name: String) {
    (self.machineID, self.repoID, self.name) = (machineID, repoID, name)
  }

  public init(of s: Session) { self.init(machineID: s.daemonID, repoID: s.repoID, name: s.repoDisplayName) }

  /// The repositories where more than one pull request waits for nothing but a merge.
  public static func all(in sessions: [Session]) -> [MergePlace] {
    var places: [MergePlace] = []
    var counts: [String: Int] = [:]
    for s in sessions where s.attention.kind == .merge {
      let place = MergePlace(of: s)
      if counts[place.id] == nil { places.append(place) }
      counts[place.id, default: 0] += 1
    }
    return places.filter { counts[$0.id, default: 0] > 1 }
  }
}
