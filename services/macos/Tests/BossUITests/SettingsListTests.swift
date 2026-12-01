import BossCore
import Foundation
import Testing

@testable import BossUI

/// What the settings lists show: an organization's Scheduler lists only its daemons' jobs, a
/// search and a repository narrow them, and dates read as the web writes them.
@MainActor
@Suite struct SettingsListTests {
  let machines = [
    Machine(id: "m1", hostname: "delta", isOnline: true, organizationID: "acme"),
    Machine(id: "m2", hostname: "cloud", isOnline: true, organizationID: "other"),
  ]
  let jobs = [
    ScheduledJob(id: "j1", machineID: "m1", repoID: "r1", name: "nightly", prompt: "/boss-plan next", schedule: "0 2 * * *"),
    ScheduledJob(id: "j2", machineID: "m2", repoID: "r2", name: "Audit", prompt: "check", schedule: "0 9 * * 1"),
    ScheduledJob(id: "j3", machineID: "m1", repoID: "r3", name: "backup", prompt: "/boss-build", schedule: "0 3 * * *"),
  ]

  func repo(_ job: ScheduledJob) -> String { ["r1": "web", "r2": "api", "r3": "infra"][job.repoID] ?? "" }

  @Test func anOrganizationsSchedulerListsOnlyItsDaemonsJobs() {
    #expect(SchedulerPage.jobs(jobs, in: "acme", machines: machines).map(\.id) == ["j1", "j3"])
    #expect(SchedulerPage.jobs(jobs, in: nil, machines: machines).map(\.id) == ["j1", "j2", "j3"])
  }

  @Test func theSearchMatchesNameSkillOrRepositoryAndTheFilterOneRepository() {
    #expect(SchedulerPage.shown(jobs, query: "", repository: nil, repoName: repo).map(\.id) == ["j2", "j3", "j1"])
    #expect(SchedulerPage.shown(jobs, query: "boss-plan", repository: nil, repoName: repo).map(\.id) == ["j1"])
    #expect(SchedulerPage.shown(jobs, query: " INFRA ", repository: nil, repoName: repo).map(\.id) == ["j3"])
    #expect(SchedulerPage.shown(jobs, query: "", repository: "api", repoName: repo).map(\.id) == ["j2"])
  }

  @Test func aDateThisYearOmitsTheYear() throws {
    var calendar = Calendar(identifier: .gregorian)
    calendar.timeZone = try #require(TimeZone(identifier: "UTC"))
    let now = try #require(calendar.date(from: DateComponents(year: 2026, month: 12, day: 1)))
    let thisYear = try #require(calendar.date(from: DateComponents(year: 2026, month: 3, day: 4)))
    let lastYear = try #require(calendar.date(from: DateComponents(year: 2025, month: 12, day: 25)))
    #expect(SettingsDate.monthDay(thisYear, now: now, calendar: calendar) == "Mar 4")
    #expect(SettingsDate.monthDay(lastYear, now: now, calendar: calendar) == "Dec 25, 2025")
  }
}
