import Foundation

/// One usage meter on an account's edit page or in its list row, as the web's UsageBars draws it
/// (services/web/src/features/accounts/accountUsage.ts): a window, how full it is, and when it
/// resets.
public struct UsageBar: Sendable, Equatable, Identifiable {
  public enum Severity: Sendable, Equatable { case ok, warn, critical }

  public var id: String
  public var label: String
  public var longLabel: String
  /// The share used, clamped to 0…1.
  public var fraction: Double
  public var percent: String
  public var severity: Severity
  /// "4h", "3d"; empty for a past or unknown reset, or a window that reads 0%.
  public var resetsIn: String
  /// When it resets; nil whenever `resetsIn` is empty.
  public var resetsAt: Date?
}

extension AgentAccountInfo {
  public static let usageWarnFraction = 0.7
  public static let usageCriticalFraction = 0.9

  /// The usage snapshot when it can be believed: probed, and not a plan the probe cannot read.
  /// An empty status is usable, as the TUI's is.
  public var usableUsage: AccountUsage? {
    guard let usage, usage.fetchedAt != nil else { return nil }
    switch usage.status.trimmingCharacters(in: .whitespaces).lowercased() {
    case "unsupported", "rate_limit_plan_status_unsupported", "unspecified", "rate_limit_plan_status_unspecified": return nil
    default: return usage
    }
  }

  /// The 5-hour and 7-day windows; nil when the usage cannot be believed.
  public func accountWindows(now: Date) -> [UsageBar]? {
    guard let usage = usableUsage else { return nil }
    return [
      Self.bar(id: "5h", label: "5h", longLabel: "5-hour window", usage.util5h, usage.reset5h, now),
      Self.bar(id: "7d", label: "7d", longLabel: "7-day window", usage.util7d, usage.reset7d, now),
    ]
  }

  /// Both account windows, then each model's weekly window that has use, by name.
  public func usageBars(now: Date) -> [UsageBar]? {
    guard let usage, let windows = accountWindows(now: now) else { return nil }
    let models = usage.modelWindows.filter { $0.util > 0 }.sorted { $0.name < $1.name }.map {
      Self.bar(id: "model:\($0.name)", label: $0.name, longLabel: "\($0.name) weekly window", $0.util, $0.resetsAt, now)
    }
    return windows + models
  }

  /// Every window spelled out, for VoiceOver and the meters' tooltip.
  public func usageTitle(now: Date) -> String {
    guard let bars = usageBars(now: now) else { return "Usage unavailable" }
    return bars.map { b in
      let used = "\(b.longLabel) \(b.percent) used"
      return b.resetsIn.isEmpty ? used : "\(used), resets in \(b.resetsIn)"
    }.joined(separator: "; ")
  }

  static func bar(id: String, label: String, longLabel: String, _ util: Double, _ reset: Date?, _ now: Date) -> UsageBar {
    let fraction = min(max(util, 0), 1)
    let severity: UsageBar.Severity =
      fraction >= usageCriticalFraction ? .critical : fraction >= usageWarnFraction ? .warn : .ok
    let percent = pct(fraction)
    // A window that reads 0% has nothing to reset, even when a sliver rounded down.
    let resetsIn = percent == "0%" ? "" : compactTimeUntil(reset, now: now)
    return UsageBar(
      id: id, label: label, longLabel: longLabel, fraction: fraction, percent: percent, severity: severity, resetsIn: resetsIn,
      resetsAt: resetsIn.isEmpty ? nil : reset)
  }

  /// A 0…1 share as a whole percentage, rounding halves to even as Go's `%.0f` does.
  public static func pct(_ fraction: Double) -> String {
    "\(Int((fraction * 100).rounded(.toNearestOrEven)))%"
  }

  /// The time until `date` in its largest whole unit: "<1m", "34m", "4h", "3d"; empty when past.
  public static func compactTimeUntil(_ date: Date?, now: Date) -> String {
    guard let date else { return "" }
    let delta = date.timeIntervalSince(now)
    if delta <= 0 { return "" }
    if delta < 60 { return "<1m" }
    if delta < 3600 { return "\(Int(delta / 60))m" }
    if delta < 86400 { return "\(Int(delta / 3600))h" }
    return "\(Int(delta / 86400))d"
  }
}

extension AgentAccountInfo {
  /// The accounts a session on `agent` can be started on, the first to be used first.
  public static func choices(_ accounts: [AgentAccountInfo], agent: String) -> [AgentAccountInfo] {
    accounts.filter { $0.provider == agent && $0.status != "disabled" }.sorted { $0.priority < $1.priority }
  }
}
