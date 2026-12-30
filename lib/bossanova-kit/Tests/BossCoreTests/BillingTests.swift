import Foundation
import Testing

@testable import BossCore

@Suite struct BillingTests {
  var utc: Calendar {
    var c = Calendar(identifier: .gregorian)
    c.timeZone = TimeZone(identifier: "UTC")!
    return c
  }
  let now = Date(timeIntervalSince1970: 1_795_910_400)  // 2026-11-28
  func day(_ y: Int, _ m: Int, _ d: Int) -> Date { utc.date(from: DateComponents(year: y, month: m, day: d))! }

  @Test func datesCarryTheYearOnlyOutsideThisOne() {
    #expect(monthDay(day(2026, 12, 18), now: now, calendar: utc) == "Dec 18")
    #expect(monthDay(day(2027, 1, 8), now: now, calendar: utc) == "Jan 8, 2027")
  }

  @Test func thePlanRowReadsLikeTheWeb() {
    #expect(OrgBilling().summary(now: now, calendar: utc) == nil)
    let active = OrgBilling(planName: "Team", seatCount: 5, status: "active", renewsAt: day(2026, 12, 18))
    #expect(active.summary(now: now, calendar: utc)! == ("Team plan", "5 seats · renews Dec 18"))
    let trial = OrgBilling(seatCount: 1, status: "trialing", trialEndsAt: day(2026, 12, 2))
    #expect(trial.summary(now: now, calendar: utc)! == ("Bossanova Cloud plan", "1 seat · trial ends Dec 2"))
    #expect(OrgBilling(seatCount: 2, status: "past_due").summary(now: now, calendar: utc)!.detail == "2 seats · payment overdue")
    #expect(OrgBilling(status: "canceled").summary(now: now, calendar: utc)!.detail == "Canceled")
  }

  @Test func aFreeAccountIsNotToldToSubscribeForItsMachines() {
    let free = OrgBilling(freePlan: FreePlan(maxComputers: 1, maxDevices: 1))
    #expect(free.planlessNote == "Free plan. Start Cloud for more computers, phones and browsers, and for teams, triggers and webhooks.")
    #expect(free.cloudFeatures == "As many computers, phones and browsers as you like, teams, triggers and webhooks")
    #expect(OrgBilling().planlessNote.hasPrefix("No subscription."))
  }

  /// Apple takes no app that offers a plan outside its own payments, so the phone only says which one.
  @Test func aPhoneOffersNoPlan() {
    #expect(OrgBilling(freePlan: FreePlan(maxComputers: 1, maxDevices: 1)).planlessPhoneNote == "Free plan")
    #expect(OrgBilling().planlessPhoneNote == "No plan")
  }
}
