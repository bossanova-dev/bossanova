import Foundation

/// A job's schedule in plain words ("every 10 minutes", "weekdays at 09:00"), as the web's
/// describeSchedule (services/web/src/features/cron/lib/describeSchedule.ts) reads it. It reads
/// the expressions robfig/cron's standard parser accepts (five fields, @macros, @every), and
/// returns the expression unchanged whenever no reading is certain: a wrong sentence is worse
/// than a raw one.
public enum ScheduleDescription {
  /// The words for `expression`, with the time zone in brackets when the job names one.
  public static func describe(_ expression: String, timezone: String = "") -> String {
    let trimmed = expression.trimmingCharacters(in: .whitespacesAndNewlines)
    let words = phrase(trimmed) ?? trimmed
    return timezone.isEmpty ? words : "\(words) (\(timezone))"
  }

  /// A field as the sorted values it allows, or every value when unrestricted.
  enum Field: Equatable {
    case any
    case step(Int)
    case list([Int])

    var isAny: Bool { self == .any }

    var single: Int? {
      if case .list(let values) = self, values.count == 1 { return values[0] }
      return nil
    }
  }

  struct Schedule {
    var minute, hour, dom, month, dow: Field
  }

  struct Spec {
    var min: Int
    var max: Int
    var aliases: [String] = []
  }

  static let macros = [
    "@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *", "@monthly": "0 0 1 * *", "@weekly": "0 0 * * 0",
    "@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@hourly": "0 * * * *",
  ]
  static let dayNames = ["Sundays", "Mondays", "Tuesdays", "Wednesdays", "Thursdays", "Fridays", "Saturdays"]
  static let monthNames = [
    "January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December",
  ]
  static let specs = [
    Spec(min: 0, max: 59), Spec(min: 0, max: 23), Spec(min: 1, max: 31),
    Spec(min: 1, max: 12, aliases: monthNames.map { $0.prefix(3).lowercased() }),
    Spec(min: 0, max: 6, aliases: ["sun", "mon", "tue", "wed", "thu", "fri", "sat"]),
  ]

  static func phrase(_ expression: String) -> String? {
    // robfig matches descriptors case-sensitively, so `@DAILY` never saves.
    if expression.hasPrefix("@every ") {
      return everyDuration(expression.dropFirst("@every ".count).trimmingCharacters(in: .whitespaces))
    }
    let fields = (macros[expression] ?? expression).split(whereSeparator: \.isWhitespace).map(String.init)
    guard fields.count == specs.count else { return nil }
    var parsed: [Field] = []
    for (raw, spec) in zip(fields, specs) {
      guard let field = parse(raw, spec) else { return nil }
      parsed.append(field)
    }
    let s = Schedule(minute: parsed[0], hour: parsed[1], dom: parsed[2], month: parsed[3], dow: normalized(dow: parsed[4], domIsAny: parsed[2].isAny))
    return subHourly(s) ?? timeOfDay(s)
  }

  static func parse(_ raw: String, _ spec: Spec) -> Field? {
    if raw == "*" { return .any }
    if raw.hasPrefix("*/") {
      guard let n = digits(raw.dropFirst(2)), n >= 1, n <= spec.max else { return nil }
      return .step(n)
    }
    var values = Set<Int>()
    for part in raw.split(separator: ",", omittingEmptySubsequences: false) {
      let ends = part.split(separator: "-", omittingEmptySubsequences: false)
      guard ends.count <= 2, let from = value(ends[0], spec), let to = ends.count == 2 ? value(ends[1], spec) : from, from <= to
      else { return nil }
      values.formUnion(from...to)
    }
    return .list(values.sorted())
  }

  static func value(_ token: Substring, _ spec: Spec) -> Int? {
    if let alias = spec.aliases.firstIndex(of: token.lowercased()) { return alias + spec.min }
    guard let n = digits(token), n >= spec.min, n <= spec.max else { return nil }
    return n
  }

  static func digits(_ token: Substring) -> Int? {
    guard !token.isEmpty, token.allSatisfy(\.isASCII), token.allSatisfy(\.isNumber) else { return nil }
    return Int(token)
  }

