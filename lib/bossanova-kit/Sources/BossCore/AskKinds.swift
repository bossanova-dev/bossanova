import Foundation

// The four kinds of ask a Needs you row can carry, and the one action each leads with. A port of
// lib/web-helpers/src/askKinds.ts; both run the cases in
// lib/bossalib/attention/testdata/ask_table.json, so a change to one table fails the other's tests.

public enum AskKind: String, Sendable, CaseIterable, Codable {
  case question, fix, review, merge

  public var label: String {
    switch self {
    case .question: "Question"
    case .fix: "Fix"
    case .review: "Review"
    case .merge: "Merge"
    }
  }

  /// The colour token the kind's glyph draws in.
  public var token: String {
    switch self {
    case .question: "accent"
    case .fix: "red"
    case .review: "violet"
    case .merge: "green"
    }
  }

  /// The status glyph the kind draws; each shape differs.
  public var shape: String {
    switch self {
    case .question: "answer"
    case .fix: "unblock"
    case .review: "review"
    case .merge: "merge"
    }
  }
}

public enum AskAction: String, Sendable, CaseIterable, Codable {
  case answer, reply
  /// An agent resolves the pull request's conflict in a new chat.
  case resolve
  /// Takes the draft pull request out of draft, so its review starts.
  case markReady = "mark-ready"
  case openChecks = "open-checks"
  case sendToRepair = "send-to-repair"
  case resume
  case openProof = "open-proof"
  case merge
  case openChat = "open-chat"
  case github, open

  public var label: String {
    switch self {
    case .answer: "Answer"
    case .reply: "Reply"
    case .resolve: "Resolve"
    case .markReady: "Mark ready"
    case .openChecks: "Open checks"
    case .sendToRepair: "Fix it"
    case .resume: "Resume"
    case .openProof: "Review page"
    case .merge: "Merge"
    case .openChat: "Open chat"
    case .github: "Open on GitHub"
    case .open: "Open session"
    }
  }
}

/// The attention actions that decide a row's plan.
public enum AskFactAction: String, Sendable, CaseIterable, Codable {
  case answer, merge, resume
  case openChat = "open-chat"
  case markReady = "mark-ready"
}

/// What a session says about itself that decides its actions.
public struct AskFacts: Sendable, Equatable, Codable {
  public var kind: AskKind
  public var actions: [AskFactAction]
  public var alertKey: String
  public var hasParkCodes: Bool
  public var hasPr: Bool
  /// The attention names a chat.
  public var hasChat: Bool
  /// The PR's state where it is `conflict`, `failing` or `rejected`, else empty.
  public var prState: String

  public init(
    kind: AskKind, actions: [AskFactAction] = [], alertKey: String = "", hasParkCodes: Bool = false,
    hasPr: Bool = false, hasChat: Bool = false, prState: String = ""
  ) {
    self.kind = kind
    self.actions = actions
    self.alertKey = alertKey
    self.hasParkCodes = hasParkCodes
    self.hasPr = hasPr
    self.hasChat = hasChat
    self.prState = prState
  }
}

/// A row's one primary action, and what its menu holds.
public struct AskPlan: Sendable, Equatable {
  public var primary: AskAction
  public var secondary: [AskAction]

  // Alerts about the run itself, which Resume answers whatever the PR shows.
  private static let runAlerts = ["blocked", "resume:", "rotation:", "auth-wedge"]
  // Alerts about the PR's repair, which a send back to repair answers.
  private static let repairAlerts = ["repair:", "repair-exhausted", "repair-paused", "stuck-wait:failing:"]

  public init(_ facts: AskFacts) {
    let actions =
      switch facts.kind {
      case .question: Self.question(facts)
      case .fix: Self.fix(facts)
      case .review: Self.review(facts)
      case .merge: Self.merge(facts)
      }
    let first = actions.first ?? .open
    var seen: Set<AskAction> = [first]
    primary = first
    secondary = actions.dropFirst().filter { seen.insert($0).inserted }
  }

  private static func starts(_ key: String, with prefixes: [String]) -> Bool {
    prefixes.contains { key.hasPrefix($0) }
  }

  private static func fix(_ f: AskFacts) -> [AskAction] {
    let conflict =
      f.alertKey == "merge-conflict" || f.alertKey.hasPrefix("stuck-wait:conflict:") || f.prState == "conflict"
    let repairable =
      f.hasParkCodes || f.prState == "failing" || f.prState == "rejected" || starts(f.alertKey, with: repairAlerts)
    // Resume restarts a run, which does nothing for a conflict.
    let resume = f.actions.contains(.resume) && !conflict
    let ordered: [(Bool, AskAction)] = [
      // Repair gave up on the PR, so the next step is a person's words to the agent.
      (f.alertKey == "repair-exhausted" && f.actions.contains(.openChat), .openChat),
      (conflict && f.hasPr, .resolve),
      (f.actions.contains(.markReady) && f.hasPr, .markReady),
      (resume && starts(f.alertKey, with: runAlerts), .resume),
      (repairable && f.hasPr, .sendToRepair),
      (f.prState == "failing" && f.hasPr, .openChecks),
      (resume, .resume),
      (f.actions.contains(.openChat), .openChat),
      (f.hasPr, .github),
    ]
    return ordered.filter(\.0).map(\.1)
  }

