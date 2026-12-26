import BossCore
import Foundation
import Testing

@testable import BossApp
@testable import BossUI

/// What the settings lists show: an organization's Scheduler lists only its repositories' jobs, a
/// search and a repository narrow them, and dates read as the web writes them.
@MainActor
@Suite struct SettingsListTests {
  let jobs = [
    ScheduledJob(id: "j1", machineID: "m1", repoID: "r1", name: "nightly", prompt: "/boss-plan next", schedule: "0 2 * * *"),
    ScheduledJob(id: "j2", machineID: "m2", repoID: "r2", name: "Audit", prompt: "check", schedule: "0 9 * * 1"),
    ScheduledJob(id: "j3", machineID: "m1", repoID: "r3", name: "backup", prompt: "/boss-build", schedule: "0 3 * * *"),
  ]

  func repo(_ job: ScheduledJob) -> String { ["r1": "web", "r2": "api", "r3": "infra"][job.repoID] ?? "" }

  /// A daemon checks out repositories of several organizations; a job belongs to the
  /// organization of the repository it runs there.
  @Test func anOrganizationsSchedulerListsOnlyTheJobsRunningItsRepositories() {
    let repositories = [
      Repository(id: "web", displayName: "web", originURL: "", organizationID: "acme", machineRepoIDs: ["m1": "r1"]),
      Repository(id: "api", displayName: "api", originURL: "", organizationID: "acme", machineRepoIDs: ["m2": "r2"]),
      Repository(id: "infra", displayName: "infra", originURL: "", organizationID: "other", machineRepoIDs: ["m1": "r3"]),
    ]
    #expect(SchedulerPage.jobs(jobs, in: "acme", repositories: repositories).map(\.id) == ["j1", "j2"])
    #expect(SchedulerPage.jobs(jobs, in: nil, repositories: repositories).map(\.id) == ["j1", "j2", "j3"])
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
