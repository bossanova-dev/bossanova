import Foundation
import Testing

@testable import BossCore

/// The snooze presets and the words for when a session comes back.
@Suite struct SnoozeTests {
  static let calendar: Calendar = {
    var c = Calendar(identifier: .gregorian)
    c.timeZone = TimeZone(identifier: "Australia/Sydney")!
    return c
  }()

  static func at(_ year: Int, _ month: Int, _ day: Int, _ hour: Int, _ minute: Int = 0) -> Date {
    calendar.date(from: DateComponents(year: year, month: month, day: day, hour: hour, minute: minute))!
  }

  @Test("A preset asks for two hours, nine the next morning or the next push @sessions.AC306307")
  func presetsAskForTheirTerm() {
    let now = Self.at(2026, 12, 25, 23, 30)
    #expect(SnoozePreset.hours.term(now: now, calendar: Self.calendar) == SnoozeTerm(expiresAt: Self.at(2026, 12, 26, 1, 30)))
    #expect(SnoozePreset.tomorrow.term(now: now, calendar: Self.calendar) == SnoozeTerm(expiresAt: Self.at(2026, 12, 26, 9)))
    #expect(SnoozePreset.nextPush.term(now: now, calendar: Self.calendar) == SnoozeTerm(isUntilPush: true))
    // Sydney puts its clocks forward in the night of 3 October 2027; nine is still nine.
    let beforeChange = Self.at(2027, 10, 2, 22)
    #expect(SnoozePreset.tomorrow.term(now: beforeChange, calendar: Self.calendar).expiresAt == Self.at(2027, 10, 3, 9))
  }

  @Test func aSnoozedSessionSaysWhenItComesBack() {
    let now = Self.at(2026, 12, 25, 23, 30)
    func words(_ term: SnoozeTerm) -> String { term.returnWords(now: now, calendar: Self.calendar) }
    #expect(words(SnoozeTerm(expiresAt: Self.at(2026, 12, 25, 23, 45))) == "until 23:45")
    #expect(words(SnoozeTerm(expiresAt: Self.at(2026, 12, 26, 9))) == "until Sat 09:00")
    #expect(words(SnoozeTerm(expiresAt: Self.at(2027, 1, 8, 9))) == "until Jan 8 09:00")
    #expect(words(SnoozeTerm(isUntilPush: true)) == "until the next push")
    #expect(words(SnoozeTerm()) == "until it changes")

    var timed = Session(id: "t", title: "Timed", snoozedUntilChange: true)
    timed.snooze = SnoozeTerm(expiresAt: Self.at(2026, 12, 26, 9))
    let changes = Session(id: "c", title: "Changes", snoozedUntilChange: true)
    #expect(timed.snoozeNote(now: now, calendar: Self.calendar) == "Snoozed until Sat 09:00")
    #expect(Session(id: "a", title: "Awake").snoozeNote(now: now, calendar: Self.calendar) == nil)
    #expect(SnoozeTerm.summary([changes, changes], now: now, calendar: Self.calendar) == " until they change")
    #expect(SnoozeTerm.summary([changes, timed], now: now, calendar: Self.calendar) == ", the first back at Sat 09:00")
  }
}
