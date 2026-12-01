import Foundation
import Testing

@testable import BossCore

@Suite struct ScheduledJobTests {
  @Test func aPromptNamingASkillRunsIt() {
    #expect(ScheduledJob(id: "j", name: "n", prompt: " /boss-build next ticket", schedule: "").skill == "boss-build")
    #expect(ScheduledJob(id: "j", name: "n", prompt: "Summarise the week", schedule: "").skill == "")
  }

  @Test func onlyTheProjectFileChangesItsOwnJobs() {
    var j = ScheduledJob(id: "j", name: "n", schedule: "")
    #expect(!j.isProjectFile)
    j.managedBy = "boss-project:web"
    #expect(j.isProjectFile)
  }

  @Test func timeZoneChoicesListEachZoneOnceAfterTheDaemonsOwn() {
    let zones = ScheduledJob.timezoneChoices(current: "Asia/Tokyo", local: "UTC")
    #expect(zones.first == "")
    #expect(zones == ["", "UTC", "Asia/Tokyo", "Europe/London", "America/New_York"])
    #expect(ScheduledJob.timezoneChoices(current: "Pacific/Auckland", local: "UTC").last == "Pacific/Auckland")
  }
}
