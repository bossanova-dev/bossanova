import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// Scheduled jobs, as the web's Scheduler lists them: a search and a repository filter over the
/// running and paused jobs. A job's menu pauses or resumes it and runs it now; pressing it opens
/// its editor. On an organization's page it lists only the jobs that run its repositories.
struct SchedulerPage: View {
  let model: AppModel
  var organizationID: String?

  static func webPath(organizationID: String?) -> String {
    organizationID.map { "\($0)/settings/scheduler" } ?? "scheduler"
  }

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      SchedulerContentPage(model: model, organizationID: organizationID)
    } else {
      DeviceNotVerifiedNotice(
        model: model,
        webPath: Self.webPath(organizationID: organizationID)
      )
      .navigationTitle("Scheduler")
    }
  }

  /// The jobs an organization's page lists, as the web's: those that run one of its repositories
  /// on a daemon that checks it out; every job outside one.
  static func jobs(_ all: [ScheduledJob], in organizationID: String?, repositories: [Repository]) -> [ScheduledJob] {
    guard let organizationID else { return all }
    let owned = repositories.filter { $0.organizationID == organizationID }
    return all.filter { job in owned.contains { $0.machineRepoIDs[job.machineID] == job.repoID } }
  }

  /// The jobs whose name, skill or repository holds the search, in the chosen repository, by name.
  static func shown(_ jobs: [ScheduledJob], query: String, repository: String?, repoName: (ScheduledJob) -> String) -> [ScheduledJob] {
    let q = query.trimmingCharacters(in: .whitespaces).lowercased()
    return jobs
      .filter { j in
        (q.isEmpty || "\(j.name) \(j.skill) \(repoName(j))".lowercased().contains(q)) && (repository == nil || repoName(j) == repository)
      }
      .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
  }
}

private struct SchedulerContentPage: View {
  let model: AppModel
  var organizationID: String?
  @SharedReader(.scheduledJobs) var allJobs
  @SharedReader(.repositories) var repositories
  @SharedReader(.sessions) var list
  @Dependency(\.date.now) var now
  @State var editing: Editing?
  @State var query = ""
  @State var repository: String?
  /// The labels of the chats these jobs wake, by chat id.
  @State var chatNames: [String: String] = [:]

  /// The machine and repository pairs holding a woken chat.
  var chatPlaces: [[String]] {
    Set(jobs.filter { !$0.targetChatID.isEmpty }.map { [$0.machineID, $0.repoID] }).sorted { $0.lexicographicallyPrecedes($1) }
  }

  enum Editing: Identifiable {
    case new
    case job(ScheduledJob)
    var id: String {
      switch self {
      case .new: "new"
      case .job(let j): j.id
      }
    }
  }

  static let columns = [
    SettingsColumn(title: "Name", weight: 3), SettingsColumn(title: "Skill"), SettingsColumn(title: "Schedule"),
    SettingsColumn(title: "Repository"), SettingsColumn(title: "Daemon"), SettingsColumn(title: "", width: 150),
  ]

  var jobs: [ScheduledJob] { SchedulerPage.jobs(allJobs, in: organizationID, repositories: repositories) }

  var shown: [ScheduledJob] { SchedulerPage.shown(jobs, query: query, repository: repository, repoName: repoName) }

