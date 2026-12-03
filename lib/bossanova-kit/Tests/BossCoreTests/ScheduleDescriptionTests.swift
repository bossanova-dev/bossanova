import Testing

@testable import BossCore

// The web's describeSchedule cases (services/web/src/features/cron/lib/describeSchedule.test.ts),
// so both apps word a schedule the same.
@Suite struct ScheduleDescriptionTests {
  static let readable: [(String, String)] = [
    ("* * * * *", "every minute"),
    ("*/1 * * * *", "every minute"),
    ("*/10 * * * *", "every 10 minutes"),
    ("*/30 * * * *", "every 30 minutes"),
    ("0 * * * *", "hourly"),
    ("15 * * * *", "hourly at :15"),
    ("0 */1 * * *", "hourly"),
    ("0 */2 * * *", "every 2 hours"),
    ("30 */6 * * *", "every 6 hours at :30"),
    ("0 2 * * *", "daily at 02:00"),
    ("5 14 * * *", "daily at 14:05"),
    ("0 9,17 * * *", "daily at 09:00 and 17:00"),
    ("0 8,12,16 * * *", "daily at 08:00, 12:00 and 16:00"),
    ("0 9 * * 1", "Mondays at 09:00"),
    ("0 9 * * MON", "Mondays at 09:00"),
    ("0 4 * * 0", "Sundays at 04:00"),
    ("0 4 * * 7", "0 4 * * 7"),
    ("0 9 1 * 0-6", "0 9 1 * 0-6"),
    ("0 0 1 1 sun-sat", "0 0 1 1 sun-sat"),
    ("0 9 * * 0-6", "daily at 09:00"),
    ("0 9 * * 1-5", "weekdays at 09:00"),
    ("0 9 * * mon-fri", "weekdays at 09:00"),
    ("0 10 * * 6,0", "weekends at 10:00"),
    ("0 10 * * 0,6", "weekends at 10:00"),
    ("0 9 * * 1,3,5", "Mondays, Wednesdays and Fridays at 09:00"),
    ("0 9 * * 0,1", "Mondays and Sundays at 09:00"),
    ("0 0 1 * *", "monthly on the 1st at 00:00"),
    ("30 6 2 * *", "monthly on the 2nd at 06:30"),
    ("0 0 3 * *", "monthly on the 3rd at 00:00"),
    ("0 0 11 * *", "monthly on the 11th at 00:00"),
    ("0 0 22 * *", "monthly on the 22nd at 00:00"),
    ("0 0 31 * *", "monthly on the 31st at 00:00"),
    ("0 0 1 1 *", "yearly on 1 January at 00:00"),
    ("0 12 25 dec *", "yearly on 25 December at 12:00"),
    ("@hourly", "hourly"),
    ("@daily", "daily at 00:00"),
    ("@midnight", "daily at 00:00"),
    ("@weekly", "Sundays at 00:00"),
    ("@monthly", "monthly on the 1st at 00:00"),
    ("@yearly", "yearly on 1 January at 00:00"),
    ("@annually", "yearly on 1 January at 00:00"),
    ("@DAILY", "@DAILY"),
    ("@every 10m", "every 10 minutes"),
    ("@every 1h", "every hour"),
    ("@every 2h", "every 2 hours"),
    ("@every 1h30m", "every 90 minutes"),
    ("  0 2 * * *  ", "daily at 02:00"),
  ]

  static let keptAsWritten = [
    // Steps that do not divide their range restart early.
    "*/7 * * * *", "0 */5 * * *",
    // Ranges and lists the sentence forms cannot carry.
    "0 9-17 * * *", "*/15 9 * * *", "0,30 * * * *", "0 0,1,2,3,4 * * *", "0 9 * * */2", "0 9 * 1 *", "0 9 1,15 * *",
    // Day-of-month and day-of-week together fire on either, never both.
    "0 9 1 * 1",
    // Not something robfig's standard parser reads the same way, or at all.
    "0 0 9 * * *", "0 9 * *", "0 9 ? * *", "60 9 * * *", "0 24 * * *", "0 0 32 * *", "0 9 * * 8", "0 9 5-1 * *",
    "@every 90s", "@every 45s", "@every soon", "@reboot", "CRON_TZ=UTC 0 9 * * *", "",
  ]

  @Test(arguments: readable) func readsAnExpressionAsWords(_ expression: String, _ words: String) {
    #expect(ScheduleDescription.describe(expression) == words)
  }

  @Test(arguments: keptAsWritten) func keepsAnExpressionItCannotReadAsWritten(_ expression: String) {
    #expect(ScheduleDescription.describe(expression) == expression.trimmingCharacters(in: .whitespaces))
  }

  @Test func namesTheTimeZoneOnlyWhenTheJobHasOne() {
    #expect(ScheduleDescription.describe("0 2 * * *", timezone: "Asia/Tokyo") == "daily at 02:00 (Asia/Tokyo)")
    #expect(ScheduleDescription.describe("0 9-17 * * *", timezone: "UTC") == "0 9-17 * * * (UTC)")
    #expect(ScheduleDescription.describe("0 2 * * *", timezone: "") == "daily at 02:00")
  }
}
