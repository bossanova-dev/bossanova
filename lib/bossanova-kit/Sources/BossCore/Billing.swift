import Foundation

/// `Jun 10`, or `Jun 10, 2025` outside the current year: how settings pages write dates.
public func monthDay(_ date: Date, now: Date, calendar: Calendar = .current) -> String {
  var style = Date.FormatStyle(locale: Locale(identifier: "en_US"), calendar: calendar, timeZone: calendar.timeZone)
    .month(.abbreviated).day()
  if calendar.component(.year, from: date) != calendar.component(.year, from: now) { style = style.year() }
  return date.formatted(style)
}

/// An organization's subscription, as the Billing page reads it.
public struct OrgBilling: Sendable, Equatable {
  public var planName: String
  public var seatCount: Int
  /// Stripe's status: empty with no subscription, else trialing, active, past_due, unpaid, canceled.
  public var status: String
  public var renewsAt: Date?
  public var endsAt: Date?
  public var trialEndsAt: Date?
  /// Daemons, the scheduler, triggers, webhooks and hosted review pages.
  public var isCloudAccessActive: Bool
  /// The free plan's machines; nil off the free plan, or on a server without one.
  public var freeMachineCount: Int?

  public init(
    planName: String = "", seatCount: Int = 0, status: String = "", renewsAt: Date? = nil, endsAt: Date? = nil,
    trialEndsAt: Date? = nil, isCloudAccessActive: Bool = false, freeMachineCount: Int? = nil
  ) {
    self.planName = planName
    self.seatCount = seatCount
    self.status = status
    self.renewsAt = renewsAt
    self.endsAt = endsAt
    self.trialEndsAt = trialEndsAt
    self.isCloudAccessActive = isCloudAccessActive
    self.freeMachineCount = freeMachineCount
  }

  public var hasSubscription: Bool { !status.isEmpty }

  /// The plan row with no subscription, as the web words it.
  public var planlessNote: String {
    guard let freeMachineCount else {
      return "No subscription. Subscribe to use computers, the scheduler, triggers, webhooks and hosted review pages."
    }
    return "Free plan. Start Cloud for more than \(freeMachineCount) computers, teams, triggers and webhooks."
  }

  /// The same row on a phone. Apple takes no app that sells a plan outside its own payments, so it
  /// neither offers one nor says where to get it.
  public var planlessPhoneNote: String {
    guard let freeMachineCount else { return "No plan" }
    return "Free plan, with up to \(freeMachineCount) computers"
  }

  /// What Cloud access covers beyond the plan the account is on.
  public var cloudFeatures: String {
    guard let freeMachineCount else { return "Computers, scheduler, triggers, webhooks and hosted review pages" }
    return "More than \(freeMachineCount) computers, teams, triggers and webhooks"
  }

  /// The plan row's title and detail, as the web's planSummary words them; nil with no
  /// subscription, where the page offers to subscribe instead.
  public func summary(now: Date, calendar: Calendar = .current) -> (title: String, detail: String)? {
    guard hasSubscription else { return nil }
    let title = "\(planName.isEmpty ? "Bossanova Cloud" : planName) plan"
    let seats = "\(seatCount) \(seatCount == 1 ? "seat" : "seats")"
    func when(_ d: Date?) -> String? { d.map { monthDay($0, now: now, calendar: calendar) } }
    if status == "canceled" { return (title, when(endsAt).map { "Canceled · ended \($0)" } ?? "Canceled") }
    if status == "past_due" || status == "unpaid" { return (title, "\(seats) · payment overdue") }
    if status == "trialing", let t = when(trialEndsAt) { return (title, "\(seats) · trial ends \(t)") }
    if let e = when(endsAt) { return (title, "\(seats) · ends \(e)") }
    return (title, when(renewsAt).map { "\(seats) · renews \($0)" } ?? seats)
  }
}
