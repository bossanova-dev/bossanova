import Foundation

// Building planned tickets with the part of a weekly limit that would expire. The words are the
// web's (accounts/lib/planLeft.ts and DaemonPlanLeftSection.tsx).

public struct PlanLeft: Sendable, Equatable, Codable {
  public struct Ticket: Sendable, Equatable, Codable, Identifiable {
    public enum State: String, Sendable, Codable { case fits, tooBig, waiting, building, paused, built, failed }

    public var ticketID: String
    public var repoID: String
    public var repoName: String
    public var title: String
    /// A guess from what similar tickets used before, 0 to 1.
    public var share: Double
    public var state: State
    public var sessionID: String

    public var id: String { "\(repoID):\(ticketID)" }
    public var name: String { "\(ticketID) \(title)" }
    /// It is not built: drawn fainter.
    public var isOff: Bool { state == .tooBig || state == .failed }

    public init(
      ticketID: String, repoID: String = "", repoName: String = "", title: String, share: Double = 0, state: State = .fits, sessionID: String = ""
    ) {
      self.ticketID = ticketID
      self.repoID = repoID
      self.repoName = repoName
      self.title = title
      self.share = share
      self.state = state
      self.sessionID = sessionID
    }

    /// What the row says beside it.
    public func words(resetsAt: Date) -> String {
      switch state {
      case .fits, .waiting: "about \(PlanLeft.percent(share))"
      case .tooBig: "too big"
      case .building: "building"
      case .paused: "paused until \(PlanLeft.clock(resetsAt))"
      case .built: "built"
      case .failed: "could not start"
      }
    }
  }

  public var resetsAt: Date
  public var usedShare: Double
  /// What stays for the person.
  public var keptShare: Double
  public var tickets: [Ticket]
  /// The person said yes: the tickets are the ones they chose.
  public var isAccepted: Bool

  public init(resetsAt: Date, usedShare: Double, keptShare: Double, tickets: [Ticket], isAccepted: Bool = false) {
    self.resetsAt = resetsAt
    self.usedShare = usedShare
    self.keptShare = keptShare
    self.tickets = tickets
    self.isAccepted = isAccepted
  }

  public var fitting: [Ticket] { tickets.filter { $0.state == .fits } }
  /// What the tickets that fit should use together.
  public var ticketShare: Double { fitting.reduce(0) { $0 + $1.share } }
  public var hasSeveralRepos: Bool { Set(tickets.map(\.repoID)).count > 1 }

  public static func percent(_ share: Double) -> String { "\(Int((share * 100).rounded()))%" }

  static func clock(_ at: Date, _ format: String = "HH:mm", calendar: Calendar = .current) -> String {
    let f = DateFormatter()
    f.locale = Locale(identifier: "en_US_POSIX")
    f.timeZone = calendar.timeZone
    f.dateFormat = format
    return f.string(from: at)
  }
}

/// One account's offer. Several computers can have the account, and each makes its own offer for the
/// tickets of its own repositories; `others` are the ones not shown.
public struct PlanLeftOffer: Sendable, Equatable, Identifiable {
  public struct Source: Sendable, Equatable {
    public var machineID: String
    public var account: AgentAccountInfo
    public init(machineID: String, account: AgentAccountInfo) { (self.machineID, self.account) = (machineID, account) }
  }

  public var source: Source
  public var left: PlanLeft
  public var others: [Source]

  public var id: String { "plan-left:\(Self.key(source))" }

  static func key(_ s: Source) -> String { s.account.syncedID.isEmpty ? "\(s.machineID):\(s.account.id)" : s.account.syncedID }

  /// One offer for each account: the accepted one, else the one with the most tickets.
  public static func all(_ sources: [Source], now: Date) -> [PlanLeftOffer] {
    let open = sources.filter { $0.account.planLeft.map { $0.resetsAt > now } ?? false }
    var seen = Set<String>()
    return open.map(key).filter { seen.insert($0).inserted }.compactMap { account in
      func rank(_ s: Source) -> Int { (s.account.planLeft?.isAccepted == true ? 1000 : 0) + (s.account.planLeft?.fitting.count ?? 0) }
      var copies = open.filter { key($0) == account }
      let best = copies.map(rank).max() ?? 0
      let first = copies.remove(at: copies.firstIndex { rank($0) == best } ?? 0)
      return first.account.planLeft.map { PlanLeftOffer(source: first, left: $0, others: copies) }
    }
  }

  /// "tonight at 23:00", "tomorrow at 09:00", "on Thu 09:00".
  public static func resetWords(_ at: Date, now: Date, calendar: Calendar = .current) -> String {
    let time = PlanLeft.clock(at, calendar: calendar)
    if calendar.isDate(at, inSameDayAs: now) { return "\(calendar.component(.hour, from: at) >= 18 ? "tonight" : "today") at \(time)" }
    if let tomorrow = calendar.date(byAdding: .day, value: 1, to: now), calendar.isDate(at, inSameDayAs: tomorrow) { return "tomorrow at \(time)" }
    return "on \(PlanLeft.clock(at, "EEE HH:mm", calendar: calendar))"
  }

  static func tickets(_ count: Int) -> String { count == 1 ? "1 planned ticket" : "\(count) planned tickets" }

  public func title(now: Date) -> String {
    left.isAccepted
      ? "Building \(Self.tickets(left.tickets.count)) on \(source.account.label)"
      : "\(PlanLeft.percent(1 - left.usedShare)) of \(source.account.label) expires \(Self.resetWords(left.resetsAt, now: now))"
  }

  public func words(now: Date) -> String {
    let kept = PlanLeft.percent(left.keptShare)
    return left.isAccepted
      ? "Two at a time, until the limit starts again \(Self.resetWords(left.resetsAt, now: now)). Everything stops when \(kept) is left for you."
      : "\(Self.tickets(left.fitting.count)) should fit, and still leave \(kept) for you."
  }

  public var buildWords: String { left.fitting.count == 1 ? "Build 1 ticket" : "Build \(left.fitting.count) tickets" }
  /// Whether an accepted offer still has tickets to call off.
  public var canStopStarting: Bool { left.isAccepted && left.tickets.contains { $0.state == .waiting } }
}

/// When a computer offers to build planned tickets for what a weekly limit would lose.
public struct PlanLeftSettings: Sendable, Equatable, Codable {
  public var isOn: Bool
  public var keepPercent: Int
  public var startSeconds: Int
  public var maxWaitingPRs: Int

  public init(isOn: Bool = true, keepPercent: Int = 15, startSeconds: Int = 12 * 3600, maxWaitingPRs: Int = 10) {
    self.isOn = isOn
    self.keepPercent = keepPercent
    self.startSeconds = startSeconds
    self.maxWaitingPRs = maxWaitingPRs
  }

  public static let sectionNote = "For Claude Code and Codex accounts with a weekly limit. Nothing starts without your answer."

  /// The choices, with a value set elsewhere among them.
  static func options(_ values: [Int], _ current: Int, _ label: (Int) -> String) -> [(value: Int, label: String)] {
    Set(values + [current]).sorted().map { ($0, label($0)) }
  }
  public var keepOptions: [(value: Int, label: String)] { Self.options([0, 5, 10, 15, 20, 30, 50], keepPercent) { $0 == 0 ? "Nothing" : "\($0)%" } }
  public var startOptions: [(value: Int, label: String)] { Self.options([6, 12, 24, 48].map { $0 * 3600 }, startSeconds) { "\($0 / 3600) hours" } }
  public var waitingOptions: [(value: Int, label: String)] { Self.options([3, 5, 10, 20, 50], maxWaitingPRs) { "\($0)" } }
}
