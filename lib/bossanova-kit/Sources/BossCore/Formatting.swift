import Foundation

// Ports of the web's relative times (services/web/src/shared/lib/relativeTime.ts): minutes under
// an hour, hours under a day, days under two weeks, then weeks.
public enum RelativeTime {
  static let minute = 60.0
  static let hour = 3600.0
  static let day = 86400.0
  static let week = 604800.0

  /// "3m", "2h", "5d", "3w"; "<1m" under a minute; "" with no date.
  public static func since(_ date: Date?, now: Date) -> String {
    guard let date else { return "" }
    let d = now.timeIntervalSince(date)
    if d < minute { return "<1m" }
    if d < hour { return "\(Int(d / minute))m" }
    if d < day { return "\(Int(d / hour))h" }
    if d < 2 * week { return "\(Int(d / day))d" }
    return "\(Int(d / week))w"
  }

  /// A list row's age: "4h", or "now" under a minute.
  public static func rowAge(_ date: Date?, now: Date) -> String {
    let s = since(date, now: now)
    return s == "<1m" ? "now" : s
  }

  /// "2h ago", or "just now" under a minute; "—" with no date, as the web's relativeTime.
  public static func ago(_ date: Date?, now: Date) -> String {
    guard let date else { return "—" }
    let s = since(date, now: now)
    return s == "<1m" ? "just now" : "\(s) ago"
  }

  /// "Updated 4h ago", or "Updated just now".
  public static func updated(_ date: Date?, now: Date) -> String {
    guard let date else { return "" }
    let s = since(date, now: now)
    return s == "<1m" ? "Updated just now" : "Updated \(s) ago"
  }
}

extension Session {
  /// "web #4801", or the repository alone without a PR.
  public var reference: String {
    [repoDisplayName, prNumber.map { "#\($0)" } ?? ""].filter { !$0.isEmpty }.joined(separator: " ")
  }

  /// The title without a leading tracker token such as "BOS-123: ".
  public var displayTitle: String {
    guard let t = trackerID, !t.isEmpty else { return title }
    for sep in [": ", " - ", " "] where title.hasPrefix(t + sep) {
      return String(title.dropFirst(t.count + sep.count))
    }
    return title
  }

  /// The status pill as the web's cardStatus draws it (services/web/src/features/sessions/
  /// sessionStatus.ts computeSessionStatus): the attention board's words and colour, except where
  /// the session's own display status wins, with a spinner while any chat works.
  public var status: SessionStatus {
    // Its chat may still push, so how far the checks are says little about it.
    if isBeingBuilt { return SessionStatus(progress: "working") }
    var s = computedStatus
    // A daemon that ranks one limited chat over the ones at work still says "idle".
    if (workingChatCount ?? 0) > 0, s.text == "idle" || s.text == "stopped" { s = SessionStatus(progress: "working") }
    return s.spinner || !hasActiveChat || isFixingSoon ? s : SessionStatus(text: s.text, intent: s.intent, spinner: true)
  }

  var computedStatus: SessionStatus {
    let showsDisplay =
      attention.kind == .done
      || (attention.kind == .fix && attention.shouldShowDisplayLabel && attention.statusPhrase.isEmpty)
      || displayLabel == "merging" || displayLabel == "archiving"
    if attention.kind != .unspecified, !showsDisplay { return attentionStatus }
    // Idle asks for nothing, so it never takes an ask's colour.
    let muted = displayLabel == "idle" || displayIntent == .unspecified
    return SessionStatus(text: displayLabel, intent: muted ? .muted : displayIntent, spinner: displaySpinner)
  }

  var attentionLabel: String {
    let phrase = attention.statusPhrase.trimmingCharacters(in: .whitespaces)
    if !phrase.isEmpty { return phrase }
    switch attention.kind {
    case .fix: return "fix"
    case .question: return "? question"
    case .review: return "waiting for you"
    case .merge: return attention.isUnverified ? "ready" : "merge"
    case .inProgress:
      let label = attention.progressLabel.trimmingCharacters(in: .whitespaces)
      return label.isEmpty ? displayLabel : label
    case .done: return displayLabel
    default: return ""
    }
  }

  var attentionStatus: SessionStatus {
    let label = attentionLabel
    let phrased = !attention.statusPhrase.trimmingCharacters(in: .whitespaces).isEmpty
    let working = displayLabel == "working"
    switch attention.kind {
    case .fix: return SessionStatus(text: label, intent: .danger, spinner: working)
    case .question: return SessionStatus(text: label, intent: .warning)
    case .review: return SessionStatus(text: label, intent: phrased ? .success : .warning, spinner: working)
    case .merge:
      let spinner = working && attention.isUnverified
      return SessionStatus(
        text: spinner || phrased ? label : "✓ \(label)",
        intent: phrased && attention.isUnverified ? .warning : .success, spinner: spinner)
    default: return SessionStatus(progress: label)
    }
  }

  /// The session has a review page to show (the web's proofPageHref).
  public var hasProofPage: Bool {
    (prProofURL.isEmpty ? attention.proofURL : prProofURL).hasPrefix("https://")
  }

  /// The review page view applies (the web's proofApplies): there is a page, or a PR waits on a
  /// review or merge, which says why it has none.
  public var reviewPageApplies: Bool {
    hasProofPage || (prNumber != nil && (need == .review || need == .merge))
  }

  /// The session opens on its review page (the web's sessionView): where the view applies,
  /// except while an agent waits on an answer, which opens on its chats.
  public var opensOnReviewPage: Bool { reviewPageApplies && need != .answer }

  /// A review or merge is waiting without a review page to check it against.
  public var lacksProofPage: Bool {
    (need == .review || need == .merge) && prProofURL.isEmpty && !isNameLoading
  }
}

/// A session's status pill: its words, its colour and whether it spins.
public struct SessionStatus: Sendable, Equatable {
  public var text: String
  public var intent: DisplayIntent
  public var spinner: Bool

  public init(text: String, intent: DisplayIntent, spinner: Bool = false) {
    self.text = text
    self.intent = intent
    self.spinner = spinner
  }

  /// An in-progress label's look, as the web's progressStatus (and the TUI's renderProgressStatus).
  init(progress label: String) {
    switch label {
    // A repair that has yet to start (attention.FixingSoonLabel) asks for nothing either.
    case "idle", "stopped", "verify unknown", "fixing soon": self.init(text: label, intent: .muted)
    case _ where Self.isVerifyHold(label): self.init(text: label, intent: .warning)
    case _ where label.hasPrefix("checking ") || label.hasPrefix("checks "):
      self.init(text: label, intent: .warning, spinner: true)
    case _ where label == "initializing" || label.hasPrefix("waiting") || Self.waitLabels.contains(label):
      self.init(text: label, intent: .info, spinner: true)
    default: self.init(text: label, intent: .success, spinner: true)
    }
  }

  /// The web's WAIT_LABELS (verifyParkHint.ts), mirrored from attention.IsWaitLabel.
  static let waitLabels: Set<String> = ["queued", "main red", "tests busy"]
  /// The web's VERIFY_HOLD_LABELS, mirrored from attention.VerifyHoldLabels.
  static let verifyHoldLabels: Set<String> = [
    "not scanned", "needs In Review", "draft PR", "several PRs", "PR claimed", "no session", "ticket mismatch",
    "CI red to verify", "CI unsettled", "verify unread", "not verifiable",
  ]
  static let legacyOutsideVerify = "outside verify"

  static func isVerifyHold(_ label: String) -> Bool {
    verifyHoldLabels.contains(label) || label == legacyOutsideVerify || label.hasPrefix(legacyOutsideVerify + ": ")
  }
}