  private static func question(_ f: AskFacts) -> [AskAction] {
    var plan: [AskAction] = []
    if f.hasChat { plan += f.actions.contains(.answer) ? [.answer, .openChat] : [.reply] }
    if f.hasPr { plan.append(.github) }
    return plan
  }

  private static func review(_ f: AskFacts) -> [AskAction] {
    guard f.hasPr else { return [] }
    return f.actions.contains(.merge) ? [.openProof, .merge, .github] : [.openProof, .github]
  }

  private static func merge(_ f: AskFacts) -> [AskAction] {
    guard f.hasPr else { return [] }
    return f.actions.contains(.merge) ? [.merge, .openProof, .github] : [.openProof, .github]
  }
}

/// What a Needs you row says and offers.
public struct RowAsk: Sendable, Equatable {
  public var kind: AskKind
  /// The line naming what is asked; empty when the session says nothing readable.
  public var reason: String
  public var primary: AskAction
  public var secondary: [AskAction]

  /// The reason, unless it only quotes `said`, the agent's words shown beside it. A daemon quotes
  /// them short and without their formatting, or with it when it is older, so the first words decide.
  public func reason(beside said: String) -> String {
    // A link's address is no part of its words.
    func words(_ s: String) -> [String] {
      s.replacingOccurrences(of: #"\]\([^()\s]*\)"#, with: "]", options: .regularExpression)
        .split { !$0.isLetter && !$0.isNumber }.map(String.init)
    }
    let quoted = words(reason)
    // The last word may be cut short.
    let first = Array((reason.hasSuffix("…”") ? quoted.dropLast() : quoted[...]).prefix(8))
    return first.isEmpty || words(said).contains(first) ? "" : reason
  }

  /// A merge or a review is judged by its proof, so its card shows the proof's picture and the size
  /// of the change.
  public var showsProof: Bool { kind == .merge || kind == .review }

  /// The one or two actions Catch up puts at the bottom of the screen, of those `can` allows, the
  /// main one last. A merge always leads with Merge, and a fix with whatever acts on it from
  /// here, so opening GitHub comes second.
  public func thumbActions(_ can: (AskAction) -> Bool) -> [AskAction] {
    let wanted: [AskAction] =
      switch kind {
      case .merge, .review: [.merge, .openProof, .github]
      // Resolve repairs all that is wrong with the pull request, so a send back beside it adds nothing.
      case .fix where primary == .resolve: [primary] + secondary.filter { ![.sendToRepair, .github].contains($0) } + [.github]
      case .fix: ([primary, .sendToRepair] + secondary).filter { $0 != .github } + [.github]
      case .question: [primary] + secondary
      }
    var seen = Set<AskAction>()
    let two = wanted.filter { seen.insert($0).inserted && can($0) }.prefix(2)
    return two.isEmpty ? [.open] : two.reversed()
  }
}

extension Session {
  /// The ask the session's row draws, or nil for one that asks nothing: working, idle, finished,
  /// or with a merge or archive already under way (the web's rowAsk).
  public var ask: RowAsk? {
    let kind: AskKind? =
      switch attention.kind {
      case .question: .question
      case .fix: .fix
      case .review: .review
      case .merge: .merge
      default: nil
      }
    guard let kind, displayLabel != "merging", displayLabel != "archiving" else { return nil }
    let landed = displayLabel == "✓ merged" || isMerging
    let plan = AskPlan(
      AskFacts(
        kind: kind, actions: attention.actions.filter { !(landed && $0 == .merge) }, alertKey: attention.alertKey,
        hasParkCodes: !attention.parkCodes.isEmpty, hasPr: prNumber != nil && !(prURL ?? "").isEmpty,
        hasChat: !attention.targetChatID.isEmpty, prState: prState))
    return RowAsk(kind: kind, reason: askReason(kind), primary: plan.primary, secondary: plan.secondary)
  }

  private func askReason(_ kind: AskKind) -> String {
    let sentence = attention.sentence.trimmingCharacters(in: .whitespacesAndNewlines)
    // An older daemon's "Ready to merge" says nothing of a head verify never passed, so that row
    // reads its detail instead.
    let unverified = attention.isUnverified && kind == .merge && sentence.lowercased() == "ready to merge"
    if !sentence.isEmpty, !unverified { return sentence }
    // A sealed session has no sentence until it can be opened, so its header's phrase names the
    // problem, unless it only repeats the kind.
    var phrase = attention.statusPhrase.trimmingCharacters(in: .whitespacesAndNewlines)
    for mark in ["? ", "✓ ", "⨯ "] where phrase.hasPrefix(mark) {
      phrase = String(phrase.dropFirst(mark.count))
      break
    }
    let showsDetail = kind == .fix || (kind == .merge && attention.isUnverified)
    let detail = showsDetail ? attention.statusDetail.trimmingCharacters(in: .whitespacesAndNewlines) : ""
    if !detail.isEmpty { return detail }
    if !phrase.isEmpty, phrase.lowercased() != kind.rawValue { return phrase }
    return sentence
  }
}

extension Session {
  /// The GitHub page an action opens, or nil for one the app runs itself.
  public func page(for action: AskAction) -> URL? {
    let path: String? =
      switch action {
      case .openChecks: "/checks"
      case .github: ""
      default: nil
      }
    guard let path, let pr = prURL, pr.hasPrefix("https://") else { return nil }
    return URL(string: pr + path)
  }
}