  /// A weekday list naming all seven days means every day only while the day of the month is
  /// `*`. robfig ANDs the two day fields when either is `*` and ORs them otherwise, so
  /// `0 9 1 * 0-6` fires daily, not monthly; keeping the list there leaves it as written.
  static func normalized(dow: Field, domIsAny: Bool) -> Field {
    guard case .list(let values) = dow else { return dow }
    return values.count == 7 && domIsAny ? .any : dow
  }

  /// Schedules that fire more often than daily on every day: no day field may be restricted, or
  /// the sentence would have to say which days.
  static func subHourly(_ s: Schedule) -> String? {
    guard s.dom.isAny, s.month.isAny, s.dow.isAny else { return nil }
    if s.hour.isAny { return withinTheHour(s.minute) }
    guard case .step(let step) = s.hour, 24 % step == 0, let at = s.minute.single else { return nil }
    let every = everyUnit(step, hour: true)
    return at == 0 ? every : "\(every) at :\(pad(at))"
  }

  static func withinTheHour(_ minute: Field) -> String? {
    switch minute {
    case .any: return "every minute"
    case .step(let step): return 60 % step == 0 ? everyUnit(step, hour: false) : nil
    case .list:
      guard let at = minute.single else { return nil }
      return at == 0 ? "hourly" : "hourly at :\(pad(at))"
    }
  }

  static func timeOfDay(_ s: Schedule) -> String? {
    guard let m = s.minute.single, case .list(let hours) = s.hour, hours.count <= 4 else { return nil }
    let at = "at \(joined(hours.map { "\(pad($0)):\(pad(m))" }))"
    if s.dom.isAny && s.month.isAny {
      return dayWords(s.dow).map { "\($0) \(at)" }
    }
    guard s.dow.isAny, let day = s.dom.single else { return nil }
    if s.month.isAny { return "monthly on the \(ordinal(day)) \(at)" }
    guard let month = s.month.single else { return nil }
    return "yearly on \(day) \(monthNames[month - 1]) \(at)"
  }

  static func dayWords(_ dow: Field) -> String? {
    switch dow {
    case .any: return "daily"
    case .step: return nil
    case .list(let days):
      if days == [1, 2, 3, 4, 5] { return "weekdays" }
      if days == [0, 6] { return "weekends" }
      // Monday first, the way a week reads, with Sunday last.
      return joined(days.sorted { ($0 + 6) % 7 < ($1 + 6) % 7 }.map { dayNames[$0] })
    }
  }

  /// Go duration strings as @every takes them ("90m", "1h30m", "2h").
  static func everyDuration(_ raw: String) -> String? {
    var seconds = 0
    var number = ""
    for c in raw {
      if c.isASCII, c.isNumber {
        number.append(c)
        continue
      }
      let unit = ["h": 3600, "m": 60, "s": 1][String(c)]
      guard let unit, let n = Int(number) else { return nil }
      seconds += n * unit
      number = ""
    }
    guard number.isEmpty, seconds > 0 else { return nil }
    // Not "hourly": @every counts from when the daemon loaded the job, so it drifts off the hour
    // that "hourly" suggests.
    if seconds == 3600 { return "every hour" }
    if seconds % 3600 == 0 { return everyUnit(seconds / 3600, hour: true) }
    if seconds % 60 == 0 { return everyUnit(seconds / 60, hour: false) }
    return nil
  }

  static func everyUnit(_ n: Int, hour: Bool) -> String {
    if n == 1 { return hour ? "hourly" : "every minute" }
    return "every \(n) \(hour ? "hours" : "minutes")"
  }

  static func joined(_ words: [String]) -> String {
    guard words.count >= 2 else { return words.joined() }
    return "\(words.dropLast().joined(separator: ", ")) and \(words[words.count - 1])"
  }

  static func pad(_ n: Int) -> String { n < 10 ? "0\(n)" : "\(n)" }

  static func ordinal(_ n: Int) -> String {
    if (11...13).contains(n % 100) { return "\(n)th" }
    return "\(n)\([1: "st", 2: "nd", 3: "rd"][n % 10] ?? "th")"
  }
}
