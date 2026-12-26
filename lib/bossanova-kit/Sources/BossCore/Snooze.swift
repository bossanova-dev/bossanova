import Foundation

/// "Not now" with a way back (the web's features/sessions/lib/snooze.ts). Every snooze also ends
/// when something new happens to the session; the server holds those rules (SessionSnooze).
public enum SnoozePreset: String, CaseIterable, Identifiable, Sendable {
  case hours, tomorrow, nextPush

  public var id: String { rawValue }

  /// The words under "Not now, until it changes".
  public var label: String {
    switch self {
    case .hours: "For 2 hours"
    case .tomorrow: "Until tomorrow"
    case .nextPush: "Until next push"
    }
  }

  /// The words where the row stands alone, as in a context menu.
  public var fullLabel: String {
    switch self {
    case .hours: "Not now for 2 hours"
    case .tomorrow: "Not now until tomorrow"
    case .nextPush: "Not now until the next push"
    }
  }

  /// What the preset asks for, read on this Mac's clock and time zone.
  public func term(now: Date, calendar: Calendar = .current) -> SnoozeTerm {
    switch self {
    case .hours:
      return SnoozeTerm(expiresAt: now.addingTimeInterval(2 * 60 * 60))
    case .tomorrow:
      // Calendar days, not 24 hours on, so a clock change keeps it at nine.
      let day = calendar.date(byAdding: .day, value: 1, to: calendar.startOfDay(for: now))
      return SnoozeTerm(expiresAt: day.flatMap { calendar.date(bySettingHour: 9, minute: 0, second: 0, of: $0) })
    case .nextPush:
      return SnoozeTerm(isUntilPush: true)
    }
  }
}

/// How long a snooze holds at most: a time, the next push, or (neither) until the session changes.
public struct SnoozeTerm: Sendable, Equatable, Codable {
  public var expiresAt: Date?
  public var isUntilPush: Bool

  public init(expiresAt: Date? = nil, isUntilPush: Bool = false) {
    self.expiresAt = expiresAt
    self.isUntilPush = isUntilPush
  }

  /// When a snoozed session comes back: "until 14:00", "until the next push".
  public func returnWords(now: Date, calendar: Calendar = .current) -> String {
    if let expiresAt {
      return "until \(Self.comingTime(expiresAt, now: now, calendar: calendar))"
    }
    return isUntilPush ? "until the next push" : "until it changes"
  }

  /// `14:00` today, `Sat 09:00` within a week, else `Nov 3 09:00`, in English as the web's
  /// formatComingTime writes it.
  static func comingTime(_ at: Date, now: Date, calendar: Calendar) -> String {
    let parts = calendar.dateComponents([.month, .day, .weekday, .hour, .minute], from: at)
    let time = String(format: "%02d:%02d", parts.hour ?? 0, parts.minute ?? 0)
    if calendar.isDate(at, inSameDayAs: now) { return time }
    if at.timeIntervalSince(now) < 7 * 24 * 60 * 60 {
      return "\(["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"][(parts.weekday ?? 1) - 1]) \(time)"
    }
    let months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]
    return "\(months[(parts.month ?? 1) - 1]) \(parts.day ?? 1) \(time)"
  }

  /// What follows "N snoozed" under the list.
  public static func summary(_ snoozed: [Session], now: Date, calendar: Calendar = .current) -> String {
    let terms = snoozed.map { $0.snooze ?? SnoozeTerm() }
    if terms.count == 1 { return " \(terms[0].returnWords(now: now, calendar: calendar))" }
    if let soonest = terms.compactMap(\.expiresAt).min() {
      return ", the first back at \(comingTime(soonest, now: now, calendar: calendar))"
    }
    let pushes = terms.filter(\.isUntilPush).count
    if pushes == 0 { return " until they change" }
    return pushes == terms.count ? " until their next push" : ""
  }
}

extension Session {
  /// A snoozed session's own words for it, or nil when it is not snoozed.
  public func snoozeNote(now: Date, calendar: Calendar = .current) -> String? {
    guard snoozedUntilChange else { return nil }
    return "Snoozed \((snooze ?? SnoozeTerm()).returnWords(now: now, calendar: calendar))"
  }
}