  var body: some View {
    SettingsListPage("Scheduler") {
      SettingsTools(placeholder: "Filter by name…", query: $query) {
        SettingsListFilter(
          allLabel: "All repositories", options: Array(Set(jobs.map(repoName))).sorted(), selection: $repository,
          mark: { name in repoMark(jobs.first { repoName($0) == name }) })
      } actions: {
        Button("New schedule") { editing = .new }.pillButton(.accent)
      }
    } content: {
      if shown.isEmpty {
        SettingsListEmpty(
          text: $allJobs.loadError?.localizedDescription
            ?? (!query.isEmpty || repository != nil
              ? "No schedules match." : organizationID == nil ? "No scheduled jobs yet." : "No schedules in this organization."))
      } else {
        SettingsTable(
          columns: Self.columns,
          bands: [SettingsBand(label: "Running", rows: shown.filter(\.isEnabled)), SettingsBand(label: "Paused", rows: shown.filter { !$0.isEnabled })],
          open: { editing = .job($0) }
        ) { job in
          SettingsNameCell(avatar: .icon(.clock), title: job.name, sub: ScheduleWords.line(job, chat: chatNames[job.targetChatID]))
          SettingsCell(text: job.skill, isMono: true)
          SettingsCell(text: job.schedule, isMono: true)
          SettingsCell(text: repoName(job), mark: repoMark(job))
          SettingsCell(text: job.machineName)
          trailing(job).help(runLine(job))
        }
      }
    }
    .task(id: chatPlaces) { await readChatNames() }
    .tokenSheet(item: $editing) { e in
      JobEditor(model: model, job: { if case .job(let j) = e { j } else { nil } }()) {
        Task { try? await $allJobs.load() }
      }
    }
  }

  /// The row's end: a project file's pill, a failed last run, and the job's menu.
  func trailing(_ job: ScheduledJob) -> some View {
    HStack(spacing: Scale.sp8) {
      Spacer(minLength: 0)
      if job.lastRun == .failed { StatusDot(text: "Failed", intent: .danger) }
      if job.isProjectFile { RolePill(text: "Project file", isMuted: true).help("Defined by the repository’s .boss-project.json") }
      RowMenuButton(label: "Actions for \(job.name)") {
        Button(job.isEnabled ? "Pause" : "Resume") { setEnabled(job, !job.isEnabled) }
        Button("Run Now") { runNow(job) }
        MenuSeparator()
        Button(job.isProjectFile ? "View…" : "Edit…") { editing = .job(job) }
      }
    }
  }

  func repoName(_ job: ScheduledJob) -> String {
    repository(of: job)?.displayName ?? job.repoID
  }

  func repository(of job: ScheduledJob) -> Repository? {
    repositories.first { $0.machineRepoIDs[job.machineID] == job.repoID }
  }

  func repoMark(_ job: ScheduledJob?) -> RepoMark? {
    job.flatMap(repository(of:)).map { model.repoMarks(sessions: list.sessions, repositories: repositories).mark($0) }
  }

  func setEnabled(_ job: ScheduledJob, _ on: Bool) {
    Task {
      await model.setScheduleEnabled(job, on)
      try? await $allJobs.load()
    }
  }

  func runNow(_ job: ScheduledJob) {
    Task {
      await model.runScheduleNow(job)
      try? await $allJobs.load()
    }
  }

  func readChatNames() async {
    var names: [String: String] = [:]
    // One unreachable machine leaves only its own chats unnamed.
    for place in chatPlaces {
      let found = (try? await model.router.current.wakeableChats(machineID: place[0], repoID: place[1])) ?? []
      for chat in found { names[chat.id] = chat.label }
    }
    chatNames = names
  }

  func runLine(_ job: ScheduledJob) -> String {
    var parts: [String] = []
    switch job.lastRun {
    case .running: parts.append("Running now")
    case .gating: parts.append("Checking its gate")
    case .failed: parts.append("Last run failed \(RelativeTime.since(job.lastRunAt, now: now)) ago")
    case .gated: parts.append("Last run skipped by its gate \(RelativeTime.since(job.lastRunAt, now: now)) ago")
    case .idle where job.lastRunAt != nil: parts.append("Last ran \(RelativeTime.since(job.lastRunAt, now: now)) ago")
    default: parts.append("Not run yet")
    }
    if job.isEnabled, let next = job.nextRunAt, next > now {
      parts.append("next in \(RelativeTime.since(now, now: next))")
    }
    return parts.joined(separator: " · ")
  }
}
